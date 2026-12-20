package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/cast"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/castcli"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/mcpserve"
)

// In a Claude Code session that holds a step, the hook leaves a ticket for
// Castwork's codemode call, and the calls its code makes go through the
// step's rules and count as the step's tool calls.
func TestSessionCastworkGate(t *testing.T) {
	d := sessionTest(t)
	d.claude = true
	flow := `apiVersion: orvex/v1
kind: Workflow
metadata: {id: CastSession}
spec:
  expressionLanguage: cel
  start: Code
  steps:
    Code:
      type: job
      worker: claude-session
      actions:
        - {tool: "mcp__fs__delete*", decision: deny}
        - {tool: "mcp__fs__write*", args: {path: string}, decision: approve, candidateGroups: [me]}
        - {tool: "*", decision: allow}
      next: Done
    Done: {type: end}
`
	if err := os.WriteFile(filepath.Join(d.root, "cast.yaml"), []byte(flow), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	id := sessionIdentity{Owner: digest([]string{"session", ""}), Dir: d.root}
	r, err := d.start(ctx, flowArgs{File: "cast.yaml", Vars: object{}})
	if err != nil {
		t.Fatal(err)
	}
	run := r.(object)["run"].(string)
	raw, _ := json.Marshal(object{"run": run})
	if _, err = d.flow(ctx, "orvex_step_next", raw, id); err != nil {
		t.Fatal(err)
	}

	h := hookInput{Session: "session", Dir: d.root, Event: "PreToolUse", Tool: "mcp__plugin_castwork_castwork__codemode", ID: "toolu_cm1", Args: object{"code": "async () => 1"}, Mode: "default"}
	if out := fakeSessionHook(t, h); out != nil {
		t.Fatal(out)
	}
	callCtx := mcpserve.WithToolUse(ctx, "toolu_cm1")
	g := castcli.FlowGate(callCtx)
	if g == nil {
		t.Fatal("no gate from the ticket")
	}
	// The ticket is used once.
	if again := castcli.FlowGate(callCtx); again != nil {
		t.Fatal("ticket used twice")
	}
	if dec, why := g.Check(ctx, "castwork:e1/1", "mcp__fs__read_file", json.RawMessage(`{"path":"a"}`)); dec != cast.Allow {
		t.Fatal(dec, why)
	}
	if dec, why := g.Check(ctx, "castwork:e1/2", "mcp__fs__delete_file", json.RawMessage(`{"path":"a"}`)); dec != cast.Deny || !strings.Contains(why, "denied") {
		t.Fatal(dec, why)
	}
	dec, why := g.Check(ctx, "castwork:e1/3", "mcp__fs__write_file", json.RawMessage(`{"path":"b","content":"secret"}`))
	if dec != "ask" || !strings.Contains(why, "requires your approval") {
		t.Fatal(dec, why)
	}
	g.Settle(ctx, "castwork:e1/3", "mcp__fs__write_file", true)

	status, err := d.flow(ctx, "orvex_run_status", raw, id)
	if err != nil {
		t.Fatal(err)
	}
	report, _ := json.Marshal(status)
	var view struct {
		Decisions []struct{ Tool, Status string }
		Activity  map[string]map[string]int
	}
	if json.Unmarshal(report, &view) != nil || view.Activity["Code"]["mcp__fs__write_file"] != 1 || view.Activity["Code"]["mcp__fs__read_file"] != 1 {
		t.Fatal(string(report))
	}
	actions, err := d.e.InstanceActions(ctx, d.tenant(), run)
	counts := map[string]int{}
	for _, a := range actions {
		counts[a.Tool+" "+a.Status]++
		if a.Tool == "mcp__fs__write_file" && a.Args["content"] != nil {
			t.Fatal("undeclared argument copied into the ledger", a.Args)
		}
	}
	if err != nil || counts["mcp__fs__delete_file "+engine.ActionDenied] != 1 || counts["mcp__fs__write_file "+engine.ActionApproved] != 1 {
		t.Fatal(counts, err)
	}
}
