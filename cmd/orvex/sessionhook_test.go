package main

import (
	"context"
	"encoding/json"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeSessionHook(t *testing.T, h hookInput) object {
	t.Helper()
	b, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	out := sessionHook(b)
	v, _ := out["hookSpecificOutput"].(object)
	return v
}

func TestSessionTicket(t *testing.T) {
	t.Setenv("ORVEX_HOME", t.TempDir())
	h := hookInput{Session: "a", Agent: "sub", Dir: t.TempDir(), Event: "PreToolUse", Tool: "mcp__plugin_orvex_orvex__orvex_step_next", Args: object{"run": "x"}}
	out := fakeSessionHook(t, h)
	data, _ := json.Marshal(out["updatedInput"])
	who, _, e := takeTicket("orvex_step_next", data, "")
	if e != nil || who.Owner != digest([]string{"a", "sub"}) {
		t.Fatal(who, e)
	}
	if _, _, err := takeTicket("orvex_step_next", data, ""); err == nil {
		t.Fatal("replay")
	}
}

// With ORVEX_HOOK_META the input is left alone and _meta finds the receipt.
func TestSessionMetaTicket(t *testing.T) {
	t.Setenv("ORVEX_HOME", t.TempDir())
	t.Setenv("ORVEX_HOOK_META", "1")
	h := hookInput{Session: "a", Agent: "sub", Dir: t.TempDir(), Event: "PreToolUse", Tool: "mcp__plugin_orvex_orvex__orvex_step_next", ID: "toolu_1", Args: object{"run": "x"}}
	if out := fakeSessionHook(t, h); out != nil {
		t.Fatal("input edited", out)
	}
	h.Tool = "mcp__plugin_orvex_orvex__orvex_decide"
	h.ID = "toolu_2"
	if out := fakeSessionHook(t, h); out["permissionDecision"] != "ask" || out["updatedInput"] != nil {
		t.Fatal(out)
	}
	raw := json.RawMessage(`{"run":"x"}`)
	if _, _, err := takeTicket("orvex_step_next", raw, "toolu_other"); err == nil {
		t.Fatal("found another call's receipt")
	}
	// The model cannot name a _meta receipt through _orvex.
	forged := json.RawMessage(`{"run":"x","_orvex":"` + useTicket("toolu_1") + `"}`)
	if _, _, err := takeTicket("orvex_step_next", forged, ""); err == nil {
		t.Fatal("forged receipt")
	}
	who, args, err := takeTicket("orvex_step_next", raw, "toolu_1")
	if err != nil || who.Owner != digest([]string{"a", "sub"}) || string(args) != `{"run":"x"}` {
		t.Fatal(who, string(args), err)
	}
	if _, _, err := takeTicket("orvex_step_next", raw, "toolu_1"); err == nil {
		t.Fatal("replay")
	}
	if _, _, err := takeTicket("orvex_step_next", json.RawMessage(`{"run":"y"}`), "toolu_2"); err == nil {
		t.Fatal("arguments changed after the hook")
	}
	h.ID = ""
	if fakeSessionHook(t, h)["permissionDecision"] != "deny" {
		t.Fatal("no tool_use_id")
	}
}
func TestSessionGate(t *testing.T) {
	d := sessionTest(t)
	d.claude = true
	source, e := os.ReadFile("../../examples/dev-kit/session.yaml")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(d.root, "session.yaml"), source, 0600); e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	id := sessionIdentity{Owner: digest([]string{"session", "sub"}), Dir: d.root}
	r, e := d.start(ctx, flowArgs{File: "session.yaml", Vars: object{}})
	if e != nil {
		t.Fatal(e)
	}
	run := r.(object)["run"].(string)
	raw, _ := json.Marshal(object{"run": run})
	h := hookInput{Session: "session", Agent: "sub", Dir: d.root, Event: "PreToolUse", Tool: "Bash", ID: "deny", Args: object{"command": "rm file"}}
	if fakeSessionHook(t, h) != nil {
		t.Fatal("inactive hook interfered")
	}
	if _, e = d.flow(ctx, "orvex_step_next", raw, id); e != nil {
		t.Fatal(e)
	}
	if fakeSessionHook(t, h)["permissionDecision"] != "deny" {
		t.Fatal("not denied")
	}
	h.Agent = "sibling"
	if fakeSessionHook(t, h) != nil {
		t.Fatal("crossed into sibling")
	}
	h.Agent = "sub"
	h.Args = object{"command": "git push --dry-run"}
	for _, event := range []string{"PostToolUse", "PostToolUseFailure", "BatchEnded"} {
		h.ID = event
		h.Event = "PreToolUse"
		if fakeSessionHook(t, h)["permissionDecision"] != "ask" {
			t.Fatal("no ask")
		}
		h.Event = event
		fakeSessionHook(t, h)
	}
	// In auto mode Claude Code answers "ask" on its own: refuse and record it.
	for _, mode := range []string{"auto", "dontAsk", "bypassPermissions"} {
		h.ID, h.Event, h.Mode = "unattended-"+mode, "PreToolUse", mode
		if out := fakeSessionHook(t, h); out["permissionDecision"] != "deny" {
			t.Fatal(mode, out)
		}
		h.Event = "PostToolUse"
		fakeSessionHook(t, h)
	}
	h.Mode = "default"
	status, err := d.flow(ctx, "orvex_run_status", raw, id)
	if err != nil {
		t.Fatal(err)
	}
	report, _ := json.Marshal(status)
	var view struct {
		Decisions []struct{ Tool, Status, Reason string }
		Activity  map[string]map[string]int
	}
	if json.Unmarshal(report, &view) != nil || len(view.Decisions) != 7 || view.Activity["Code"]["Bash"] != 7 {
		t.Fatal(string(report))
	}
	if last := view.Decisions[len(view.Decisions)-1]; last.Status != engine.ActionRejected || !strings.Contains(last.Reason, "bypassPermissions mode") {
		t.Fatal(last)
	}
	actions, err := d.e.InstanceActions(ctx, d.tenant(), run)
	counts := map[string]int{}
	for _, a := range actions {
		counts[a.Status]++
	}
	if err != nil || counts[engine.ActionDenied] != 1 || counts[engine.ActionApproved] != 2 || counts[engine.ActionRejected] != 4 {
		t.Fatal(counts, err)
	}
	h.Event = "PreToolUse"
	h.ID = "lost"
	path, _ := hookPath(id.Owner)
	if err = os.WriteFile(path, []byte(`{"URL":"http://127.0.0.1:1/gate","Token":"no"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if fakeSessionHook(t, h)["permissionDecision"] != "deny" {
		t.Fatal("failed open")
	}
}

func TestSessionReapproval(t *testing.T) {
	d := sessionTest(t)
	d.claude = true
	const flow = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Rework}
spec:
  variables: {accepted: bool}
  start: Code
  steps:
    Code:
      type: job
      worker: claude-session
      actions:
        - {tool: Bash, decision: approve, candidateGroups: [me]}
      next: Review
    Review:
      type: human
      form: {accept: bool}
      outputs: {accepted: accept}
      next: Check
    Check:
      type: choice
      routes:
        - {when: "accepted", next: Done}
        - {next: Code}
    Done: {type: end}
`
	if err := os.WriteFile(filepath.Join(d.root, "rework.yaml"), []byte(flow), 0600); err != nil {
		t.Fatal(err)
	}
	who := sessionIdentity{Owner: digest([]string{"loop", ""}), Dir: d.root}
	ctx := context.Background()
	start, err := d.start(ctx, flowArgs{File: "rework.yaml", Vars: object{}})
	if err != nil {
		t.Fatal(err)
	}
	run := start.(object)["run"].(string)
	call := func(name string, args object, fail bool) any {
		t.Helper()
		args["run"] = run
		raw, _ := json.Marshal(args)
		result, err := d.flow(ctx, "orvex_"+name, raw, who)
		if (err != nil) != fail {
			t.Fatalf("%s: %v", name, err)
		}
		return result
	}
	var old any
	for n := 0; n < 2; n++ {
		call("step_next", object{}, false)
		h := hookInput{Session: "loop", Tool: "Bash", ID: "same", Event: "PreToolUse", Args: object{"command": "echo ok"}}
		if fakeSessionHook(t, h)["permissionDecision"] != "ask" {
			t.Fatal("required fresh decision")
		}
		h.Event = "PostToolUse"
		fakeSessionHook(t, h)
		call("step_done", object{"step": "Code", "results": object{}}, false)
		key := call("approvals", object{}, false).([]object)[0]["key"]
		if n > 0 {
			call("decide", object{"key": old, "approve": true, "reason": "stale"}, true)
		}
		call("decide", object{"key": key, "approve": n > 0, "reason": "review"}, false)
		old = key
	}
}

func TestMCPToolUseMeta(t *testing.T) {
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"x","arguments":{},"_meta":{"claudecode/toolUseId":"toolu_9"}}}` + "\n")
	var seen string
	err := mcpLoop(in, io.Discard, nil, func(ctx context.Context, _ string, _ json.RawMessage) (any, error) {
		seen = toolUseID(ctx)
		return nil, nil
	}, time.Minute)
	if err != nil || seen != "toolu_9" {
		t.Fatal(seen, err)
	}
}
