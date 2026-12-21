package main

import (
	"bytes"
	"context"
	"encoding/json"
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

// devRepo is a fresh git project with one commit and the kit's settings.
func devRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "t@t"}, {"config", "user.name", "t"}, {"commit", "-q", "--allow-empty", "-m", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
	}
	if _, err := devkit.Setup(root); err != nil {
		t.Fatal(err)
	}
	return root
}

// devFlow starts a sample flow of "orvex dev init -example" in a fresh git
// project, with a worker running its commands.
func devFlow(t *testing.T, flow, format string, vars map[string]any) (ctx context.Context, e *engine.Engine, tenant, id, root string) {
	t.Helper()
	root = devRepo(t)
	path, _, err := devkit.Example(root, flow, format == ".yaml")
	if err != nil {
		t.Fatal(err)
	}
	ctx, e, tenant, id = devStart(t, root, path, vars)
	return ctx, e, tenant, id, root
}

// devStart loads a flow file of the project in root, starts it, and runs its
// steps with the kit's runner until the test ends.
func devStart(t *testing.T, root, path string, vars map[string]any) (ctx context.Context, e *engine.Engine, tenant, id string) {
	t.Helper()
	url := os.Getenv("ORVEX_TEST_DB")
	if url == "" {
		t.Skip("set ORVEX_TEST_DB")
	}
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx = context.Background()
	tenant = uuid.NewString()
	if e, err = engine.Open(ctx, url); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	dep, err := e.Deploy(ctx, tenant, engine.Definition{Format: filepath.Ext(path), Source: string(source)})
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
	// The test binary stands in for orvex as Claude Code's hook (see TestMain).
	r := &devkit.Runner{Root: root, Hook: "ORVEX_TEST_HOOK=1 " + devkit.HookCommand(os.Args[0])}
	go worker.Run(run, workerpb.NewWorkerClient(conn), worker.Options{Tenant: tenant, Worker: devkit.Worker, Wait: time.Second, Logf: t.Logf}, r.Handle)
	return ctx, e, tenant, i.ID
}

