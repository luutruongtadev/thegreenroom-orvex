package devkit

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/api/workerpb"
	"google.golang.org/protobuf/types/known/structpb"
)

func project(t *testing.T, config string, git bool) *Runner {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ConfigFile), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	if git {
		for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "t@t"}, {"config", "user.name", "t"}, {"commit", "-q", "--allow-empty", "-m", "init"}} {
			if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
				t.Fatal(string(out))
			}
		}
	}
	return &Runner{Root: root}
}

func job(t *testing.T, step string, vars map[string]any) *workerpb.Job {
	t.Helper()
	v, err := structpb.NewStruct(vars)
	if err != nil {
		t.Fatal(err)
	}
	return &workerpb.Job{InstanceId: "0123456789abcdef", Step: step, Variables: v}
}

func TestUntilLoopFeedsFailuresBack(t *testing.T) {
	r := project(t, `steps:
  Code:
    run: |
      if [ "$ORVEX_ROUND" = 2 ]; then echo fixed > ok.txt; fi
      echo "round $ORVEX_ROUND saw: $ORVEX_FEEDBACK" > seen$ORVEX_ROUND.txt
    until: sh -c 'test -f ok.txt || { echo missing ok.txt; exit 1; }'
    rounds: 3
    ok: tested
`, false)
	out, err := r.Handle(context.Background(), job(t, "Code", nil))
	if err != nil || out["tested"] != true {
		t.Fatal(out, err)
	}
	seen, err := os.ReadFile(filepath.Join(r.Root, "seen2.txt"))
	if err != nil || !strings.Contains(string(seen), "missing ok.txt") {
		t.Fatalf("the second round must see the failed check: %q %v", seen, err)
	}
}

func TestChecksThatNeverPassAnswerFalse(t *testing.T) {
	r := project(t, "steps:\n  Code: {run: 'true', until: 'false', rounds: 2, ok: tested}\n", false)
	out, err := r.Handle(context.Background(), job(t, "Code", nil))
	if err != nil || out["tested"] != false {
		t.Fatal(out, err)
	}
}

func TestExitCodesAndCapture(t *testing.T) {
	r := project(t, `steps:
  Plan: {run: "echo the plan", capture: plan}
  Test: {run: "exit 3", ok: tested}
  Broken: {run: "exit 2"}
`, false)
	if out, err := r.Handle(context.Background(), job(t, "Plan", nil)); err != nil || out["plan"] != "the plan" {
		t.Fatal(out, err)
	}
	if out, err := r.Handle(context.Background(), job(t, "Test", nil)); err != nil || out["tested"] != false {
		t.Fatal("a failing exit with ok is an answer", out, err)
	}
	if _, err := r.Handle(context.Background(), job(t, "Broken", nil)); err == nil || !strings.Contains(err.Error(), "exited with 2") {
		t.Fatal("a failing exit without ok is an error", err)
	}
	if _, err := r.Handle(context.Background(), job(t, "Missing", nil)); err == nil || !strings.Contains(err.Error(), "no command for step") {
		t.Fatal(err)
	}
}

// Variables reach the command as data. Shell syntax inside them must not run.
func TestVariablesAreNotInterpreted(t *testing.T) {
	r := project(t, "steps:\n  Plan: {run: 'printf %s \"$ORVEX_VAR_TASK\"', capture: plan}\n", false)
	task := `x"; touch pwned; echo "$(id)`
	out, err := r.Handle(context.Background(), job(t, "Plan", map[string]any{"task": task}))
	if err != nil || out["plan"] != task {
		t.Fatal(out, err)
	}
	if _, err := os.Stat(filepath.Join(r.Root, "pwned")); err == nil {
		t.Fatal("the task text was executed")
	}
}

func TestTimeoutStopsTheWholeProcessGroup(t *testing.T) {
	r := project(t, "steps:\n  Slow: {run: 'sleep 30 & sleep 30', timeout: 300ms}\n", false)
	started := time.Now()
	_, err := r.Handle(context.Background(), job(t, "Slow", nil))
	if err == nil || !strings.Contains(err.Error(), "stopped after") || time.Since(started) > 5*time.Second {
		t.Fatal(err, time.Since(started))
	}
}

