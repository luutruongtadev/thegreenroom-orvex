package main

import (
	"context"
	"fmt"
	"net"
	"net/http/httptest"
	"os"
	"strings"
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

const cardPayment = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Card}
spec:
  variables: {why: string}
  start: Pay
  steps:
    Pay: {type: job, worker: card, next: Done, catch: [{error: REFUSED, next: Other, outputs: {why: errorMessage}}]}
    Other: {type: end}
    Done: {type: end}
`

func TestWorkersThrowErrors(t *testing.T) {
	url := os.Getenv("ORVEX_TEST_DB")
	if url == "" {
		t.Skip("set ORVEX_TEST_DB")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	tenant := uuid.NewString()
	e, err := engine.Open(ctx, url)
	check(err)
	defer e.Close()
	dep, err := e.Deploy(ctx, tenant, engine.Definition{Format: ".yaml", Source: cardPayment})
	check(err)
	start := func() engine.Instance {
		i, err := e.Start(ctx, tenant, engine.StartRequest{Deployment: dep, BusinessKey: uuid.NewString()})
		check(err)
		return i
	}
	refused := func(id string) {
		t.Helper()
		for range 100 {
			i, err := e.Get(ctx, tenant, id)
			check(err)
			if i.Status == "completed" {
				if i.Step != "Other" || i.Variables["why"] != "expired" {
					t.Fatal(i.Step, i.Variables)
				}
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("not completed")
	}

	i := start()
	c, err := e.Claim(ctx, tenant, "card")
	check(err)
	server := httptest.NewServer(engineRouter(e, nil))
	defer server.Close()
	res, err := server.Client().Post(server.URL+"/api/v1/tenants/"+tenant+"/instances/"+i.ID+"/error", "application/json",
		strings.NewReader(fmt.Sprintf(`{"step":"Pay","revision":%d,"lease":%q,"errorCode":"REFUSED","errorMessage":"expired"}`, c.Revision, c.Lease)))
	check(err)
	if res.Body.Close(); res.StatusCode != 200 {
		t.Fatal(res.Status)
	}
	refused(i.ID)

	l := bufconn.Listen(1 << 20)
	s := workerGRPC(e, nil)
	go s.Serve(l)
	defer s.Stop()
	conn, err := grpc.NewClient("passthrough:///orvex", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return l.DialContext(ctx) }))
	check(err)
	defer conn.Close()
	i = start()
	go worker.Run(ctx, workerpb.NewWorkerClient(conn), worker.Options{Tenant: tenant, Worker: "card", Wait: time.Second},
		func(context.Context, *workerpb.Job) (map[string]any, error) {
			return nil, fmt.Errorf("charging: %w", &worker.Error{Code: "REFUSED", Message: "expired"})
		})
	refused(i.ID)
}
