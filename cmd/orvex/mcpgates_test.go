package main

import (
	"errors"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/devkit"
	"testing"
)

func TestPluginMergeSafety(t *testing.T) {
	root := devRepo(t)
	base, e := devkit.Head(root)
	if e != nil {
		t.Fatal(e)
	}
	r := &devkit.Runner{Root: root}
	cfg := &devkit.Config{}
	const run = "0123456789123456"
	gate := devkit.Step{Worktree: "candidate", Merge: []string{"one", "two"}, Until: "true"}
	pins := map[string]string{}
	write := func(name string) string {
		dir, e := r.SessionDir(cfg, run, devkit.Step{Worktree: name}, "")
		if e != nil {
			t.Fatal(e)
		}
		putFixture(t, dir, "common", name)
		testGit(t, dir, "add", ".")
		testGit(t, dir, "commit", "-qm", name)
		pins[name], _ = devkit.Head(dir)
		return dir
	}
	first := write("one")
	write("two")
	before := pins["two"]
	pins["two"] = base
	if _, e := r.Integration(t.Context(), cfg, run, gate, base, "", pins); e == nil {
		t.Fatal("accepted moved ref")
	}
	pins["two"] = before
	got, e := r.Integration(t.Context(), cfg, run, gate, base, "", pins)
	if !errors.Is(e, devkit.ErrCheckFailed) || got.Outcome != "conflict" {
		t.Fatal(got, e)
	}
	if h, _ := devkit.Head(root); h != base {
		t.Fatal("changed main")
	}
	testGit(t, root, "worktree", "remove", first)
	restored, e := r.SessionDir(cfg, run, devkit.Step{Worktree: "one"}, "")
	head, _ := devkit.Head(restored)
	if e != nil || head != pins["one"] {
		t.Fatal(e, head)
	}
	testGit(t, root, "commit", "-qm", "moved", "--allow-empty")
	if got, e := r.Integration(t.Context(), cfg, run, gate, base, got.Commit, pins); e == nil || got.Outcome != "stale_base" {
		t.Fatal(got, e)
	}
}
func TestPluginContract(t *testing.T) {
	dir := devRepo(t)
	c := devkit.Contract{Allow: []string{"src/**"}, Deny: []string{"src/test/**"}}
	for path, allowed := range map[string]bool{"src/demo/a": true, "src/test/x": false, "../src/a": false, ".env": false, "src/../../x": false} {
		if c.ToolAllowed(dir, "Write", object{"file_path": path}) != allowed {
			t.Fatal(path)
		}
	}
	if (devkit.Contract{ReadOnly: true}).ToolAllowed(dir, "Bash", object{}) {
		t.Fatal("read only")
	}
	sha, _ := devkit.Head(dir)
	if _, e := (devkit.Contract{RequireChanges: true}).Audit(dir, sha); e == nil {
		t.Fatal("unchanged baseline accepted")
	}
	c.Checks = []devkit.Check{{ID: "build", Command: "true"}, {ID: "test", Command: "echo token=SECRET; exit 3"}}
	checks, pass, e := c.Verify(t.Context(), dir, sha, "")
	if e != nil || pass || len(checks) != 2 || checks[1].Detail != "[redacted]" || checks[1].Exit != 3 {
		t.Fatal(checks, e)
	}
	c.Checks = append(c.Checks, c.Checks[0])
	if c.Validate() == nil {
		t.Fatal("duplicate check")
	}
}
