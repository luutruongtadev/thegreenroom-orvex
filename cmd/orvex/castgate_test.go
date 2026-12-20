package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/cast"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/devkit"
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
	callCtx := context.WithValue(ctx, toolUseKey{}, "toolu_cm1")
	g := castFlowGate(callCtx)
	if g == nil {
		t.Fatal("no gate from the ticket")
	}
	// The ticket is used once.
	if again := castFlowGate(callCtx); again != nil {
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

	// A step whose ticket cannot be read refuses rather than run ungated.
	path, _ := castTicket("toolu_bad")
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	bad := castFlowGate(context.WithValue(ctx, toolUseKey{}, "toolu_bad"))
	if dec, why := bad.Check(ctx, "castwork:e2/1", "mcp__fs__read_file", nil); dec != cast.Deny || why != "unreadable Orvex session ticket" {
		t.Fatal(dec, why)
	}
	// A call without tool_use_id while a step left a ticket cannot be
	// matched to it, so it is refused; old tickets are cleared.
	h.ID = "toolu_cm2"
	fakeSessionHook(t, h)
	if dec, why := castFlowGate(ctx).Check(ctx, "castwork:e3/1", "mcp__fs__read_file", nil); dec != cast.Deny || !strings.Contains(why, "no tool_use_id") {
		t.Fatal(dec, why)
	}
	stale, _ := castTicket("toolu_cm2")
	old := time.Now().Add(-6 * time.Minute)
	os.Chtimes(stale, old, old)
	if castFlowGate(ctx) != nil {
		t.Fatal("a stale ticket still refuses")
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("stale ticket kept", err)
	}
}

// When Dev Kit runs the agent, the gate comes from its environment and
// each call names the agent's codemode call as its parent.
func TestHeadlessCastworkGate(t *testing.T) {
	t.Setenv("ORVEX_HOME", t.TempDir())
	var got []devkit.GateRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "forbidden", 403)
			return
		}
		var req devkit.GateRequest
		json.NewDecoder(r.Body).Decode(&req)
		got = append(got, req)
		json.NewEncoder(w).Encode(devkit.GateAnswer{Allow: req.Tool != "mcp__fs__write_file", Reason: "rule"})
	}))
	defer srv.Close()
	t.Setenv("ORVEX_GATE_URL", srv.URL)
	t.Setenv("ORVEX_GATE_TOKEN", "tok")
	ctx := context.WithValue(context.Background(), toolUseKey{}, "toolu_parent")
	g := castFlowGate(ctx)
	if dec, _ := g.Check(ctx, "castwork:e/1", "mcp__fs__read_file", json.RawMessage(`{"path":"a"}`)); dec != cast.Allow {
		t.Fatal(dec)
	}
	if dec, _ := g.Check(ctx, "castwork:e/2", "mcp__fs__write_file", json.RawMessage(`{}`)); dec != cast.Deny {
		t.Fatal(dec)
	}
	if len(got) != 2 || got[0].Parent != "toolu_parent" || got[0].ToolUseID != "castwork:e/1" || got[0].Args["path"] != "a" {
		t.Fatalf("%+v", got)
	}
	t.Setenv("ORVEX_GATE_TOKEN", "wrong")
	if dec, why := castFlowGate(ctx).Check(ctx, "castwork:e/3", "mcp__fs__read_file", nil); dec != cast.Deny || !strings.Contains(why, "403") {
		t.Fatal(dec, why)
	}
	t.Setenv("ORVEX_GATE_URL", "")
	if castFlowGate(ctx) != nil {
		t.Fatal("gate without a step")
	}
	if !castRunsCode("mcp__castwork__codemode") || !castRunsCode("mcp__plugin_castwork_castwork__approve") || castRunsCode("mcp__castwork__snippets") || castRunsCode("mcp__other__codemode") {
		t.Fatal("castRunsCode")
	}
}
