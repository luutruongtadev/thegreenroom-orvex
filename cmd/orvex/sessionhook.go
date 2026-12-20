package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/castcli"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/devkit"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/devstore"
)

type hookInput struct {
	Calls   []hookInput `json:"tool_calls"`
	Event   string      `json:"hook_event_name"`
	Session string      `json:"session_id"`
	Agent   string      `json:"agent_id"`
	Tool    string      `json:"tool_name"`
	ID      string      `json:"tool_use_id"`
	Args    object      `json:"tool_input"`
	Dir     string      `json:"cwd"`
	Mode    string      `json:"permission_mode,omitempty"`
}

type hookTicket struct {
	Who     sessionIdentity
	Hash    string
	Created time.Time
}

func digest(v any) string { b, _ := json.Marshal(v); return fmt.Sprintf("%x", sha256.Sum256(b)) }
func hookPath(name string) (string, error) {
	h, err := devstore.Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, "sessions", name), nil
}
func saveHookFile(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if e := f.Close(); err == nil {
		err = e
	}
	return err
}

// useTicket names the receipt of a call that Claude Code identifies by its
// tool_use_id in the MCP request's _meta, which the model cannot set.
func useTicket(toolUse string) string { return "use-" + digest(toolUse) }

// metaTickets reports whether the hook leaves tool input alone and relies on
// _meta. Editing the input makes Claude Code's auto mode refuse the call once.
func metaTickets() bool { return os.Getenv("ORVEX_HOOK_META") == "1" }