func TestEachRunGetsItsOwnWorktree(t *testing.T) {
	r := project(t, "steps:\n  Code: {run: 'pwd > where.txt; git branch --show-current >> where.txt'}\n", true)
	if _, err := r.Handle(context.Background(), job(t, "Code", nil)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(r.Root, StateDir, "worktrees", "01234567", "where.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "worktrees/01234567") || !strings.Contains(string(data), "orvex/01234567") {
		t.Fatal(string(data))
	}
	if _, err := os.Stat(filepath.Join(r.Root, "where.txt")); err == nil {
		t.Fatal("the command must not touch the main checkout")
	}
	if out, _ := exec.Command("git", "-C", r.Root, "status", "--porcelain").Output(); strings.Contains(string(out), StateDir) {
		t.Fatalf("the kit's own directory must stay out of git status: %s", out)
	}
}

func TestInitNeverOverwritesAndLoads(t *testing.T) {
	for _, yaml := range []bool{false, true} {
		dir := t.TempDir()
		if _, err := Setup(dir); err != nil {
			t.Fatal(err)
		}
		if again, err := Setup(dir); err != nil || len(again) != 0 {
			t.Fatal("setup must keep an existing orvex.dev.yaml", again, err)
		}
		for _, flow := range Flows() {
			if _, _, err := Example(dir, flow, yaml); err != nil {
				t.Fatal(flow, err)
			}
			if _, _, err := Example(dir, flow, yaml); err == nil || !strings.Contains(err.Error(), "already exists") {
				t.Fatal("second copy of", flow, err)
			}
		}
		cfg, err := Load(dir)
		if err != nil {
			t.Fatal("the shipped configuration must load:", err)
		}
		for _, step := range []string{"Plan", "Code", "Feature", "Fix", "Tests", "Integrate", "Promote"} {
			if _, ok := cfg.Steps[step]; !ok {
				t.Fatalf("step %s missing (yaml=%v)", step, yaml)
			}
		}
		if cfg.Steps["Integrate"].Merge[0] != "*" || cfg.Steps["Feature"].Worktree != "feature" {
			t.Fatalf("drawn steps must carry their settings: %+v", cfg.Steps["Integrate"])
		}
	}
	if _, _, err := Example(t.TempDir(), "nope", false); err == nil {
		t.Fatal("unknown flow")
	}
}

// Whatever way a team draws the diagram, the commands come from the file: any
// task id, and extra workers named in the file.
func TestDrawnCommandsFromAnyDiagram(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "flows"), 0o755)
	os.WriteFile(filepath.Join(dir, ConfigFile), []byte("workers: [claude, codex]\n"), 0o600)
	bpmn := func(steps string) string {
		return `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:zeebe="http://camunda.org/schema/zeebe/1.0"><process id="P">` + steps + `</process></definitions>`
	}
	os.WriteFile(filepath.Join(dir, "flows", "a.bpmn"), []byte(bpmn(`
<serviceTask id="Activity_0x1"><extensionElements><zeebe:taskDefinition type="claude"/>
<zeebe:properties><zeebe:property name="orvex.dev" value='{"run":"claude -p hi","worktree":"backend","timeout":"10m"}'/></zeebe:properties></extensionElements></serviceTask>`)), 0o600)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s := cfg.Steps["Activity_0x1"]; s.Run != "claude -p hi" || s.Worktree != "backend" || s.Timeout != 10*time.Minute {
		t.Fatalf("%+v", s)
	}
	if len(cfg.Workers) != 2 || cfg.Workers[0] != "claude" {
		t.Fatal(cfg.Workers)
	}
	os.WriteFile(filepath.Join(dir, "flows", "b.bpmn"), []byte(bpmn(`<serviceTask id="Activity_0x1"><extensionElements><zeebe:properties><zeebe:property name="orvex.dev" value='{"run":"x"}'/></zeebe:properties></extensionElements></serviceTask>`)), 0o600)
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "already defined") {
		t.Fatal("a step id may be defined once", err)
	}
	os.WriteFile(filepath.Join(dir, "flows", "b.bpmn"), []byte(bpmn(`<serviceTask id="X"><extensionElements><zeebe:properties><zeebe:property name="orvex.dev" value='{"run":"x","bogus":1}'/></zeebe:properties></extensionElements></serviceTask>`)), 0o600)
	if _, err := Load(dir); err == nil {
		t.Fatal("unknown keys in orvex.dev must be refused")
	}
}

