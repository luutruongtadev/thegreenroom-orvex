package devkit

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/worker"
)

// GateRequest is what the hook sends for one tool call of an agent.
type GateRequest struct {
	Event     string         `json:"event,omitempty"`
	Tool      string         `json:"tool"`
	Args      map[string]any `json:"args"`
	ToolUseID string         `json:"toolUseId,omitempty"`
	// Mode is Claude Code's permission_mode. Some modes show no dialog.
	Mode string `json:"mode,omitempty"`
	// Parent is the tool_use_id of the agent's call that made this one:
	// Castwork's codemode asks for each tool call its code makes.
	Parent string `json:"parent,omitempty"`
}

// Unattended reports whether Claude Code answers "ask" without a person in
// this permission mode, so a hook asking for approval reaches nobody.
func Unattended(mode string) bool {
	switch mode {
	case "auto", "dontAsk", "bypassPermissions":
		return true
	}
	return false
}

// GateAnswer is the decision returned to the hook.
type GateAnswer struct {
	Ask    bool   `json:"ask,omitempty"`
	Allow  bool   `json:"allow"`
	Reason string `json:"reason"`
}

// gateServer answers the agent's hook for the duration of one step. It listens
// on loopback only and requires a token that only the agent's environment has.
// Decisions come from worker.Gate, so they follow the step's action rules,
// wait for a person when a rule says approve, and are recorded on the run.
type gateServer struct {
	url, token string
	srv        *http.Server
}

func startGate(ctx context.Context, where func(toolUseID string) context.Context) (*gateServer, error) {
	return listenGate(func(_ context.Context, r GateRequest) GateAnswer {
		at := ctx
		if where != nil {
			at = where(r.ToolUseID)
		}
		var inner *worker.Span
		if r.Parent != "" {
			// A call made inside the agent's call, as by Castwork's codemode:
			// an activity of its own under that call, so it counts against the
			// step's budget like any tool call.
			if where != nil {
				at = where(r.Parent)
			}
			at, inner = worker.Start(at, worker.Tool, r.Tool)
			inner.Set("via", "castwork")
		}
		answer := GateAnswer{Allow: true}
		d, err := worker.Gate(at, r.Tool, r.Args)
		defer func() {
			if answer.Allow {
				inner.End(nil)
			} else {
				inner.End(errors.New(answer.Reason))
			}
		}()
		switch {
		case err == nil:
			answer.Reason = d.Status
			if d.Decider != "" {
				answer.Reason += " by " + d.Decider
			}
		case errors.Is(err, worker.ErrDenied):
			answer = GateAnswer{Reason: err.Error()}
		default:
			answer = GateAnswer{Reason: "the gate failed, so the call is refused: " + err.Error()}
		}

		return answer
	})
}

func SessionGate(decide func(context.Context, GateRequest) GateAnswer) (string, string, func(), error) {
	g, err := listenGate(decide)
	if err != nil {
		return "", "", nil, err
	}
	return g.url, g.token, g.close, nil
}
func listenGate(decide func(context.Context, GateRequest) GateAnswer) (*gateServer, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		ln.Close()
		return nil, err
	}
	g := &gateServer{url: "http://" + ln.Addr().String() + "/gate", token: hex.EncodeToString(b)}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /gate", func(w http.ResponseWriter, req *http.Request) {
		got := strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(got), []byte(g.token)) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var r GateRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 4<<20)).Decode(&r); err != nil || r.Tool == "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		json.NewEncoder(w).Encode(decide(req.Context(), r))

	})
	// No write timeout: an approval may take as long as the step allows.
	g.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go g.srv.Serve(ln)
	return g, nil
}

func (g *gateServer) close() {
	if g != nil {
		g.srv.Close()
	}
}

func (g *gateServer) env() []string {
	return []string{"ORVEX_GATE_URL=" + g.url, "ORVEX_GATE_TOKEN=" + g.token}
}

// claudeSettings installs hook as a PreToolUse hook for every tool.
func claudeSettings(hook string, timeout time.Duration) string {
	settings := map[string]any{"hooks": map[string]any{"PreToolUse": []any{map[string]any{
		"matcher": "*",
		"hooks":   []any{map[string]any{"type": "command", "command": hook, "timeout": int(timeout.Seconds())}},
	}}}}
	data, _ := json.Marshal(settings)
	return string(data)
}

// shellQuote makes a path safe as one word of a shell command.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// HookCommand is the command line of the gate hook for the orvex binary.
// On Windows Claude Code may run it with Git Bash or cmd.exe: a quoted path
// with forward slashes reads the same in both.
func HookCommand(binary string) string {
	if runtime.GOOS == "windows" {
		return `"` + filepath.ToSlash(binary) + `" dev hook`
	}
	return shellQuote(binary) + " dev hook"
}

// AskGate is the hook's side: it reads Claude Code's PreToolUse input and
// returns the decision as the hook output Claude Code expects. Any failure
// refuses the call.
func AskGate(input []byte, url, token string) []byte {
	var in struct {
		ToolName  string         `json:"tool_name"`
		ToolInput map[string]any `json:"tool_input"`
		ToolUseID string         `json:"tool_use_id"`
	}
	answer := GateAnswer{Reason: "orvex gate unavailable"}
	if err := json.Unmarshal(input, &in); err != nil || in.ToolName == "" {
		answer.Reason = "orvex gate: unreadable hook input"
	} else if url != "" && token != "" {
		body, _ := json.Marshal(GateRequest{Tool: in.ToolName, Args: in.ToolInput, ToolUseID: in.ToolUseID})
		req, _ := http.NewRequest("POST", url, strings.NewReader(string(body)))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		if res, err := http.DefaultClient.Do(req); err == nil {
			if res.StatusCode == 200 {
				json.NewDecoder(res.Body).Decode(&answer)
			} else {
				answer.Reason = fmt.Sprintf("orvex gate answered %s", res.Status)
			}
			res.Body.Close()
		} else {
			answer.Reason = "orvex gate unreachable: " + err.Error()
		}
	}
	decision := "deny"
	if answer.Allow {
		decision = "allow"
	}
	out, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName":            "PreToolUse",
		"permissionDecision":       decision,
		"permissionDecisionReason": answer.Reason,
	}})
	return out
}