// A one-use receipt links the real hook session to tools/call. MCP does not
// normally carry Claude's session_id. Never trust an agent-provided session ID.
// The receipt is found by the call's tool_use_id or by the _orvex field the
// hook added to the input.
func takeTicket(name string, raw json.RawMessage, toolUse string) (sessionIdentity, json.RawMessage, error) {
	var fields object
	var ticket hookTicket
	bad := errors.New("missing or stale Claude hook, enable the Orvex plugin and retry")
	if decode(bytes.NewReader(raw), &fields) != nil {
		return ticket.Who, nil, bad
	}
	id, _ := fields["_orvex"].(string)
	delete(fields, "_orvex")
	var path string
	var e error
	if toolUse != "" {
		path, e = hookPath(useTicket(toolUse))
		if e != nil {
			return ticket.Who, nil, e
		}
		if _, err := os.Stat(path); err != nil {
			path = ""
		}
	}
	if path == "" {
		if _, err := uuid.Parse(id); err != nil {
			return ticket.Who, nil, bad
		}
		if path, e = hookPath("call-" + id); e != nil {
			return ticket.Who, nil, e
		}
	}
	data, e := os.ReadFile(path)
	if e != nil || os.Remove(path) != nil || json.Unmarshal(data, &ticket) != nil || time.Since(ticket.Created) > 5*time.Minute || ticket.Hash != digest([]any{name, fields}) {
		return sessionIdentity{}, nil, bad
	}
	args, e := json.Marshal(fields)
	return ticket.Who, args, e
}
func hookResponse(decision, reason string, update object) object {
	if decision == "" && update == nil {
		return object{}
	}
	out := object{"hookEventName": "PreToolUse"}
	if decision != "" {
		out["permissionDecision"] = decision
		out["permissionDecisionReason"] = reason
	}
	if update != nil {
		out["updatedInput"] = update
	}
	return object{"hookSpecificOutput": out}
}
func sessionHook(input []byte) object {
	deny := hookResponse("deny", "Orvex cannot verify this step. Restore MCP and check /orvex:status.", nil)
	var h hookInput
	dec := json.NewDecoder(bytes.NewReader(input))
	dec.UseNumber()
	if dec.Decode(&h) != nil || h.Session == "" {
		return deny
	}
	if h.Event == "PostToolBatch" {
		for _, c := range h.Calls {
			c.Session, c.Agent, c.Event, c.Args = h.Session, h.Agent, "BatchEnded", nil
			data, _ := json.Marshal(c)
			sessionHook(data)
		}
		return object{}
	}
	if h.Tool == "" {
		return deny
	}
	owner := digest([]string{h.Session, h.Agent})
	name := strings.TrimPrefix(h.Tool, "mcp__plugin_orvex_orvex__")
	if name == h.Tool {
		name = strings.TrimPrefix(h.Tool, "mcp__orvex__")
	}
	if name != h.Tool {
		for _, tool := range flowTools() {
			if tool.Name != name {
				continue
			}
			if h.Event != "PreToolUse" {
				return object{}
			}
			if h.Args == nil || h.Dir == "" {
				return deny
			}
			delete(h.Args, "_orvex")
			ticket := hookTicket{sessionIdentity{Owner: owner, Dir: h.Dir}, digest([]any{name, h.Args}), time.Now()}
			var update object
			file := ""
			if metaTickets() {
				if h.ID == "" {
					return deny
				}
				file = useTicket(h.ID)
			} else {
				id := uuid.NewString()
				file = "call-" + id
				h.Args["_orvex"] = id
				update = h.Args
			}
			path, e := hookPath(file)
			if e != nil || saveHookFile(path, ticket) != nil {
				return deny
			}
			switch name {
			case "orvex_step_done", "orvex_agent_done", "orvex_release_step", "orvex_recover", "orvex_init", "orvex_decide", "orvex_promote", "orvex_merge_gate", "orvex_flow_start":
				return hookResponse("ask", "Confirm this Orvex operation on a trusted workflow.", update)
			}
			return hookResponse("", "", update)
		}
	}
	path, e := hookPath(owner)
	if e != nil {
		return deny
	}
	data, e := os.ReadFile(path)
	if errors.Is(e, os.ErrNotExist) {
		if h.Agent != "" {
			parent, _ := hookPath(digest([]string{h.Session, ""}))
			if _, err := os.Stat(parent); !errors.Is(err, os.ErrNotExist) {
				return hookResponse("deny", "Claim your own Orvex step before using tools in this subagent.", nil)
			}
		}
		return object{}
	}
	var endpoint struct{ URL, Token string }
	if e != nil || json.Unmarshal(data, &endpoint) != nil || !strings.HasPrefix(endpoint.URL, "http://127.0.0.1:") || endpoint.Token == "" || h.ID == "" {
		return deny
	}
	body, _ := json.Marshal(devkit.GateRequest{Tool: h.Tool, ToolUseID: h.ID, Args: h.Args, Event: h.Event, Mode: h.Mode})
	req, err := http.NewRequest("POST", endpoint.URL, bytes.NewReader(body))
	if err != nil {
		return deny
	}
	req.Header.Set("Authorization", "Bearer "+endpoint.Token)
	client := http.Client{Timeout: 40 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return deny
	}
	defer res.Body.Close()
	var ans devkit.GateAnswer
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&ans) != nil {
		return deny
	}
	if h.Event == "PreToolUse" && (ans.Allow || ans.Ask) && castcli.RunsCode(h.Tool) {
		// The calls Castwork's code makes go through this step's gate too.
		if castcli.SaveTicket(h.ID, endpoint.URL, endpoint.Token, h.Mode) != nil {
			return deny
		}
	}
	if h.Event != "PreToolUse" || ans.Allow {
		return object{}
	}
	if ans.Ask {
		return hookResponse("ask", ans.Reason, nil)
	}
	return hookResponse("deny", ans.Reason, nil)
}