// A merge step with "*" takes every other branch of the run, so a team can draw
// four agents, or two, without touching the merge step.
func TestMergeAllBranchesOfTheRun(t *testing.T) {
	r := project(t, `steps:
  A: {worktree: a, run: "echo a > a.txt"}
  B: {worktree: b, run: "echo b > b.txt"}
  C: {worktree: c, run: "echo c > c.txt"}
  D: {worktree: d, run: "echo d > d.txt"}
  Gate: {worktree: gate, merge: ["*"], until: "test -f a.txt && test -f b.txt && test -f c.txt && test -f d.txt", ok: merged}
`, true)
	ctx := context.Background()
	for _, step := range []string{"A", "B", "C", "D"} {
		if _, err := r.Handle(ctx, job(t, step, nil)); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := r.Handle(ctx, job(t, "Gate", nil)); err != nil || out["merged"] != true {
		t.Fatal(out, err)
	}
}

func commit(t *testing.T, dir, file, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", "change " + file}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
	}
}

func worktree(r *Runner, name string) string {
	return filepath.Join(r.Root, StateDir, "worktrees", "01234567-"+name)
}

// Steps that run side by side work in separate worktrees; the merge gate joins
// them, and the main branch moves only on promote.
func TestParallelWorktreesMergeAndPromote(t *testing.T) {
	r := project(t, `steps:
  A: {worktree: a, run: "echo a > a.txt && git add -A && git commit -qm a"}
  B: {worktree: b, run: "echo b > b.txt && git add -A && git commit -qm b"}
  Gate:
    worktree: gate
    merge: [a, b]
    until: test -f a.txt && test -f b.txt
    ok: merged
  Ship: {promote: gate}
`, true)
	ctx := context.Background()
	for _, step := range []string{"A", "B"} {
		if _, err := r.Handle(ctx, job(t, step, nil)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(worktree(r, "a"), "b.txt")); err == nil {
		t.Fatal("worktrees must not see each other's files")
	}
	out, err := r.Handle(ctx, job(t, "Gate", nil))
	if err != nil || out["merged"] != true {
		t.Fatal(out, err)
	}
	if _, err := os.Stat(filepath.Join(r.Root, "a.txt")); err == nil {
		t.Fatal("the main branch must not move before promote")
	}
	if _, err := r.Handle(ctx, job(t, "Ship", nil)); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"a.txt", "b.txt"} {
		if _, err := os.Stat(filepath.Join(r.Root, f)); err != nil {
			t.Fatal("promote must bring", f, err)
		}
	}
}

// Two agents editing the same file is a conflict at the gate, reported with the
// file name, and nothing reaches the main branch.
func TestMergeGateReportsConflicts(t *testing.T) {
	r := project(t, `steps:
  A: {worktree: a, run: "echo one > shared.txt && git add -A && git commit -qm a"}
  B: {worktree: b, run: "echo two > shared.txt && git add -A && git commit -qm b"}
  Gate: {worktree: gate, merge: [a, b], ok: merged, capture: report}
  Ship: {promote: gate}
`, true)
	ctx := context.Background()
	for _, step := range []string{"A", "B"} {
		if _, err := r.Handle(ctx, job(t, step, nil)); err != nil {
			t.Fatal(err)
		}
	}
	out, err := r.Handle(ctx, job(t, "Gate", nil))
	if err != nil || out["merged"] != false || !strings.Contains(out["report"].(string), "shared.txt") {
		t.Fatal(out, err)
	}
	if status, _ := exec.Command("git", "-C", worktree(r, "gate"), "status", "--porcelain").Output(); len(status) != 0 {
		t.Fatalf("a conflicting merge must be aborted cleanly: %s", status)
	}
	if _, err := os.Stat(filepath.Join(r.Root, "shared.txt")); err == nil {
		t.Fatal("nothing may reach the main branch")
	}
}

// The main branch is never overwritten: if it moved, promote refuses.
func TestPromoteRefusesWhenMainMoved(t *testing.T) {
	r := project(t, `steps:
  A: {worktree: a, run: "echo a > a.txt && git add -A && git commit -qm a"}
  Ship: {promote: a}
`, true)
	ctx := context.Background()
	if _, err := r.Handle(ctx, job(t, "A", nil)); err != nil {
		t.Fatal(err)
	}
	commit(t, r.Root, "other.txt", "someone else")
	if _, err := r.Handle(ctx, job(t, "Ship", nil)); err == nil || !strings.Contains(err.Error(), "cannot fast-forward") {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(r.Root, "other.txt")); err != nil {
		t.Fatal("their commit must still be there")
	}
}

