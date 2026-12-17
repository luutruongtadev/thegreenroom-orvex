package main

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/luutruongtadev/thegreenroom-orvex/api/workerpb"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/devkit"
	"github.com/luutruongtadev/thegreenroom-orvex/worker"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

// The solo flow that "orvex dev init" writes runs from plan to commit in a
// worktree of its own, stops for the person, and leaves the main branch alone.
func TestSoloFlowRunsEndToEnd(t *testing.T) {
	url := os.Getenv("ORVEX_TEST_DB")
	if url == "" {
		t.Skip("set ORVEX_TEST_DB")
	}
	root := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "t@t"}, {"config", "user.name", "t"}, {"commit", "-q", "--allow-empty", "-m", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
	}
	if _, err := devkit.Init(root, "solo"); err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile(filepath.Join(root, "flows", "solo.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	tenant := uuid.NewString()
	e, err := engine.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	dep, err := e.Deploy(ctx, tenant, engine.Definition{Format: ".yaml", Source: string(source)})
	if err != nil {
		t.Fatal(err)
	}
	i, err := e.Start(ctx, tenant, engine.StartRequest{Deployment: dep, BusinessKey: "k", Variables: map[string]any{"task": "add a flag"}})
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
	r := &devkit.Runner{Root: root}
	go worker.Run(run, workerpb.NewWorkerClient(conn), worker.Options{Tenant: tenant, Worker: devkit.Worker, Wait: time.Second, Logf: t.Logf}, r.Handle)

	var wait engine.Wait
	for deadline := time.Now().Add(20 * time.Second); wait.Step != "Approve"; time.Sleep(50 * time.Millisecond) {
		got, err := e.Get(ctx, tenant, i.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range got.Waits {
			wait = w
		}
		if time.Now().After(deadline) {
			t.Fatalf("flow did not reach Approve: %s %+v", got.Status, got.Waits)
		}
	}
	if got, _ := e.Get(ctx, tenant, i.ID); got.Variables["tested"] != true || !strings.Contains(got.Variables["plan"].(string), "add a flag") {
		t.Fatalf("results of the agent steps missing: %v", got.Variables)
	}
	if _, err := e.Complete(ctx, tenant, i.ID, engine.Command{Step: wait.Step, Revision: wait.Revision, Output: map[string]any{"accept": true}}); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		got, err := e.Get(ctx, tenant, i.ID)
		if err == nil && got.Status == "completed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("run did not complete", got.Status, got.Waits)
		}
	}
	short := i.ID[:8]
	log, err := exec.Command("git", "-C", root, "log", "--format=%s", "orvex/"+short).Output()
	if err != nil || !strings.HasPrefix(string(log), "add a flag") {
		t.Fatalf("the commit must land on the run's branch: %q %v", log, err)
	}
	main, _ := exec.Command("git", "-C", root, "log", "--format=%s", "-1").Output()
	if strings.TrimSpace(string(main)) != "init" {
		t.Fatalf("the main checkout must be untouched: %q", main)
	}
	if _, err := os.Stat(devkit.LogPath(root, i.ID, "Code")); err != nil {
		t.Fatal("step log missing:", err)
	}
}