func (d *devMCP) bind(j *sessionJob) error {
	path, err := hookPath(j.Owner)
	if err != nil {
		return err
	}
	var mu sync.Mutex
	asked := map[string]engine.Action{}
	// A supervisor may act after the hook wait times out. Only an identical
	// retry can consume that outstanding decision, once.
	awaiting := map[string]string{}
	endpoint, token, closeGate, err := devkit.SessionGate(func(ctx context.Context, r devkit.GateRequest) devkit.GateAnswer {
		fail := devkit.GateAnswer{Reason: "Orvex gate unavailable or budget exceeded. Check run_status."}
		t := d.tenant()
		if r.ToolUseID == "" {
			return fail
		}
		key := digest([]string{j.Run, j.Cmd.Step, r.ToolUseID})
		if r.Event != "PreToolUse" {
			mu.Lock()
			pending := asked[key]
			delete(asked, key)
			mu.Unlock()
			if pending.Tool == r.Tool && (r.Event == "PostToolUse" || r.Event == "PostToolUseFailure" || r.Event == "PermissionDenied" || r.Event == "BatchEnded") {
				// Execution failure still proves the call passed the permission gate.
				ok := r.Event == "PostToolUse" || r.Event == "PostToolUseFailure"
				ctx = engine.WithGroups(engine.WithActor(ctx, "developer"), []string{"me"}, false)
				_, err := d.e.DecideAction(ctx, t, j.Run, j.Cmd.Step, pending.Key, engine.ActionDecision{Approve: &ok, Reason: "Claude Code " + r.Event})
				if err != nil {
					return fail
				}
			}
			return devkit.GateAnswer{Allow: true}
		}
		now := time.Now()
		activity := engine.Activity{ID: "call-" + key, Kind: "tool", Name: r.Tool, Started: now, Finished: &now, Status: "ok"}
		if _, err := d.e.ReportActivity(ctx, t, j.Run, j.Cmd, []engine.Activity{activity}); err != nil {
			return fail
		}
		if !j.contract().ToolAllowed(j.Dir, r.Tool, r.Args) {
			return devkit.GateAnswer{Reason: "outside BPMN file scope or read-only role"}
		}
		if !j.Gated {
			return devkit.GateAnswer{Allow: true}
		}
		// Send only the fields declared by matching action rules. In particular
		// Write content and other payloads are not copied into the action ledger.
		args := object{}
		for _, rule := range j.Rules {
			prefix, wild := strings.CutSuffix(rule.Tool, "*")
			if rule.Tool != r.Tool && !(wild && strings.HasPrefix(r.Tool, prefix)) {
				continue
			}
			for field := range rule.Args {
				if v, ok := r.Args[field]; ok {
					args[field] = v
				}
			}
		}
		fingerprint := digest([]any{r.Tool, r.Args})
		mu.Lock()
		previous := awaiting[fingerprint]
		delete(awaiting, fingerprint)
		mu.Unlock()
		if previous != "" {
			key = previous
		}
		a, err := d.e.RequestAction(ctx, t, j.Run, j.Cmd, engine.ActionRequest{Tool: r.Tool, Args: args, Key: key, Activity: activity.ID})
		if err != nil {
			return fail
		}
		if !a.Final() {
			if len(a.CandidateGroups) == 1 && a.CandidateGroups[0] == "me" && len(a.CandidateUsers) == 0 {
				if devkit.Unattended(r.Mode) {
					// Claude Code would settle "ask" itself and the run after
					// it would read as approval. Record the refusal instead.
					no := false
					reason := "Claude Code is in " + r.Mode + " mode, so no one can approve " + r.Tool + ". Switch to the default permission mode and retry."
					ctx = engine.WithGroups(engine.WithActor(ctx, "developer"), []string{"me"}, false)
					if _, err := d.e.DecideAction(ctx, t, j.Run, j.Cmd.Step, a.Key, engine.ActionDecision{Approve: &no, Reason: reason}); err != nil {
						return fail
					}
					return devkit.GateAnswer{Reason: "Orvex: " + reason}
				}
				mu.Lock()
				asked[key] = engine.Action{Tool: r.Tool, Key: a.Key}
				mu.Unlock()
				return devkit.GateAnswer{Ask: true, Reason: "Orvex: " + j.Cmd.Step + " requires your approval for " + r.Tool}
			}
			a, err = d.e.WaitAction(ctx, t, j.Run, j.Cmd, key, 30*time.Second)
			if err != nil {
				return fail
			}
			if !a.Final() {
				mu.Lock()
				awaiting[fingerprint] = key
				mu.Unlock()
				return devkit.GateAnswer{Reason: "Waiting for an external approver. Check approvals before retrying."}
			}
		}
		return devkit.GateAnswer{Allow: a.Permitted(), Reason: a.Status + ": " + a.Reason}
	})
	if err != nil {
		return err
	}
	marker := filepath.Join(d.root, devkit.StateDir, "sessions", j.Owner)
	if err = saveHookFile(path, object{"URL": endpoint, "Token": token}); err != nil {
		closeGate()
		return fmt.Errorf("session already bound, check /orvex:status")
	}
	if err = saveHookFile(marker, object{"run": j.Run, "step": j.Cmd.Step}); err != nil {
		os.Remove(path)
		closeGate()
		return err
	}
	stop := j.stop
	j.stop = func() { stop(); closeGate(); os.Remove(marker); os.Remove(path) }
	return nil
}
