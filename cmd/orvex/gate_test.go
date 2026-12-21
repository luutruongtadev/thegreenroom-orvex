package main

import (
	"context"
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/luutruongtadev/thegreenroom-orvex/api/workerpb"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/worker"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

// An agent asks before it acts, waits for an approval and stops on a denial.
func TestActionGateOverGRPC(t *testing.T) {
	url := os.Getenv("ORVEX_TEST_DB")
	if url == "" {
		t.Skip("set ORVEX_TEST_DB")
	}
	if _, err := worker.Gate(context.Background(), "transfer_money", nil); !errors.Is(err, worker.ErrDenied) {
		t.Fatal("Gate outside a job must fail closed", err)
	}
	ctx := context.Background()
	tenant := uuid.NewString()
	e, err := engine.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	dep, err := e.Deploy(ctx, tenant, engine.Definition{Format: ".yaml", Source: `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Pay}
spec:
  variables: {paid: bool}
  start: Agent
  steps:
    Agent:
      type: job
      worker: agent
      results: {paid: bool}
      outputs: {paid: paid}
      actions:
        - {tool: delete_*, decision: deny}
        - tool: transfer_money
          args: {amount: int}
          when: "args.amount > 20000000"
          decision: approve
          candidateGroups: [accounting]
        - {tool: "*", decision: allow}
      next: Done
    Done: {type: end}`})
	if err != nil {
		t.Fatal(err)
	}
	i, err := e.Start(ctx, tenant, engine.StartRequest{Deployment: dep, BusinessKey: "inv-9"})
	if err != nil {
		t.Fatal(err)
	}
	l := bufconn.Listen(1 << 20)
	s := workerGRPC(e, nil)
	go s.Serve(l)
	defer s.Stop()
	conn, err := grpc.NewClient("passthrough:///orvex", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return l.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	run, stop := context.WithCancel(ctx)
	defer stop()
	results := make(chan []error, 1)
	go worker.Run(run, workerpb.NewWorkerClient(conn), worker.Options{Tenant: tenant, Worker: "agent", Wait: time.Second},
		func(ctx context.Context, j *workerpb.Job) (map[string]any, error) {
			var errs []error
			_, err := worker.Gate(ctx, "lookup_po", map[string]any{"po": "PO-881"})
			errs = append(errs, err)
			_, err = worker.Gate(ctx, "delete_invoice", nil)
			errs = append(errs, err)
			call, span := worker.Start(ctx, worker.Tool, "transfer_money")
			d, err := worker.Gate(call, "transfer_money", map[string]any{"amount": 25_000_000})
			span.End(err)
			errs = append(errs, err)
			if d.Decider != "lan" {
				errs = append(errs, errors.New("decider missing: "+d.Decider))
			}
			results <- errs
			return map[string]any{"paid": err == nil}, nil
		})
	accountant := engine.WithGroups(engine.WithActor(ctx, "lan"), []string{"accounting"}, false)
	var pending []engine.Action
	for deadline := time.Now().Add(10 * time.Second); len(pending) == 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no approval requested")
		}
		if pending, err = e.PendingActions(accountant, tenant); err != nil {
			t.Fatal(err)
		}
	}
	yes := true
	a := pending[0]
	if _, err := e.DecideAction(accountant, tenant, a.ID, a.Step, a.Key, engine.ActionDecision{Approve: &yes, Reason: "matches PO-881"}); err != nil {
		t.Fatal(err)
	}
	var errs []error
	select {
	case errs = <-results:
	case <-time.After(15 * time.Second):
		t.Fatal("agent did not resume after the approval")
	}
	if errs[0] != nil || !errors.Is(errs[1], worker.ErrDenied) || errs[2] != nil || len(errs) != 3 {
		t.Fatal(errs)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		got, err := e.Get(ctx, tenant, i.ID)
		if err == nil && got.Status == "completed" {
			if got.Variables["paid"] != true {
				t.Fatal(got.Variables)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("instance not completed", got.Status, err)
		}
	}
	acts, err := e.Activities(ctx, tenant, i.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	nested := false
	for _, x := range acts {
		if x.Kind == "gate" && x.Name == "transfer_money" && x.Parent != "" && x.Status == "ok" {
			nested = true
		}
	}
	if !nested {
		t.Fatalf("approval must appear beneath the tool call: %+v", acts)
	}
}