func replay(t *testing.T, file string) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("testdata", file))
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "agent")
	os.WriteFile(script, []byte("#!/bin/sh\ncat "+shellQuote(abs)+"\n"), 0o755)
	return script
}

// A real Claude Code session, recorded: the step answers with its final text.
func TestClaudeStepReadsTheStream(t *testing.T) {
	r := project(t, "steps:\n  Ask: {agent: claude, bin: "+replay(t, "claude-stream.jsonl")+", prompt: 'Run ${task}', capture: answer, ok: ok}\n", false)
	out, err := r.Handle(context.Background(), job(t, "Ask", map[string]any{"task": "echo hello"}))
	if err != nil || out["answer"] != "done" || out["ok"] != true {
		t.Fatal(out, err)
	}
	log, _ := os.ReadFile(LogPath(r.Root, "0123456789abcdef", "Ask"))
	for _, want := range []string{"[tool] Bash", "[text] done", "cost 0.1928"} {
		if !strings.Contains(string(log), want) {
			t.Fatalf("log lacks %q:\n%s", want, log)
		}
	}
}

func TestCodexStepReadsTheStream(t *testing.T) {
	r := project(t, "steps:\n  Ask: {agent: codex, bin: "+replay(t, "codex-exec.jsonl")+", prompt: go, capture: answer}\n", false)
	out, err := r.Handle(context.Background(), job(t, "Ask", nil))
	if err != nil || out["answer"] != "Added the flag." {
		t.Fatal(out, err)
	}
	log, _ := os.ReadFile(LogPath(r.Root, "0123456789abcdef", "Ask"))
	if !strings.Contains(string(log), "[tool] shell bash -lc ls") || !strings.Contains(string(log), "[tool] apply_patch") {
		t.Fatal(string(log))
	}
}

// The prompt reaches the agent as one argument: variables cannot inject flags
// or shell syntax, and a failed check is handed back to it.
func TestAgentPromptAndFeedback(t *testing.T) {
	script := filepath.Join(t.TempDir(), "agent")
	os.WriteFile(script, []byte(`#!/bin/sh
for a in "$@"; do printf '%s\n' "$a" >> "$ORVEX_WORKTREE/args.txt"; done
echo '{"type":"result","subtype":"success","is_error":false,"result":"ok","total_cost_usd":0}'
`), 0o755)
	r := project(t, "steps:\n  Ask: {agent: claude, bin: "+script+", prompt: 'Do ${task}', until: 'test -f never', rounds: 2, ok: ok}\n", false)
	out, err := r.Handle(context.Background(), job(t, "Ask", map[string]any{"task": "x; --dangerously-skip-permissions $(id)"}))
	if err != nil || out["ok"] != false {
		t.Fatal(out, err)
	}
	args, _ := os.ReadFile(filepath.Join(r.Root, "args.txt"))
	if !strings.Contains(string(args), "Do x; --dangerously-skip-permissions $(id)\n") {
		t.Fatalf("the prompt must be one literal argument:\n%s", args)
	}
	if strings.Contains(string(args), "\n--dangerously-skip-permissions\n") {
		t.Fatal("a variable became a flag")
	}
	if !strings.Contains(string(args), "The check `test -f never` failed") {
		t.Fatalf("round 2 must get the failed check:\n%s", args)
	}
}

func TestAgentStepsAreChecked(t *testing.T) {
	for _, bad := range []string{
		"steps:\n  A: {agent: claude}\n",                       // no prompt
		"steps:\n  A: {agent: claude, prompt: x, run: y}\n",    // both
		"steps:\n  A: {agent: codex, prompt: x, gate: true}\n", // codex has no hook
		"steps:\n  A: {agent: gpt, prompt: x}\n",               // unknown
		"steps:\n  A: {run: x, gate: true}\n",                  // gate without agent
	} {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, ConfigFile), []byte(bad), 0o600)
		if _, err := Load(dir); err == nil {
			t.Fatalf("accepted: %s", bad)
		}
	}
}

// The hook refuses when it cannot reach the gate.
func TestHookFailsClosed(t *testing.T) {
	out := AskGate([]byte(`{"tool_name":"Bash","tool_input":{"command":"ls"}}`), "http://127.0.0.1:1/gate", "x")
	if !strings.Contains(string(out), `"permissionDecision":"deny"`) {
		t.Fatal(string(out))
	}
	if out := AskGate([]byte(`garbage`), "", ""); !strings.Contains(string(out), `"deny"`) {
		t.Fatal(string(out))
	}
}
