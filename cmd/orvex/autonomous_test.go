package main

import (
	"encoding/json"
	"fmt"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/devkit"
)

func TestAutonomous(t *testing.T) {
	for _, scenario := range []string{"rework", "limit", "dirty", "missing", "budget", "rejected"} {
		t.Run(scenario, func(t *testing.T) {
			d := sessionTest(t)
			_, err := d.initFlow("autonomous")
			if err != nil {
				t.Fatal(err)
			}
			const file = "flows/autonomous.bpmn"
			p := filepath.Join(d.root, file)
			model, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			check := "grep -q pass result"
			if scenario == "dirty" {
				check = "echo changed > result; exit 1"
			}
			if scenario == "missing" {
				check = "nonexistent-orvex-check"
			}
			if err = os.WriteFile(p, []byte(strings.Replace(string(model), "go test ./...", check, 1)), 0600); err != nil {
				t.Fatal(err)
			}
			testGit(t, d.root, "add", ".")
			testGit(t, d.root, "commit", "-qm", "template")
			base, _ := devkit.Head(d.root)
			native := filepath.Join(d.root, ".claude", "worktrees", "agent")
			testGit(t, d.root, "worktree", "add", "-qb", "agent", native)
			var run string
			call := func(name string, args object, wantErr bool) any {
				t.Helper()
				if run != "" {
					args["run"] = run
				}
				raw, _ := json.Marshal(args)
				v, e := d.flow(t.Context(), "orvex_"+name, raw, sessionIdentity{Owner: "parent", Dir: native})
				if (e != nil) != wantErr {
					t.Fatalf("%s: %v %v", name, v, e)
				}
				return v
			}
			run = call("flow_start", object{"file": file, "vars": object{"task": "make result pass"}}, false).(object)["run"].(string)
			var dev, oldKey string
			for n := 1; n <= 5; n++ {
				j := call("step_next", object{}, false).(object)
				if j["step"] != "Develop" {
					t.Fatal(n, j)
				}
				if j["worktree"] == native {
					t.Fatal("rework lost the persistent branch")
				}
				if scenario == "budget" {
					now := time.Now()
					activities := make([]engine.Activity, 61)
					for k := range activities {
						activities[k] = engine.Activity{ID: fmt.Sprint(k), Kind: "tool", Name: "Read", Status: "ok", Started: now, Finished: &now}
					}
					_, err := d.e.ReportActivity(t.Context(), d.tenant(), run, d.jobs["parent"].Cmd, activities)
					if err == nil || !strings.Contains(err.Error(), "tool calls 61 of 60") {
						t.Fatal(err)
					}
					call("step_done", object{"step": "Develop", "results": object{}}, true)
					if h, _ := devkit.Head(d.root); h != base {
						t.Fatal("overspent run promoted")
					}
					return
				}
				if n > 1 && (j["worktree"] != dev || j["feedback"] == "") {
					t.Fatal(n, j)
				}
				if n == 3 && scenario == "rework" && j["feedback"] != "please revise" {
					t.Fatal(j)
				}
				dev = j["worktree"].(string)
				result := fmt.Sprint(n)
				if scenario == "rejected" || scenario == "rework" && n >= 2 {
					result += " pass"
				}
				if err = os.WriteFile(filepath.Join(dev, "result"), []byte(result), 0600); err != nil {
					t.Fatal(err)
				}
				testGit(t, dev, "add", "result")
				testGit(t, dev, "commit", "-qm", result)
				call("step_done", object{"step": "Develop", "results": object{}}, false)
				gate := call("step_next", object{}, false).(object)
				if gate["step"] != "Check" {
					t.Fatal(gate)
				}
				call("step_done", object{"step": "Check", "results": object{"passed": true, "attempt": 0}}, true)
				blocked := scenario == "dirty" || scenario == "missing"
				call("merge_gate", object{}, blocked)
				status := call("run_status", object{}, false).(object)
				if h, _ := devkit.Head(d.root); h != base {
					t.Fatal("premature promotion")
				}
				if blocked {
					if status["tested"] != "" {
						t.Fatal(status)
					}
					return
				}
				if scenario == "limit" || scenario == "rework" && n == 1 {
					if status["tested"] != "" {
						t.Fatal(status)
					}
					continue
				}
				approvals := call("approvals", object{}, false).([]object)
				if len(approvals) != 1 || approvals[0]["step"] != "Review" {
					t.Fatal(status)
				}
				key := approvals[0]["key"].(string)
				if n == 2 || scenario == "rejected" {
					oldKey = key
					call("decide", object{"key": key, "approve": false, "reason": "please revise"}, false)
					continue
				}
				call("decide", object{"key": oldKey, "approve": true, "reason": "stale"}, true)
				call("decide", object{"key": key, "approve": true, "reason": "reviewed"}, false)
				call("step_next", object{}, false)
				call("promote", object{}, false)
				if h, _ := devkit.Head(d.root); h != status["tested"] || h == base {
					t.Fatal(h, status)
				}
				return
			}
			pending := call("approvals", object{}, false).([]object)
			if len(pending) != 1 || pending[0]["step"] != "Handoff" {
				t.Fatal(pending)
			}
			call("decide", object{"key": pending[0]["key"], "approve": true, "reason": "take over"}, false)
			call("promote", object{}, true)
			if h, _ := devkit.Head(d.root); h != base {
				t.Fatal("handoff changed base")
			}
		})
	}
}
