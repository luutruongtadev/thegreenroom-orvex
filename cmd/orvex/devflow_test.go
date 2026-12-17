package main

import (
	"bytes"
	"context"
	"net"
	"net/http/httptest"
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

// devFlow starts a flow of "orvex dev init" in a fresh git project, with a
// worker running its commands, and returns what a test needs to drive it.
func devFlow(t *testing.T, flow, format string, vars map[string]any) (ctx context.Context, e *engine.Engine, tenant, id, root string) {
	t.Helper()
	url := os.Getenv("ORVEX_TEST_DB")
	if url == "" {
		t.Skip("set ORVEX_TEST_DB")
	}
	root = t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "t@t"}, {"config", "user.name", "t"}, {"commit", "-q", "--allow-empty", "-m", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
	}
	if _, err := devkit.Setup(root); err != nil {
		t.Fatal(err)
	}
	if _, _, err := devkit.Example(root, flow, format == ".yaml"); err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile(filepath.Join(root, "flows", flow+format))
	if err != nil {
		t.Fatal(err)
	}
	ctx = context.Background()
	tenant = uuid.NewString()
	if e, err = engine.Open(ctx, url); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	dep, err := e.Deploy(ctx, tenant, engine.Definition{Format: format, Source: string(source)})
	if err != nil {
		t.Fatal(err)
	}
	i, err := e.Start(ctx, tenant, engine.StartRequest{Deployment: dep, BusinessKey: "k", Variables: vars})
	if err != nil {
		t.Fatal(err)
	}
	l := bufconn.Listen(1 << 20)
	s := workerGRPC(e, nil)
	go s.Serve(l)
	t.Cleanup(s.Stop)
	conn, err := grpc.NewClient("passthrough:///orvex", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return l.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	run, stop := context.WithCancel(ctx)
	t.Cleanup(stop)
	r := &devkit.Runner{Root: root}
	go worker.Run(run, workerpb.NewWorkerClient(conn), worker.Options{Tenant: tenant, Worker: devkit.Worker, Wait: time.Second, Logf: t.Logf}, r.Handle)
	return ctx, e, tenant, i.ID, root
}

// approveAt waits for the run to stop at a person step, answers it, and returns
// the variables at that moment.
func approveAt(t *testing.T, ctx context.Context, e *engine.Engine, tenant, id, step string) map[string]any {
	t.Helper()
	var wait engine.Wait
	var got engine.Instance
	for deadline := time.Now().Add(20 * time.Second); wait.Step != step; time.Sleep(50 * time.Millisecond) {
		var err error
		if got, err = e.Get(ctx, tenant, id); err != nil {
			t.Fatal(err)
		}
		for _, w := range got.Waits {
			wait = w
		}
		if time.Now().After(deadline) {
			t.Fatalf("flow did not reach %s: %s %+v", step, got.Status, got.Waits)
		}
	}
	if _, err := e.Complete(ctx, tenant, id, engine.Command{Step: wait.Step, Revision: wait.Revision, Output: map[string]any{"accept": true}}); err != nil {
		t.Fatal(err)
	}
	return got.Variables
}

func completed(t *testing.T, ctx context.Context, e *engine.Engine, tenant, id string) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		got, err := e.Get(ctx, tenant, id)
		if err == nil && got.Status == "completed" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("run did not complete", got.Status, got.Waits)
		}
	}
}

func gitOut(t *testing.T, root string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatal(string(out))
	}
	return strings.TrimSpace(string(out))
}

