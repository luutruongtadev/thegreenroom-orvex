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

// An agent worker reports nested activity over gRPC while it holds the job.
func TestAgentActivityOverGRPC(t *testing.T) {
	url := os.Getenv("ORVEX_TEST_DB")
	if url == "" {
		t.Skip("set ORVEX_TEST_DB")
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
metadata: {id: Agent}
spec:
  start: Read
  steps:
    Read: {type: job, worker: agent, next: Done}
    Done: {type: end}`})
	if err != nil {
		t.Fatal(err)
	}
	i, err := e.Start(ctx, tenant, engine.StartRequest{Deployment: dep, BusinessKey: "inv-1"})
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
	handled := make(chan struct{})
	go worker.Run(run, workerpb.NewWorkerClient(conn), worker.Options{Tenant: tenant, Worker: "agent", Wait: time.Second},
		func(ctx context.Context, j *workerpb.Job) (map[string]any, error) {
			defer close(handled)
			_, read := worker.Start(ctx, worker.File, "invoice.pdf")
			read.Set("mode", "read").Set("bytes", 2048).End(nil)
			sub, agent := worker.Start(ctx, worker.Subagent, "tax_check")
			_, first := worker.Start(sub, worker.Tool, "lookup_tax_id")
			first.End(errors.New("timeout"))
			_, second := worker.Start(sub, worker.Tool, "lookup_tax_id")
			second.Set("attempt", 2).End(nil)
			agent.End(nil)
			_, model := worker.Start(ctx, worker.Model, "summarize")
			model.Usage(800, 120, 3000).End(nil)
			return map[string]any{}, nil
		})
	select {
	case <-handled:
	case <-time.After(10 * time.Second):
		t.Fatal("job not handled")
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		got, err := e.Get(ctx, tenant, i.ID)
		if err == nil && got.Status == "completed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("instance not completed", got.Status, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	stop()
	acts, err := e.Activities(ctx, tenant, i.ID, 0)
	if err != nil || len(acts) != 5 {
		t.Fatalf("%+v %v", acts, err)
	}
	byID := map[string]engine.Activity{}
	for _, a := range acts {
		byID[a.ID] = a
		if a.Status == "running" || a.Step != "Read" {
			t.Fatalf("unfinished or misplaced activity %+v", a)
		}
	}
	agent := byID["a2"]
	if agent.Kind != "subagent" || byID["a3"].Parent != "a2" || byID["a4"].Parent != "a2" {
		t.Fatalf("subagent calls must nest under it: %+v", acts)
	}
	if byID["a3"].Status != "error" || byID["a3"].Error != "timeout" || byID["a5"].OutputTokens != 120 || byID["a1"].Attributes["mode"] != "read" {
		t.Fatalf("%+v", acts)
	}
}
