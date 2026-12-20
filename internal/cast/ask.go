package cast

import (
	"context"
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
	ask := AskerFrom(ctx)
	if ask == nil || r.test {
		return "", nil, false
	}
	args := string(rec.Args)
	if len(args) > 2000 {
		args = args[:2000] + "…"
	}
	msg := fmt.Sprintf("Castwork: %s.%s needs your approval (%s).\nArguments: %s", rec.Connector, rec.Method, rec.Reason, args)
	release := holdClock(ctx)
	wait, cancel := context.WithTimeout(ctx, AskWait)
	action, content, askErr := ask(wait, msg, approvalSchema)
	cancel()
	release()
	if askErr != nil || ctx.Err() != nil {
		return "", nil, false
	}
	approve, _ := content["approve"].(bool)
	note, _ := content["note"].(string)
	switch {
	case action == "accept" && approve:
		rec.Decision, rec.Note = "approved", note
		out, err := r.execute(ctx, rec)
		return out, err, true
	case action == "accept" || action == "decline":
		rec.Decision, rec.Note, rec.Done = "rejected", note, true
		rec.Error = fmt.Sprintf("%s.%s rejected by a person", rec.Connector, rec.Method)
		if note != "" {
			rec.Error += ": " + note
		}
		r.record(rec, "")
		return "", errors.New(rec.Error), true
	}
	return "", nil, false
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
