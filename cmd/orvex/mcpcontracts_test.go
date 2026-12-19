package main

import (
	"encoding/json"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/devkit"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func putFixture(t *testing.T, dir, file, data string) {
	t.Helper()
	p := filepath.Join(dir, file)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}
func TestDeliveryBenchmark(t *testing.T) {
	if _, err := exec.LookPath("npm"); err != nil {
		t.Skip("npm required")
	}
	t.Setenv("GOPROXY", "off")
	t.Setenv("npm_config_offline", "true")
	d := sessionTest(t)
	if _, err := d.initFlow("delivery"); err != nil {
		t.Fatal(err)
	}
	putFixture(t, d.root, "go.mod", "module example.test/demo\n\ngo 1.23\n")
	putFixture(t, d.root, "backend/main.go", "package backend\nfunc Value() int{return 0}\n")
	putFixture(t, d.root, "frontend/package.json", `{"scripts":{"test":"node test.js"}}`)
	putFixture(t, d.root, "frontend/test.js", `require("node:assert").strictEqual(require("./value"),42)`)
	start := time.Now()
	r := &roleTestRun{t, d, ""}
	r.start("flows/delivery.bpmn")
	owners := map[string]string{}
	jobs := map[string]object{}
	for _, owner := range []string{"a", "b", "c"} {
		j := r.next(owner)
		step := j["step"].(string)
		jobs[step] = j
		owners[step] = owner
	}
	if len(jobs) != 3 {
		t.Fatal(jobs)
	}
	submit := func(step, file, body string, bad bool) {
		j := jobs[step]
		dir := j["worktree"].(string)
		putFixture(t, dir, file, body)
		testGit(t, dir, "add", ".")
		testGit(t, dir, "commit", "-qm", "change")
		r.call(owners[step], "step_done", object{"step": step, "results": object{"passed": true, "attempt": 999}}, bad)
	}
	submit("Frontend", "frontend/value.js", "module.exports=42", false)
	submit("QA", "tests/contract_test.go", `package tests
import("testing"; "example.test/demo/backend")
func TestValue(t *testing.T){if backend.Value()!=42{t.Fatal("contract")}}
`, false)
	submit("Backend", "tests/fake.go", "package tests", true)
	dir := jobs["Backend"]["worktree"].(string)
	testGit(t, dir, "revert", "--no-edit", "HEAD")
	submit("Backend", "backend/main.go", "package backend\nfunc Value() int{return missing}\n", false)
	jobs["Backend"] = r.next(owners["Backend"])
	retry := jobs["Backend"]
	if retry["step"] != "Backend" || retry["worktree"] != dir || retry["attempt"] != 2 || !strings.Contains(retry["feedback"].(string), "missing") {
		t.Fatal(retry)
	}
	submit("Backend", "backend/main.go", "package backend\nfunc Value() int{return 42}\n", false)
	if j := r.next("parent"); j["step"] != "Integration" {
		t.Fatal(j)
	}
	r.call("parent", "merge_gate", object{}, false)
	status := r.call("parent", "run_status", object{}, false).(object)
	history := status["evidence"].([]evidence)
	if len(history) != 6 || history[5].Outcome != "passed" || len(history[5].Queue) != 3 || status["tested"] == "" {
		t.Fatal(history)
	}
	key := status["pending"].([]object)[0]["key"]
	r.call("parent", "decide", object{"key": key, "approve": true, "reason": "fixture"}, false)
	r.next("parent")
	r.call("parent", "promote", object{}, false)
	head, _ := devkit.Head(d.root)
	if head != status["tested"] {
		t.Fatal(head)
	}
	t.Logf("3 workers, 1 scope violation, 1 failed check, 1 repair, 1 integrated candidate approved in %s", time.Since(start))
}

func TestPluginPreview(t *testing.T) {
	d := &devMCP{root: t.TempDir()}
	for _, name := range []string{"team-review", "delivery", "consensus", "hotfix", "feature", "fix", "release", "parallel", "autonomous"} {
		v, err := d.initFlow(name)
		if err != nil {
			t.Fatal(err)
		}
		file := v.(object)["file"].(string)
		raw, _ := json.Marshal(object{"file": file})
		if _, e := d.flow(t.Context(), "orvex_flow_plan", raw, sessionIdentity{}); e != nil {
			t.Fatal(name, e)
		}
	}
	raw := []byte(`{"file":"flows/team-review.bpmn","suite":{"Cases":[{"ID":"review","Variables":{"task":"demo"}}],"Mocks":{"claude-session":{"Output":{"correct":true,"safe":true,"risks":"","findings":""}}}}}`)
	result, err := d.flow(t.Context(), "orvex_dry_run", raw, sessionIdentity{})
	data, _ := json.Marshal(result)
	if err != nil || !strings.Contains(string(data), "Ready") {
		t.Fatalf("%v %.650s", err, data)
	}
}
func TestReadOnlyStrategies(t *testing.T) {
	for _, mode := range []string{"any", "quorum", "first-success", "competitive"} {
		t.Run(mode, func(t *testing.T) {
			d := sessionTest(t)
			_, err := d.initFlow("consensus")
			if err != nil {
				t.Fatal(err)
			}
			file := "flows/consensus.bpmn"
			data, _ := os.ReadFile(filepath.Join(d.root, file))
			spec := `"completion": "` + mode + `"`
			switch mode {
			case "quorum":
				spec += `, "quorum": 2`
			case "first-success":
				spec += `, "judge": "echo \"$ORVEX_RESULT\" | grep -q good"`
			case "competitive":
				spec += `, "judge": "if echo \"$ORVEX_RESULT\" | grep -q good; then echo 90; else echo 20; fi"`
			}
			src := strings.Replace(string(data), `"completion": "quorum", "quorum": 2`, spec, 1)
			putFixture(t, d.root, file, src)
			r := &roleTestRun{t, d, ""}
			r.start(file)
			a, b, c := r.next("a"), r.next("b"), r.next("c")
			good := object{"correct": true, "safe": true, "findings": "good", "risks": ""}
			bad := object{"correct": false, "safe": true, "findings": "bad", "risks": ""}
			if mode == "any" {
				r.submit("a", a, good, false)
				r.submit("b", b, bad, true)
			} else {
				r.submit("a", a, bad, false)
				r.submit("b", b, good, false)
				r.submit("c", c, good, mode == "first-success")
			}
			i, e := d.e.Get(t.Context(), d.tenant(), r.id)
			if e != nil || i.Variables["findings"] != "good" || i.Path[len(i.Path)-1] != "Ready" {
				t.Fatal(e, i.Path)
			}
		})
	}
}
