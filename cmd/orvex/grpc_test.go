package main

import (
	"context"
	"errors"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/luutruongtadev/thegreenroom-orvex/api/workerpb"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/worker"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/structpb"
)

const payment = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Payment}
spec:
  variables: {amount: int, receipt: string}
  start: Pay
  steps:
    Pay:
      type: job
      worker: pay
      retries: 3
      inputs: {amount: amount}
      results: {receipt: string}
      next: Done
    Done: {type: end}
`

func TestWorkerGRPC(t *testing.T) {
	url := os.Getenv("ORVEX_TEST_DB")
	if url == "" {
		t.Skip("set ORVEX_TEST_DB")
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	tenant := uuid.NewString()
	e, err := engine.Open(ctx, url)
	check(err)
	defer e.Close()
	dep, err := e.Deploy(ctx, tenant, engine.Definition{Format: ".yaml", Source: payment})
	check(err)
	// Tokens are names here; the HTTP tests cover OIDC verification.
	users := map[string]identity{
		"worker":   {Subject: "w", Tenant: tenant, Roles: []string{"worker"}},
		"approver": {Subject: "a", Tenant: tenant, Roles: []string{"approver"}},
		"other":    {Subject: "o", Tenant: "elsewhere", Roles: []string{"worker"}},
	}
	auth := func(_ context.Context, raw string) (identity, error) {
		if u, ok := users[raw]; ok {
			return u, nil
		}
		return identity{}, errors.New("bad token")
	}
	l := bufconn.Listen(1 << 20)
	s := workerGRPC(e, auth)
	go s.Serve(l)
	defer s.Stop()
	conn, err := grpc.NewClient("passthrough:///orvex", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return l.DialContext(ctx) }))
	check(err)
	defer conn.Close()
	client := workerpb.NewWorkerClient(conn)
	as := func(token string) context.Context {
		return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
	}
	start := func(key string) string {
		i, err := e.Start(ctx, tenant, engine.StartRequest{Deployment: dep, BusinessKey: key, Variables: map[string]any{"amount": int64(25000000)}})
		check(err)
		return i.ID
	}

	// Access mirrors the HTTP API.
	for token, code := range map[string]codes.Code{"": codes.Unauthenticated, "forged": codes.Unauthenticated, "approver": codes.PermissionDenied, "other": codes.PermissionDenied} {
		_, err := client.ActivateJobs(as(token), &workerpb.ActivateJobsRequest{Tenant: tenant, Worker: "pay"})
		if status.Code(err) != code {
			t.Fatalf("token %q: %v, expected %s", token, err, code)
		}
	}
	_, err = client.ActivateJobs(as("worker"), &workerpb.ActivateJobsRequest{Tenant: tenant, Worker: "pay", MaxJobs: 99})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatal(err)
	}

	// Development mode still rejects unknown tenants, as the HTTP API does.
	dev := &workerServer{e: e}
	if _, err := dev.ActivateJobs(ctx, &workerpb.ActivateJobsRequest{Tenant: uuid.NewString(), Worker: "pay"}); status.Code(err) != codes.PermissionDenied {
		t.Fatal("unknown tenant", err)
	}

	// One job by hand: variables, idempotency key, heartbeat, stale lease, complete.
	first := start("A")
	res, err := client.ActivateJobs(as("worker"), &workerpb.ActivateJobsRequest{Tenant: tenant, Worker: "pay", MaxJobs: 4, WaitSeconds: 1})
	check(err)
	if len(res.Jobs) != 1 {
		t.Fatal(res.Jobs)
	}
	j := res.Jobs[0]
	if j.InstanceId != first || j.Step != "Pay" || j.Process != "Payment" || j.MaxAttempts != 3 || j.IdempotencyKey != tenant+"/"+first+"/Pay" ||
		j.Variables.Fields["amount"].GetNumberValue() != 25000000 || j.Lease == "" || !j.Expires.AsTime().After(time.Now()) {
		t.Fatal(j)
	}
	key := &workerpb.JobKey{Tenant: tenant, InstanceId: j.InstanceId, Step: j.Step, Revision: j.Revision, Lease: j.Lease}
	hb, err := client.Heartbeat(as("worker"), &workerpb.HeartbeatRequest{Job: key})
	check(err)
	if !hb.Expires.AsTime().After(time.Now().Add(20 * time.Second)) {
		t.Fatal(hb)
	}
	stale := &workerpb.JobKey{Tenant: tenant, InstanceId: j.InstanceId, Step: j.Step, Revision: j.Revision, Lease: uuid.NewString()}
	if _, err := client.Heartbeat(as("worker"), &workerpb.HeartbeatRequest{Job: stale}); status.Code(err) != codes.Aborted {
		t.Fatal("stale heartbeat", err)
	}
	if _, err := client.CompleteJob(as("worker"), &workerpb.CompleteJobRequest{Job: key, Output: mustStruct(t, map[string]any{"receipt": 1.5})}); status.Code(err) != codes.InvalidArgument {
		t.Fatal("fractional output", err)
	}
	done, err := client.CompleteJob(as("worker"), &workerpb.CompleteJobRequest{Job: key, Output: mustStruct(t, map[string]any{"receipt": "r-A"})})
	check(err)
	if done.Status != "completed" {
		t.Fatal(done)
	}
	if _, err := client.CompleteJob(as("worker"), &workerpb.CompleteJobRequest{Job: key, Output: mustStruct(t, map[string]any{"receipt": "r-A"})}); status.Code(err) != codes.Aborted {
		t.Fatal("second completion", err)
	}
	i, err := e.Get(ctx, tenant, first)
	check(err)
	if i.Variables["receipt"] != "r-A" || i.Actor != "w" {
		t.Fatal(i.Variables, i.Actor)
	}

	// worker.Run: the first attempt fails and retries, the second completes.
	second := start("B")
	var calls atomic.Int32
	run, stop := context.WithCancel(as("worker"))
	finished := make(chan error, 1)
	go func() {
		finished <- worker.Run(run, client, worker.Options{Tenant: tenant, Worker: "pay", Concurrency: 2, Wait: 2 * time.Second, Logf: t.Logf},
			func(ctx context.Context, job *workerpb.Job) (map[string]any, error) {
				if calls.Add(1) == 1 {
					if job.Failures != 0 {
						t.Error("first attempt", job.Failures)
					}
					return nil, errors.New("gateway timeout")
				}
				return map[string]any{"receipt": "r-" + job.BusinessKey}, nil
			})
	}()
	deadline := time.Now().Add(15 * time.Second)
	for {
		check(e.Tick(ctx))
		i, err = e.Get(ctx, tenant, second)
		check(err)
		if i.Status == "completed" || time.Now().After(deadline) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	stop()
	check(<-finished)
	if i.Status != "completed" || i.Variables["receipt"] != "r-B" || calls.Load() != 2 {
		t.Fatal(i.Status, i.Variables, calls.Load())
	}
	history, err := e.History(ctx, tenant, second)
	check(err)
	failed := false
	for _, h := range history {
		failed = failed || h.Action == "fail" && h.Failure == "gateway timeout"
	}
	if !failed {
		t.Fatal("failure not recorded")
	}

	// A lost lease cancels the handler, and Run reports nothing for the job.
	third := start("C")
	running, lost := make(chan struct{}), make(chan error, 1)
	run, stop = context.WithCancel(as("worker"))
	go func() {
		finished <- worker.Run(run, client, worker.Options{Tenant: tenant, Worker: "pay", Wait: time.Second, Heartbeat: 100 * time.Millisecond},
			func(ctx context.Context, job *workerpb.Job) (map[string]any, error) {
				close(running)
				<-ctx.Done()
				lost <- ctx.Err()
				return map[string]any{"receipt": "late"}, nil
			})
	}()
	<-running
	i, err = e.Get(ctx, tenant, third)
	check(err)
	_, err = e.Cancel(ctx, tenant, third, i.Revision)
	check(err)
	select {
	case err := <-lost:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("handler kept running after the lease was lost")
	}
	stop()
	check(<-finished)
	if i, _ = e.Get(ctx, tenant, third); i.Status != "cancelled" || i.Variables["receipt"] != nil {
		t.Fatal(i.Status, i.Variables)
	}

	// Run returns on errors that a retry cannot fix.
	err = worker.Run(as("approver"), client, worker.Options{Tenant: tenant, Worker: "pay"}, nil)
	if status.Code(err) != codes.PermissionDenied {
		t.Fatal(err)
	}
}

func mustStruct(t *testing.T, v map[string]any) *structpb.Struct {
	s, err := structpb.NewStruct(v)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
