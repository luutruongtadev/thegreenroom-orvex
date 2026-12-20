package castcli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/cast"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/mcpserve"
)

// Castwork inside a Dev Kit step. The step's gate decides about each tool
// call that Castwork's code makes, as it does for the agent's own calls:
//
//   - In a Claude Code session that holds a step, the session hook allows
//     codemode, approve or reject and leaves a one-use ticket under the
//     call's tool_use_id (castTicket) naming the session's gate.
//   - When Dev Kit runs Claude Code itself, the agent's environment names
//     the gate in ORVEX_GATE_URL and ORVEX_GATE_TOKEN.
//
// Without either, Castwork runs on its own rules alone.

// gateRequest and gateAnswer are what a Dev Kit gate server reads and
// answers (devkit.GateRequest and devkit.GateAnswer), kept apart so the
// castwork binary needs no Dev Kit.
type gateRequest struct {
	Event     string         `json:"event,omitempty"`
	Tool      string         `json:"tool"`
	Args      map[string]any `json:"args"`
	ToolUseID string         `json:"toolUseId,omitempty"`
	Mode      string         `json:"mode,omitempty"`
	Parent    string         `json:"parent,omitempty"`
}

type gateAnswer struct {
	Ask    bool   `json:"ask,omitempty"`
	Allow  bool   `json:"allow"`
	Reason string `json:"reason"`
}

// RunsCode reports whether tool, as Claude Code names it, is a Castwork
// tool that runs code and so makes tool calls.
func RunsCode(tool string) bool {
	for _, server := range []string{"mcp__castwork__", "mcp__plugin_castwork_castwork__"} {
		if name, ok := strings.CutPrefix(tool, server); ok {
			return name == "codemode" || name == "approve" || name == "reject"
		}
	}
	return false
}

type castTicketFile struct {
	URL, Token, Mode string
	Created          time.Time
}

// sessions is where Orvex's session hook keeps its files: ORVEX_HOME, or
// ~/.orvex, then sessions.
func sessions() (string, error) {
	h := os.Getenv("ORVEX_HOME")
	if h == "" {
		u, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		h = filepath.Join(u, ".orvex")
	}
	return filepath.Join(h, "sessions"), nil
}

func castTicket(toolUse string) (string, error) {
	dir, err := sessions()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(toolUse))
	return filepath.Join(dir, "castwork-"+hex.EncodeToString(sum[:])), nil
}

// SaveTicket leaves the session's gate for the Castwork call toolUse. The
// session hook calls it once it lets codemode, approve or reject run.
func SaveTicket(toolUse, url, token, mode string) error {
	path, err := castTicket(toolUse)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(castTicketFile{URL: url, Token: token, Mode: mode, Created: time.Now()})
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if e := f.Close(); err == nil {
		err = e
	}
	return err
}

// FlowGate finds the gate of the step this tool call runs in, if any.
func FlowGate(ctx context.Context) cast.FlowGate {
	toolUse := mcpserve.ToolUseID(ctx)
	if toolUse == "" && freshCastTickets() {
		// A step holds some session, and this call cannot be matched to its
		// ticket: refuse every call rather than run ungated.
		return &httpFlowGate{refusal: "Claude Code sent no tool_use_id, so Castwork cannot find the Orvex step this call belongs to"}
	}
	if toolUse != "" {
		if path, err := castTicket(toolUse); err == nil {
			if data, err := os.ReadFile(path); err == nil {
				os.Remove(path)
				var t castTicketFile
				if json.Unmarshal(data, &t) == nil && time.Since(t.Created) < 5*time.Minute && strings.HasPrefix(t.URL, "http://127.0.0.1:") && t.Token != "" {
					return &httpFlowGate{url: t.URL, token: t.Token, mode: t.Mode, session: true}
				}
				// A ticket that cannot be used still says a step holds the
				// session: refuse every call rather than run ungated.
				return &httpFlowGate{refusal: "unreadable Orvex session ticket"}
			}
		}
	}
	if url, token := os.Getenv("ORVEX_GATE_URL"), os.Getenv("ORVEX_GATE_TOKEN"); url != "" && token != "" {
		return &httpFlowGate{url: url, token: token, parent: toolUse}
	}
	return nil
}

// httpFlowGate asks a Dev Kit gate server. Every failure refuses.
type httpFlowGate struct {
	url, token, mode string
	parent           string // the agent's codemode call, headless only
	session          bool
	refusal          string // set when every call is refused
}

// freshCastTickets reports whether a session hook left a Castwork ticket
// in the last five minutes, and clears older ones.
func freshCastTickets() bool {
	dir, err := sessions()
	if err != nil {
		return false
	}
	entries, _ := os.ReadDir(dir)
	fresh := false
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "castwork-") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if time.Since(info.ModTime()) < 5*time.Minute {
			fresh = true
		} else {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	return fresh
}

func (g *httpFlowGate) post(ctx context.Context, r gateRequest) (gateAnswer, bool) {
	if g.refusal != "" || g.url == "" {
		return gateAnswer{Reason: g.refusal}, false
	}
	body, _ := json.Marshal(r)
	req, err := http.NewRequestWithContext(ctx, "POST", g.url, bytes.NewReader(body))
	if err != nil {
		return gateAnswer{Reason: err.Error()}, false
	}
	req.Header.Set("Authorization", "Bearer "+g.token)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return gateAnswer{Reason: "Orvex gate unreachable: " + err.Error()}, false
	}
	defer res.Body.Close()
	var a gateAnswer
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&a) != nil {
		return gateAnswer{Reason: "Orvex gate answered " + res.Status}, false
	}
	return a, true
}

func (g *httpFlowGate) Check(ctx context.Context, id, tool string, args json.RawMessage) (string, string) {
	var a map[string]any
	_ = json.Unmarshal(args, &a)
	r := gateRequest{Event: "PreToolUse", Tool: tool, Args: a, ToolUseID: id, Mode: g.mode}
	if !g.session {
		r.Event, r.Parent = "", g.parent
	}
	ans, ok := g.post(ctx, r)
	switch {
	case !ok:
		return cast.Deny, ans.Reason
	case ans.Allow:
		return cast.Allow, ans.Reason
	case ans.Ask:
		return "ask", ans.Reason
	}
	return cast.Deny, ans.Reason
}

// Settle tells the session what the person decided about a call the step
// asked them about, as Claude Code's PostToolUse or PermissionDenied does.
func (g *httpFlowGate) Settle(ctx context.Context, id, tool string, approved bool) {
	if !g.session {
		return
	}
	event := "PermissionDenied"
	if approved {
		event = "PostToolUse"
	}
	g.post(ctx, gateRequest{Event: event, Tool: tool, ToolUseID: id})
}
