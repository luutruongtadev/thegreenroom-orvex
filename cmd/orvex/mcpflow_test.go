package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/devkit"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func sessionTest(t *testing.T) *devMCP {
	t.Helper()
	url := os.Getenv("ORVEX_TEST_DB")
	if url == "" {
		t.Skip("set ORVEX_TEST_DB")
	}
	t.Setenv("ORVEX_HOME", t.TempDir())
	e, err := engine.Open(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	root := devRepo(t)
	d := &devMCP{root: root, e: e, runner: &devkit.Runner{Root: root}, jobs: map[string]*sessionJob{}}
	t.Cleanup(func() {
		for _, j := range d.jobs {
			j.stop()
		}
		e.Close()
	})
	return d
}
func testGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, e := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); e != nil {
		t.Fatalf("%s %v", out, e)
	}
}
func TestDevMCPProtocol(t *testing.T) {
	d := sessionTest(t)
	t.Setenv("DATABASE_URL", os.Getenv("ORVEX_TEST_DB"))
	t.Chdir(d.root)
	var out bytes.Buffer
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"orvex_flow_start","arguments":{"file":"../bad","vars":{}}}}
`)
	if err := serveDevMCP(in, &out, false); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"orvex_validate_bpmn", "orvex_step_next", "orvex_promote", "relative project", "\"isError\":true"} {
		if !strings.Contains(out.String(), s) {
			t.Fatal(out.String())
		}
	}
}

func TestSessionParallel(t *testing.T) {
	d := sessionTest(t)
	model, err := os.ReadFile("../../plugin/examples/parallel.bpmn")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(d.root, "flows", "parallel.bpmn"), model, 0600); err != nil {
		t.Fatal(err)
	}
	testGit(t, d.root, "add", ".")
	testGit(t, d.root, "commit", "-qm", "flow")
	native := filepath.Join(t.TempDir(), "claude-tree")
	testGit(t, d.root, "worktree", "add", "-qb", "claude-native", native)
	var run string
	call := func(owner, name string, args object, wantErr bool) any {
		t.Helper()
		if name != "flow_start" {
			args["run"] = run
		}
		raw, _ := json.Marshal(args)
		who := sessionIdentity{Owner: owner}
		if owner == "0" {
			who.Dir = native
		}
		v, err := d.flow(context.Background(), "orvex_"+name, raw, who)
		if (err != nil) != wantErr {
			t.Fatalf("%s %s %v %v", owner, name, v, err)
		}
		return v
	}
	start := object{"file": "flows/parallel.bpmn", "vars": object{"feature": "f", "fix": "x", "tests": "t"}}
	r := call("p", "flow_start", start, false).(object)
	run = r["run"].(string)
	other := call("p", "flow_start", start, false).(object)
	if r["version"] != other["version"] {
		t.Fatal("duplicate deployment")
	}
	jobs := map[string]object{}
	for n := 0; n < 3; n++ {
		owner := fmt.Sprint(n)
		jobs[owner] = call(owner, "step_next", object{}, false).(object)
	}
	if jobs["0"]["worktree"] != native {
		t.Fatal("native worktree ignored")
	}
	for owner, j := range jobs {
		step, dir := j["step"].(string), j["worktree"].(string)
		if err := os.WriteFile(filepath.Join(dir, strings.ToLower(step)+".txt"), []byte("ok"), 0600); err != nil {
			t.Fatal(err)
		}
		testGit(t, dir, "add", ".")
		testGit(t, dir, "commit", "-qm", "ok")
		call("x", "step_done", object{"step": step, "results": object{"ok": true}}, true)
		call(owner, "step_done", object{"step": step, "results": object{"ok": true}}, false)
	}
	merge := call("p", "step_next", object{}, false).(object)
	call("p", "step_done", object{"step": "Integrate", "results": object{}}, true)
	call("p", "merge_gate", object{}, false)
	call("p", "promote", object{}, true)
	pending := call("p", "approvals", object{}, false).([]object)
	call("p", "decide", object{"key": pending[0]["key"], "reason": "reviewed", "approve": true}, false)
	call("p", "step_next", object{}, false)
	dir := merge["worktree"].(string)
	testGit(t, dir, "commit", "--allow-empty", "-qm", "changed")
	call("p", "promote", object{}, true)
	testGit(t, dir, "reset", "--soft", "HEAD^")
	call("p", "promote", object{}, false)
	if _, err := os.Stat(filepath.Join(d.root, "feature.txt")); err != nil {
		t.Fatal(err)
	}
}
