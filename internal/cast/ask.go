package cast

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Asker asks the person a question while a run waits, as MCP elicitation
// does: it returns accept, decline or cancel, and what they filled in for
// the schema's fields.
type Asker func(ctx context.Context, message string, schema map[string]any) (action string, content map[string]any, err error)

type askerKey struct{}

// WithAsker lets runs under ctx ask the person about a call that needs
// approval instead of pausing.
func WithAsker(ctx context.Context, a Asker) context.Context {
	return context.WithValue(ctx, askerKey{}, a)
}

// AskerFrom returns the Asker WithAsker put in ctx, or nil.
func AskerFrom(ctx context.Context) Asker {
	a, _ := ctx.Value(askerKey{}).(Asker)
	return a
}

// AskWait bounds how long a run waits for the person's answer before it
// pauses, so they can still decide later with approve or reject.
var AskWait = 10 * time.Minute

var approvalSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"approve": map[string]any{"type": "boolean", "title": "Approve this call", "default": false},
		"note":    map[string]any{"type": "string", "title": "Note (optional)"},
	},
	"required": []string{"approve"},
}

// ask puts a call that needs approval to the person. It runs the call they
// approve, refuses the one they reject, and returns ok false when there is
// no answer, so the run pauses as without an Asker.
func (r *run) ask(ctx context.Context, rec CallRecord) (out string, err error, ok bool) {
	approve, note, answered := r.askPerson(ctx, rec)
	switch {
	case !answered:
		return "", nil, false
	case approve:
		rec.Decision, rec.Note = "approved", note
		out, err := r.execute(ctx, rec)
		return out, err, true
	}
	return "", r.reject(rec, note), true
}

// reject records a call the person refused; the code gets the error.
func (r *run) reject(rec CallRecord, note string) error {
	rec.Decision, rec.Note, rec.Done = "rejected", note, true
	rec.Error = fmt.Sprintf("%s.%s rejected by a person", rec.Connector, rec.Method)
	if note != "" {
		rec.Error += ": " + note
	}
	r.record(rec, "")
	return errors.New(rec.Error)
}

// askPerson asks about rec through the Asker in ctx. answered is false
// without an Asker, or when the person cancelled or did not answer.
func (r *run) askPerson(ctx context.Context, rec CallRecord) (approve bool, note string, answered bool) {
	ask := AskerFrom(ctx)
	if ask == nil || r.test {
		return false, "", false
	}
	args := string(rec.Args)
	if len(args) > 2000 {
		args = args[:2000] + "…"
	}
	msg := fmt.Sprintf("Castwork: %s.%s needs your approval (%s).\nArguments: %s", rec.Connector, rec.Method, rec.Reason, args)
	release := holdClock(ctx)
	wait, cancel := context.WithTimeout(ctx, AskWait)
	action, content, err := ask(wait, msg, approvalSchema)
	cancel()
	release()
	if err != nil || ctx.Err() != nil {
		return false, "", false
	}
	approve, _ = content["approve"].(bool)
	note, _ = content["note"].(string)
	switch action {
	case "accept":
		return approve, note, true
	case "decline":
		return false, note, true
	}
	return false, "", false
}

// FlowGate is the gate of a Dev Kit step Castwork runs in. Check says
// whether a call may run: allow, deny, or ask, when the step wants the
// person to decide. Settle tells the step what the person decided.
type FlowGate interface {
	Check(ctx context.Context, id, tool string, args json.RawMessage) (decision, reason string)
	Settle(ctx context.Context, id, tool string, approved bool)
}

type flowGateKey struct{}

// WithFlowGate puts the calls of runs under ctx behind a Dev Kit step's
// action rules and budget, besides Castwork's own rules.
func WithFlowGate(ctx context.Context, g FlowGate) context.Context {
	return context.WithValue(ctx, flowGateKey{}, g)
}

// FlowTool is the name a step's action rules see for a call: the name
// Claude Code gives the same tool when it calls the server directly.
func FlowTool(connector, method string) string {
	return "mcp__" + connector + "__" + method
}

// flowCheck asks the step's gate about a call about to run. It returns an
// error, and records the call, when the step refuses it.
func (r *run) flowCheck(ctx context.Context, rec CallRecord) error {
	g, _ := ctx.Value(flowGateKey{}).(FlowGate)
	if g == nil || r.test {
		return nil
	}
	id := fmt.Sprintf("castwork:%s/%d", r.id, rec.Seq)
	tool := FlowTool(rec.Connector, rec.Method)
	release := holdClock(ctx)
	decision, reason := g.Check(ctx, id, tool, rec.Args)
	release()
	switch decision {
	case Allow:
		return nil
	case "ask":
		rec.Reason = "the flow step: " + reason
		approve, note, answered := r.askPerson(ctx, rec)
		if answered {
			g.Settle(ctx, id, tool, approve)
			if approve {
				return nil
			}
			return r.reject(rec, note)
		}
		g.Settle(ctx, id, tool, false)
		reason += "; no one could be asked during the run"
	}
	rec.Decision, rec.Reason, rec.Done = "denied", "flow step: "+reason, true
	rec.Error = fmt.Sprintf("%s.%s denied by the flow step: %s", rec.Connector, rec.Method, reason)
	r.record(rec, "")
	return errors.New(rec.Error)
}

// clock is a run's deadline that stops while the run waits for a person.
type clock struct {
	mu      sync.Mutex
	timer   *time.Timer
	left    time.Duration
	started time.Time
	held    int
}

func newClock(d time.Duration, expire func()) *clock {
	k := &clock{left: d, started: time.Now()}
	k.timer = time.AfterFunc(d, expire)
	return k
}

func (k *clock) hold() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.held == 0 && k.timer.Stop() {
		k.left -= time.Since(k.started)
	}
	k.held++
}

func (k *clock) release() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.held--
	if k.held == 0 && k.left > 0 {
		k.started = time.Now()
		k.timer.Reset(k.left)
	}
}

func (k *clock) stop() { k.timer.Stop() }

type clockKey struct{}

// holdClock stops the deadline of the run under ctx until the returned
// function is called.
func holdClock(ctx context.Context) func() {
	k, _ := ctx.Value(clockKey{}).(*clock)
	if k == nil {
		return func() {}
	}
	k.hold()
	return k.release
}

// errTimeout is the cause of a run stopped by its deadline.
var errTimeout = errors.New("deadline")