func TestMain(m *testing.M) {
	if os.Getenv("ORVEX_TEST_HOOK") == "1" {
		if err := run([]string{"dev", "hook"}); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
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

func fakeClaude(t *testing.T) string {
	t.Helper()
	path, err := filepath.Abs("../../internal/devkit/testdata/fake-claude")
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// writeDevConfig writes orvex.dev.yaml as JSON, which YAML reads too.
func writeDevConfig(t *testing.T, root string, config map[string]any) {
	t.Helper()
	data, _ := json.Marshal(config)
	if err := os.WriteFile(filepath.Join(root, devkit.ConfigFile), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Claude Code asks the gate before each tool call through its hook: the flow's
// rules allow, deny, or hold a call until a person approves.
func TestClaudeToolCallsGoThroughTheGate(t *testing.T) {
	root := devRepo(t)
	flowLog := filepath.Join(t.TempDir(), "calls.log")
	tools, _ := json.Marshal([][]any{
		{"Write", map[string]any{"file_path": "a.txt", "content": "hi"}},
		{"Bash", map[string]any{"command": "rm -rf /"}},
		{"Bash", map[string]any{"command": "git push origin main"}},
		{"Bash", map[string]any{"command": "ls"}},
	})
	writeDevConfig(t, root, map[string]any{"steps": map[string]any{"Agent": map[string]any{
		"agent": "claude", "bin": fakeClaude(t), "prompt": "fix ${bug}", "gate": true, "capture": "answer",
		"env": map[string]string{"FAKE_TOOLS": string(tools), "FAKE_LOG": flowLog},
	}}})
	path := filepath.Join(root, "flows", "gated.yaml")
	os.WriteFile(path, []byte(`apiVersion: orvex/v1
kind: Workflow
metadata: {id: Gated}
spec:
  expressionLanguage: cel
  variables: {bug: string, answer: string}
  start: Agent
  steps:
    Agent:
      type: job
      worker: agent-cmd
      retries: 1
      inputs: {bug: bug}
      results: {answer: string}
      outputs: {answer: answer}
      actions:
        - {tool: Bash, args: {command: string}, when: 'args.command.contains("rm ")', decision: deny}
        - {tool: Bash, args: {command: string}, when: 'args.command.startsWith("git push")', decision: approve, candidateGroups: [leads]}
        - {tool: Write, decision: allow}
        - {tool: Bash, decision: allow}
      next: Done
    Done: {type: end}
`), 0o600)
	ctx, e, tenant, id := devStart(t, root, path, map[string]any{"bug": "the crash"})

	lead := engine.WithGroups(engine.WithActor(ctx, "lan"), []string{"leads"}, false)
	var pending []engine.Action
	for deadline := time.Now().Add(20 * time.Second); len(pending) == 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("git push did not wait for a lead")
		}
		pending, _ = e.PendingActions(lead, tenant)
	}
	if pending[0].Tool != "Bash" {
		t.Fatalf("%+v", pending[0])
	}
	yes := true
	if _, err := e.DecideAction(lead, tenant, pending[0].ID, pending[0].Step, pending[0].Key, engine.ActionDecision{Approve: &yes, Reason: "release day"}); err != nil {
		t.Fatal(err)
	}
	completed(t, ctx, e, tenant, id)
	calls, _ := os.ReadFile(flowLog)
	if len(calls) == 0 {
		dumpLogs(t, root)
	}
	for _, want := range []string{"Write allowed", "Bash denied", "Bash allowed: approved by lan", "Bash allowed: allowed"} {
		if !strings.Contains(string(calls), want) {
			t.Fatalf("calls lack %q:\n%s", want, calls)
		}
	}
	if got, _ := e.Get(ctx, tenant, id); got.Variables["answer"] != "done: fix the crash" {
		t.Fatalf("the prompt must carry the flow variable: %v", got.Variables)
	}
	acts, err := e.Activities(ctx, tenant, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	spans := map[string]engine.Activity{}
	var tools4, gatesUnderTools int
	var tokens, cost int64
	for _, a := range acts {
		spans[a.ID] = a
	}
	for _, a := range acts {
		switch a.Kind {
		case "tool":
			tools4++
		case "gate":
			if spans[a.Parent].Kind == "tool" {
				gatesUnderTools++
			}
		}
		tokens += a.InputTokens + a.OutputTokens
		cost += a.CostMicros
	}
	if tools4 != 4 || gatesUnderTools != 4 || tokens != 4*110+55 || cost != 10000 {
		t.Fatalf("tools %d, gates under tools %d, tokens %d, cost %d: %+v", tools4, gatesUnderTools, tokens, cost, acts)
	}
}

// A step that spends past its budget is stopped mid-run and opens an incident.
func TestClaudeStopsAtTheBudget(t *testing.T) {
	root := devRepo(t)
	flowLog := filepath.Join(t.TempDir(), "calls.log")
	var many [][]any
	for range 10 {
		many = append(many, []any{"Bash", map[string]any{"command": "ls"}})
	}
	tools, _ := json.Marshal(many)
	writeDevConfig(t, root, map[string]any{"steps": map[string]any{"Agent": map[string]any{
		"agent": "claude", "bin": fakeClaude(t), "prompt": "loop",
		"env": map[string]string{"FAKE_TOOLS": string(tools), "FAKE_LOG": flowLog, "FAKE_SLEEP": "0.3"},
	}}})
	path := filepath.Join(root, "flows", "budget.yaml")
	os.WriteFile(path, []byte(`apiVersion: orvex/v1
kind: Workflow
metadata: {id: Budgeted}
spec:
  start: Agent
  steps:
    Agent: {type: job, worker: agent-cmd, budget: {toolCalls: 2}, next: Done}
    Done: {type: end}
`), 0o600)
	ctx, e, tenant, id := devStart(t, root, path, nil)
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		got, err := e.Get(ctx, tenant, id)
		if err == nil && got.Status == "incident" {
			if !strings.Contains(got.Failure, "budget") {
				t.Fatal(got.Failure)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no incident", got.Status)
		}
	}
	time.Sleep(time.Second)
	calls, _ := os.ReadFile(flowLog)
	if n := strings.Count(string(calls), "\n"); n >= 10 {
		t.Fatalf("the agent must be stopped, it made all %d calls", n)
	}
}

func dumpLogs(t *testing.T, root string) {
	filepath.Walk(filepath.Join(root, ".orvex", "runs"), func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			data, _ := os.ReadFile(p)
			t.Logf("%s:\n%s", p, data)
		}
		return nil
	})
}

// When Dev Kit runs Claude Code, the calls Castwork's codemode makes ask
// the step's gate too: each is a tool activity under the codemode call,
// decided by the step's rules.
func TestCastworkCallsGoThroughTheStepGate(t *testing.T) {
	root := devRepo(t)
	flowLog := filepath.Join(t.TempDir(), "calls.log")
	tools, _ := json.Marshal([][]any{
		{"mcp__castwork__codemode", map[string]any{"code": "async () => ...", "inner": [][]any{
			{"mcp__fs__read_file", map[string]any{"path": "a.json"}},
			{"mcp__fs__delete_file", map[string]any{"path": "a.json"}},
		}}},
	})
	writeDevConfig(t, root, map[string]any{"steps": map[string]any{"Agent": map[string]any{
		"agent": "claude", "bin": fakeClaude(t), "prompt": "go", "gate": true,
		"env": map[string]string{"FAKE_TOOLS": string(tools), "FAKE_LOG": flowLog},
	}}})
	path := filepath.Join(root, "flows", "cast.yaml")
	os.WriteFile(path, []byte(`apiVersion: orvex/v1
kind: Workflow
metadata: {id: CastGated}
spec:
  start: Agent
  steps:
    Agent:
      type: job
      worker: agent-cmd
      retries: 1
      actions:
        - {tool: "mcp__fs__delete*", decision: deny}
        - {tool: "*", decision: allow}
      next: Done
    Done: {type: end}
`), 0o600)
	ctx, e, tenant, id := devStart(t, root, path, nil)
	completed(t, ctx, e, tenant, id)
	calls, _ := os.ReadFile(flowLog)
	for _, want := range []string{"mcp__castwork__codemode allowed", "inner mcp__fs__read_file allowed", "inner mcp__fs__delete_file denied"} {
		if !strings.Contains(string(calls), want) {
			dumpLogs(t, root)
			t.Fatalf("calls lack %q:\n%s", want, calls)
		}
	}
	acts, err := e.Activities(ctx, tenant, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	spans := map[string]engine.Activity{}
	for _, a := range acts {
		spans[a.ID] = a
	}
	under := map[string]string{}
	for _, a := range acts {
		if a.Kind == "tool" && strings.HasPrefix(a.Name, "mcp__fs__") {
			under[a.Name] = spans[a.Parent].Name + " " + a.Status
		}
	}
	if under["mcp__fs__read_file"] != "mcp__castwork__codemode ok" || under["mcp__fs__delete_file"] != "mcp__castwork__codemode error" {
		t.Fatalf("%v %+v", under, acts)
	}
}