// The solo flow that "orvex dev init" writes, drawn as BPMN or written as YAML,
// runs from plan to commit in a worktree of its own, stops for the person, and
// leaves the main branch alone.
func TestSoloFlowRunsEndToEnd(t *testing.T) {
	for _, format := range []string{".bpmn", ".yaml"} {
		t.Run(format, func(t *testing.T) {
			ctx, e, tenant, id, root := devFlow(t, "solo", format, map[string]any{"task": "add a flag"})
			vars := approveAt(t, ctx, e, tenant, id, "Approve")
			if vars["tested"] != true || !strings.Contains(vars["plan"].(string), "add a flag") {
				t.Fatalf("results of the agent steps missing: %v", vars)
			}
			completed(t, ctx, e, tenant, id)
			if log := gitOut(t, root, "log", "--format=%s", "orvex/"+id[:8]); !strings.HasPrefix(log, "add a flag") {
				t.Fatalf("the commit must land on the run's branch: %q", log)
			}
			if main := gitOut(t, root, "log", "--format=%s", "-1"); main != "init" {
				t.Fatalf("the main checkout must be untouched: %q", main)
			}
			if _, err := os.Stat(devkit.LogPath(root, id, "Code")); err != nil {
				t.Fatal("step log missing:", err)
			}
		})
	}
}

// Three agents work in parallel worktrees, the merge gate joins them, and the
// main branch moves only after the approval.
func TestParallelFlowMergesBehindTheGate(t *testing.T) {
	for _, format := range []string{".bpmn", ".yaml"} {
		t.Run(format, func(t *testing.T) {
			ctx, e, tenant, id, root := devFlow(t, "parallel", format, map[string]any{"feature": "f", "fix": "x", "tests": "t"})
			vars := approveAt(t, ctx, e, tenant, id, "Approve")
			if vars["integrated"] != true || vars["featureOk"] != true || vars["fixOk"] != true || vars["testsOk"] != true {
				t.Fatalf("the branches must all pass and merge: %v", vars)
			}
			if _, err := os.Stat(filepath.Join(root, "feature.txt")); err == nil {
				t.Fatal("the main branch must not move before the approval")
			}
			completed(t, ctx, e, tenant, id)
			for _, f := range []string{"feature.txt", "fix.txt", "tests.txt"} {
				if _, err := os.Stat(filepath.Join(root, f)); err != nil {
					t.Fatal("the approved result must reach the main branch:", f, err)
				}
			}
		})
	}
}

// "orvex dev run FILE" runs whatever flow the file draws: it loads the file
// when it changed, and reuses the loaded version when it did not.
func TestRunTakesTheFlowFile(t *testing.T) {
	url := os.Getenv("ORVEX_TEST_DB")
	if url == "" {
		t.Skip("set ORVEX_TEST_DB")
	}
	ctx := context.Background()
	e, err := engine.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	tenant := uuid.NewString()
	if _, err := e.SaveTenant(ctx, engine.Tenant{ID: tenant, Name: tenant}, true); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(engineRouter(e, nil))
	defer srv.Close()
	c := &devClient{base: srv.URL + "/api/v1/tenants/" + tenant}
	dir := t.TempDir()
	path := filepath.Join(dir, "mine.yaml")
	flow := `apiVersion: orvex/v1
kind: Workflow
metadata: {id: MyFlow}
spec:
  variables: {goal: string}
  start: Ask
  steps:
    Ask: {type: human, next: Done}
    Done: {type: end}
`
	os.WriteFile(path, []byte(flow), 0o600)
	t.Chdir(dir)
	var out bytes.Buffer
	for range 2 {
		if err := devRun(c, []string{"-var", "goal=x", path}, &out); err != nil {
			t.Fatal(err)
		}
	}
	versions, _ := e.Versions(ctx, tenant, "MyFlow")
	if len(versions) != 1 {
		t.Fatalf("an unchanged file must not be loaded again: %v\n%s", versions, out.String())
	}
	os.WriteFile(path, []byte(strings.Replace(flow, "Ask: {type: human", "Ask: {type: human, name: Ask me", 1)), 0o600)
	if err := devRun(c, []string{path}, &out); err != nil {
		t.Fatal(err)
	}
	if versions, _ = e.Versions(ctx, tenant, "MyFlow"); len(versions) != 2 {
		t.Fatalf("a changed file must be loaded: %v", versions)
	}
	if err := devRun(c, []string{"MyFlow"}, &out); err != nil {
		t.Fatal("a loaded process can still be run by name:", err)
	}
	if err := devRun(c, []string{filepath.Join(dir, "missing.bpmn")}, &out); err == nil {
		t.Fatal("a missing file must be an error")
	}
}
