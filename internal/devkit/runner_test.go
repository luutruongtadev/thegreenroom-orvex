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

func TestInitNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	if _, err := Init(dir, "solo"); err != nil {
		t.Fatal(err)
	}
	if _, err := Init(dir, "solo"); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatal(err)
	}
	if _, err := Init(t.TempDir(), "nope"); err == nil {
		t.Fatal("unknown flow")
	}
	if _, err := Load(dir); err != nil {
		t.Fatal("the shipped configuration must load:", err)
	}
}
