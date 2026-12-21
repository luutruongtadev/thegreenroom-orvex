package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

type roleTestRun struct {
	t  *testing.T
	d  *devMCP
	id string
}

func (r *roleTestRun) call(owner, name string, args object, bad bool) any {
	r.t.Helper()
	if r.id != "" {
		args["run"] = r.id
	}
	data, _ := json.Marshal(args)
	v, e := r.d.flow(r.t.Context(), "orvex_"+name, data, sessionIdentity{Owner: owner, Dir: r.d.root})
	if (e != nil) != bad {
		r.t.Fatalf("%s %s: %v %v", owner, name, v, e)
	}
	return v
}
func (r *roleTestRun) next(owner string) object {
	r.t.Helper()
	return r.call(owner, "step_next", object{}, false).(object)
}
func (r *roleTestRun) submit(owner string, j object, out object, bad bool) any {
	r.t.Helper()
	return r.call(owner, "agent_done", object{"assignment": j["assignment"], "step": j["step"], "results": out}, bad)
}
func (r *roleTestRun) start(file string) {
	r.t.Helper()
	testGit(r.t, r.d.root, "add", ".")
	testGit(r.t, r.d.root, "commit", "-qm", "fixture")
	r.id = r.call("parent", "flow_start", object{"file": file, "vars": object{"task": "example"}}, false).(object)["run"].(string)
}
func newRoleRun(t *testing.T, template string) *roleTestRun {
	t.Helper()
	d := sessionTest(t)
	v, e := d.initFlow(template)
	if e != nil {
		t.Fatal(e)
	}
	r := &roleTestRun{t, d, ""}
	r.start(v.(object)["file"].(string))
	return r
}
func TestRoleParallel(t *testing.T) {
	for _, template := range []string{"team-review", "release"} {
		t.Run(template, func(t *testing.T) {
			r := newRoleRun(t, template)
			a, b := r.next("alice"), r.next("bob")
			if a["role"] != "correctness" || b["role"] != "risk" || r.next("mallory")["step"] != nil || a["assignment"] != r.next("alice")["assignment"] {
				t.Fatal(a, b)
			}
			r.call("alice", "step_done", object{"step": "Inspect", "results": object{}}, true)
			r.submit("bob", a, object{"safe": true, "risks": "none"}, true)
			r.submit("alice", a, object{"correct": "true", "findings": "none"}, true)
			r.submit("alice", a, object{"correct": true, "nextStep": "Ready"}, true)
			out := object{"safe": template == "release", "risks": "risk"}
			if r.submit("bob", b, out, false).(object)["status"] != "collecting" {
				t.Fatal("early completion")
			}
			r.submit("bob", b, out, true)
			r.submit("alice", a, object{"correct": true, "findings": "none"}, false)
			i, e := r.d.e.Get(t.Context(), r.d.tenant(), r.id)
			if e != nil || i.Variables["risks"] != "risk" || len(r.d.jobs) != 0 {
				t.Fatal(e, i)
			}
			if template == "release" && i.Status != "human" || template == "team-review" && i.Path[len(i.Path)-1] != "NeedsWork" {
				t.Fatal(i.Path)
			}
		})
	}
}
func TestRoleSequential(t *testing.T) {
	for _, tpl := range []string{"feature", "fix"} {
		t.Run(tpl, func(t *testing.T) {
			r := newRoleRun(t, tpl)
			for round := 0; round < 2; round++ {
				a := r.next("A")
				if a["step"] != "Plan" || r.next("B")["role"] != nil {
					t.Fatal(a)
				}
				r.submit("A", a, object{"scope": "untrusted"}, false)
				if r.next("A")["role"] != nil {
					t.Fatal("owner filled two roles")
				}
				b := r.next("B")
				if b["previous"].(object)["scope"] != "untrusted" {
					t.Fatal(b)
				}
				r.submit("B", b, object{"plan": "do work"}, false)
				approvals := r.call("parent", "approvals", object{}, false).([]object)
				if len(approvals) != 1 || approvals[0]["step"] != "Agree" {
					t.Fatal(approvals)
				}
				r.call("parent", "decide", object{"key": approvals[0]["key"], "approve": round == 1, "reason": "plan review"}, false)
			}
			dev := r.next("dev")
			if dev["step"] != "Develop" || dev["input"].(object)["plan"] != "do work" {
				t.Fatal(dev)
			}
		})
	}
}
func TestRoleRecovery(t *testing.T) {
	r := newRoleRun(t, "release")
	a, b := r.next("A"), r.next("B")
	r.submit("A", a, object{"correct": true, "findings": "already done"}, false)
	leases := r.call("new", "run_status", object{}, false).(object)["assignments"].([]object)
	r.call("new", "release_step", object{"step": "Inspect", "key": "stale"}, true)
	r.call("new", "release_step", object{"step": "Inspect", "key": leases[0]["key"]}, false)
	if len(r.d.jobs) != 0 {
		t.Fatal("lease still active")
	}
	db, e := pgx.Connect(t.Context(), os.Getenv("ORVEX_TEST_DB"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close(t.Context())
	if _, e = db.Exec(t.Context(), "UPDATE orvex_waits SET expires=now()-interval '1 second' WHERE tenant=$1 AND id=$2 AND step='Inspect'", r.d.tenant(), r.id); e != nil {
		t.Fatal(e)
	}
	if e = r.d.e.Tick(t.Context()); e != nil {
		t.Fatal(e)
	}
	pending := r.call("new", "approvals", object{}, false).([]object)
	if len(pending) != 1 {
		t.Fatal(pending)
	}
	r.call("new", "recover", object{"key": "stale", "step": "Inspect"}, true)
	r.call("new", "recover", object{"key": pending[0]["recover"], "step": "Inspect"}, false)
	c := r.next("new")
	if c["role"] != "risk" {
		t.Fatal(c)
	}
	r.submit("new", b, object{"safe": true, "risks": "none"}, true)
	r.submit("new", c, object{"safe": true, "risks": "none"}, false)
	i, _ := r.d.e.Get(t.Context(), r.d.tenant(), r.id)
	if i.Status != "human" || i.Variables["findings"] != "already done" {
		t.Fatal(i)
	}
}
func TestRoleSidecar(t *testing.T) {
	d := sessionTest(t)
	r := &roleTestRun{t, d, ""}
	write := func(name, s string) {
		if err := os.WriteFile(filepath.Join(d.root, name), []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	v, _ := d.initFlow("team-review")
	p := v.(object)["file"].(string)
	raw, _ := os.ReadFile(filepath.Join(d.root, p))
	var lines []string
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.Contains(line, "orvex.dev") {
			lines = append(lines, line)
		}
	}
	write(p, strings.Join(lines, "\n"))
	write("instructions.md", "original")
	const config = `steps:
  Inspect:
    agents:
      - role: auditor
        skill: inspect
        instruction: instructions.md
        until: "exit 1"
        ok: correct
        results: [safe, findings, risks]
`
	side := "flows/team-review.dev.yaml"
	for _, bad := range []string{strings.Replace(config, "instructions.md", "../escape", 1), strings.Replace(config, "safe,", "correct,", 1), strings.Replace(config, "agents:", "execution: bogus\n    agents:", 1)} {
		write(side, bad)
		r.call("P", "flow_start", object{"file": p, "vars": object{"task": "audit"}}, true)
	}
	write(side, config)
	r.start(p)
	write("instructions.md", "changed")
	j := r.next("A")
	if j["skill"] != "inspect" || j["instruction"] != "original" {
		t.Fatal(j)
	}
	r.submit("A", j, object{"safe": true, "correct": true, "findings": "ok", "risks": "none"}, true)
	r.submit("A", j, object{"safe": true, "findings": "ok", "risks": "none"}, false)
	i, _ := d.e.Get(t.Context(), d.tenant(), r.id)
	if i.Variables["correct"] != false || i.Path[len(i.Path)-1] != "NeedsWork" {
		t.Fatal(i)
	}
}

func TestRolesAcrossParallelTasks(t *testing.T) {
	d := sessionTest(t)
	v, err := d.initFlow("parallel")
	if err != nil {
		t.Fatal(err)
	}
	file := v.(object)["file"].(string)
	path := filepath.Join(d.root, file)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	flow := strings.Replace(string(raw), `{"worktree": "feature", "run": "false", "until": "test -s feature.txt", "rounds": 3, "ok": "ok"}`, `{"execution":"parallel","agents":[{"role":"writer","worktree":"feature","results":["ok"]},{"role":"reader"}]}`, 1)
	if err := os.WriteFile(path, []byte(flow), 0600); err != nil {
		t.Fatal(err)
	}
	testGit(t, d.root, "add", ".")
	testGit(t, d.root, "commit", "-qm", "fixture")
	r := &roleTestRun{t, d, ""}
	r.id = r.call("parent", "flow_start", object{"file": file, "vars": object{"feature": "a", "fix": "b", "tests": "c"}}, false).(object)["run"].(string)
	jobs := map[string]object{}
	for _, owner := range []string{"a", "b", "c", "d"} {
		j := r.next(owner)
		if j["step"] == nil {
			t.Fatal(j)
		}
		jobs[owner] = j
	}
	if r.next("other")["step"] != nil {
		t.Fatal("double claim")
	}
	seen := map[string]bool{}
	for owner, j := range jobs {
		step := j["step"].(string)
		if step == "Feature" {
			out := object{}
			if j["role"] == "writer" {
				out["ok"] = true
			}
			r.submit(owner, j, out, false)
		} else {
			// The file is missing. A caller cannot forge a passing check.
			r.call(owner, "step_done", object{"step": step, "results": object{"ok": true}}, false)
		}
		seen[step] = true
	}
	i, err := d.e.Get(t.Context(), d.tenant(), r.id)
	if err != nil || len(seen) != 3 || i.Variables["fixOk"] != false || i.Variables["testsOk"] != false || i.Variables["featureOk"] != true {
		t.Fatal(err, i.Variables, seen)
	}
	status := r.call("parent", "run_status", object{}, false).(object)
	reports := status["role_results"].(object)["Feature"].(object)
	if len(reports) != 2 || reports["writer"].(object)["commit"] == "" || reports["writer"].(object)["owner"] != nil {
		t.Fatal(reports)
	}
}
