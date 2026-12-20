package castcli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/cast"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/mcpserve"
)

// When Dev Kit runs the agent, the gate comes from its environment and
// each call names the agent's codemode call as its parent.
func TestHeadlessCastworkGate(t *testing.T) {
	t.Setenv("ORVEX_HOME", t.TempDir())
	var got []gateRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "forbidden", 403)
			return
		}
		var req gateRequest
		json.NewDecoder(r.Body).Decode(&req)
		got = append(got, req)
		json.NewEncoder(w).Encode(gateAnswer{Allow: req.Tool != "mcp__fs__write_file", Reason: "rule"})
	}))
	defer srv.Close()
	t.Setenv("ORVEX_GATE_URL", srv.URL)
	t.Setenv("ORVEX_GATE_TOKEN", "tok")
	ctx := mcpserve.WithToolUse(context.Background(), "toolu_parent")
	g := FlowGate(ctx)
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
	if dec, why := FlowGate(ctx).Check(ctx, "castwork:e/3", "mcp__fs__read_file", nil); dec != cast.Deny || !strings.Contains(why, "403") {
		t.Fatal(dec, why)
	}
	t.Setenv("ORVEX_GATE_URL", "")
	if FlowGate(ctx) != nil {
		t.Fatal("gate without a step")
	}
	if !RunsCode("mcp__castwork__codemode") || !RunsCode("mcp__plugin_castwork_castwork__approve") || RunsCode("mcp__castwork__snippets") || RunsCode("mcp__other__codemode") {
		t.Fatal("RunsCode")
	}
}

// A ticket that cannot be read, or a call without tool_use_id while a
// fresh ticket exists, refuses every call rather than run ungated; old
// tickets are cleared.
func TestTicketFailsClosed(t *testing.T) {
	t.Setenv("ORVEX_HOME", t.TempDir())
	t.Setenv("ORVEX_GATE_URL", "")
	ctx := context.Background()
	if err := SaveTicket("toolu_ok", "http://127.0.0.1:9/gate", "tok", "default"); err != nil {
		t.Fatal(err)
	}
	g, ok := FlowGate(mcpserve.WithToolUse(ctx, "toolu_ok")).(*httpFlowGate)
	if !ok || !g.session || g.url != "http://127.0.0.1:9/gate" || g.mode != "default" {
		t.Fatalf("%+v", g)
	}
	path, _ := castTicket("toolu_bad")
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	bad := FlowGate(mcpserve.WithToolUse(ctx, "toolu_bad"))
	if dec, why := bad.Check(ctx, "castwork:e2/1", "mcp__fs__read_file", nil); dec != cast.Deny || why != "unreadable Orvex session ticket" {
		t.Fatal(dec, why)
	}
	if err := SaveTicket("toolu_cm2", "http://127.0.0.1:9/gate", "tok", ""); err != nil {
		t.Fatal(err)
	}
	if dec, why := FlowGate(ctx).Check(ctx, "castwork:e3/1", "mcp__fs__read_file", nil); dec != cast.Deny || !strings.Contains(why, "no tool_use_id") {
		t.Fatal(dec, why)
	}
	stale, _ := castTicket("toolu_cm2")
	old := time.Now().Add(-6 * time.Minute)
	os.Chtimes(stale, old, old)
	if FlowGate(ctx) != nil {
		t.Fatal("a stale ticket still refuses")
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("stale ticket kept", err)
	}
}
