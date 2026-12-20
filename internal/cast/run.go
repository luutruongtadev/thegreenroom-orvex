package cast

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// CallRecord is one tool call of a run, or one cast.step.
type CallRecord struct {
	Seq       int             `json:"seq"`
	Connector string          `json:"connector"`
	Method    string          `json:"method"`
	Args      json.RawMessage `json:"args"`
	Bytes     int             `json:"bytes"`
	Millis    int64           `json:"ms"`
	Error     string          `json:"error,omitempty"`
	// Decision is pending, approved, rejected or denied for a call a rule
	// or a tool's destructiveHint held; empty for a call that just ran.
	Decision string `json:"decision,omitempty"`
	Reason   string `json:"reason,omitempty"`
	// Note is what the person who decided wrote.
	Note string `json:"note,omitempty"`
	// Span counts the calls a cast.step made inside it.
	Span int `json:"span,omitempty"`
	// Done is set once the call ran, or was refused.
	Done bool `json:"done"`
}

// Stats sum up a run: how much the tools returned against how much the
// agent got back.
type Stats struct {
	Calls int `json:"calls"`
	// Replayed counts the calls a resumed run answered from the log
	// instead of calling the tool again.
	Replayed    int   `json:"replayed,omitempty"`
	ToolBytes   int   `json:"toolBytes"`
	ResultBytes int   `json:"resultBytes"`
	Millis      int64 `json:"ms"`
}

// Pending is the call a paused run waits on.
type Pending struct {
	Seq       int             `json:"seq"`
	Connector string          `json:"connector"`
	Method    string          `json:"method"`
	Args      json.RawMessage `json:"args"`
	Reason    string          `json:"reason"`
}

// Outcome is what codemode returns to the agent. A result too large to
// hand back comes as a preview, its shape and a handle: the executionId,
// which later code reads with cast.peek or cast.load. A paused run names
// the call it waits on.
type Outcome struct {
	Status      string          `json:"status"`
	ExecutionID string          `json:"executionId"`
	Result      json.RawMessage `json:"result,omitempty"`
	Truncated   bool            `json:"truncated,omitempty"`
	Handle      string          `json:"handle,omitempty"`
	Shape       string          `json:"shape,omitempty"`
	Pending     *Pending        `json:"pending,omitempty"`
	Next        string          `json:"next,omitempty"`
	Error       string          `json:"error,omitempty"`
	Logs        []string        `json:"logs,omitempty"`
	Stats       Stats           `json:"stats"`
}

// ErrPaused ends a run that reached a call waiting for a person.
var ErrPaused = errors.New("paused: a tool call waits for approval")

// abort stops a run outright: code cannot catch it.
type abort struct{ err error }

func (a *abort) Error() string { return a.err.Error() }
func (a *abort) Unwrap() error { return a.err }

// Codemode runs code, an async function expression in TypeScript.
func (c *Castwork) Codemode(ctx context.Context, code string) Outcome {
	id := make([]byte, 8)
	_, _ = rand.Read(id)
	return c.execute(ctx, hex.EncodeToString(id), code, nil)
}

// Resume records a person's decision on the call a paused run waits on and
// runs the code again. Calls made before answer from the log without
// calling the tools again; the approved call runs, a rejected one throws
// in the code. The run may pause again at a later call.
func (c *Castwork) Resume(ctx context.Context, id string, approve bool, note string) Outcome {
	if c.Store == nil {
		return Outcome{Status: "error", ExecutionID: id, Error: "no execution log: runs cannot pause or resume"}
	}
	e, err := c.Store.decide(id, approve, note)
	if err != nil {
		return Outcome{Status: "error", ExecutionID: id, Error: err.Error()}
	}
	return c.execute(ctx, id, e.Code, e.Calls)
}

func (c *Castwork) execute(ctx context.Context, id, code string, replay []CallRecord) Outcome {
	began := time.Now()
	o := Outcome{ExecutionID: id}
	if c.policyErr != nil {
		o.Status, o.Error = "error", "castwork rules: "+c.policyErr.Error()
		return o
	}
	r := &run{c: c, id: id, replay: replay}
	if c.Store != nil && replay == nil {
		r.storeErr = c.Store.begin(id, began, code)
	}
	out, err := c.Executor.Run(ctx, code, r, c.Limits)
	o.Logs = r.logs
	o.Stats = Stats{Calls: len(r.calls), Replayed: r.replayed, Millis: time.Since(began).Milliseconds()}
	for _, rec := range r.calls {
		o.Stats.ToolBytes += rec.Bytes
	}
	switch {
	case errors.Is(err, ErrPaused) && r.pending != nil:
		o.Status, o.Pending = "paused", r.pending
		o.Next = fmt.Sprintf("This call waits for a person. Tell them what %s.%s will do and why (%s), and ask. "+
			"If they approve, call approve with executionId %q; the client may ask them to confirm. Otherwise call reject with their reason. "+
			"Either way the code runs again from the start: calls made before answer from the log, so wrap values that change between runs (times, random numbers) in cast.step.",
			r.pending.Connector, r.pending.Method, r.pending.Reason, id)
	case err != nil:
		o.Status, o.Error = "error", err.Error()
	default:
		o.Status = "completed"
		o.Stats.ResultBytes = len(out)
		o.Result = json.RawMessage(out)
		if len(out) > c.MaxResult {
			o.Truncated, o.Shape = true, Shape([]byte(out))
			hint := "return a smaller value"
			if c.Store != nil && r.storeErr == nil {
				o.Handle = o.ExecutionID
				hint = fmt.Sprintf("read it with cast.peek(%q, { path, offset, limit }) or cast.load(%q) in your next code", o.Handle, o.Handle)
			}
			preview, _ := json.Marshal(fmt.Sprintf("%s… (%d bytes in all: %s)", cut(out, c.MaxResult/4), len(out), hint))
			o.Result = preview
		}
	}
	if c.Store != nil && r.storeErr == nil {
		shape := ""
		if o.Status == "completed" && len(r.calls) > 0 {
			if s, err := normalize(code); err == nil {
				shape = s.shape
			}
		}
		if err := c.Store.finish(o, out, shape); err != nil {
			o.Logs = append(o.Logs, "castwork: execution log: "+err.Error())
		} else if shape != "" {
			// Code that ran MinRuns times with other values is proposed
			// as a snippet; the person reviews it.
			if s, err := c.mineShape(ctx, shape); err == nil && s != nil && s.Status == "candidate" {
				o.Logs = append(o.Logs, fmt.Sprintf("castwork: this code has run %d times with other values; snippet candidate %s awaits review (snippets tool, or castwork snippets show %s)", len(s.Members), s.ID, s.ID))
			}
		}
	} else if r.storeErr != nil {
		o.Logs = append(o.Logs, "castwork: execution log: "+r.storeErr.Error())
	}
	return o
}

// cut shortens s to at most n bytes without splitting a UTF-8 sequence.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}

// run is the host side of one execution.
type run struct {
	c        *Castwork
	id       string
	storeErr error
	// replay holds the calls of the earlier runs of a resumed execution,
	// by sequence number.
	replay   []CallRecord
	replayed int
	// test answers every call from replay and writes nothing: a snippet
	// replayed against a run it came from.
	test    bool
	pending *Pending
	calls   []CallRecord
	steps   []int // indexes in calls of the open cast.step calls
	logs    []string
	size    int
}

func (r *run) Log(line string) {
	if r.size > 64<<10 {
		return
	}
	r.size += len(line)
	if r.size > 64<<10 {
		line = "… more output dropped"
	}
	r.logs = append(r.logs, line)
}

// record keeps a call in the run and the log.
func (r *run) record(rec CallRecord, out string) {
	if i := rec.Seq - 1; i < len(r.calls) {
		r.calls[i] = rec
	} else {
		r.calls = append(r.calls, rec)
	}
	if r.c.Store != nil && r.storeErr == nil && !r.test {
		r.storeErr = r.c.Store.call(r.id, rec, out)
	}
}

func (r *run) Call(ctx context.Context, connector, method, args string) (string, error) {
	seq := len(r.calls) + 1
	if seq <= len(r.replay) {
		return r.again(ctx, r.replay[seq-1], connector, method, args)
	}
	if r.test {
		return "", &abort{fmt.Errorf("made a call the run did not: %s.%s(%s)", connector, method, args)}
	}
	if err := r.budget(connector + "." + method); err != nil {
		return "", &abort{err}
	}
	rec := CallRecord{Seq: seq, Connector: connector, Method: method, Args: json.RawMessage(args)}
	decision, reason := Allow, ""
	if _, tools, err := r.c.connect(ctx, connector); err == nil {
		t, _ := findTool(tools, method)
		decision, reason = r.c.policy.Decide(ctx, connector+"."+method, args, destructive(t))
	}
	if decision == Approve && (r.c.Store == nil || r.storeErr != nil) {
		decision, reason = Deny, reason+"; it needs approval, but without an execution log the run cannot pause"
	}
	switch decision {
	case Deny:
		rec.Decision, rec.Reason, rec.Done = "denied", reason, true
		rec.Error = fmt.Sprintf("%s.%s denied: %s", connector, method, reason)
		r.record(rec, "")
		return "", errors.New(rec.Error)
	case Approve:
		rec.Reason = reason
		if out, err, ok := r.ask(ctx, rec); ok {
			return out, err
		}
		rec.Decision = "pending"
		r.record(rec, "")
		r.pending = &Pending{Seq: seq, Connector: connector, Method: method, Args: rec.Args, Reason: reason}
		return "", &abort{ErrPaused}
	}
	return r.execute(ctx, rec)
}

// budget stops a run that would go past its limits. Code cannot catch
// it, so a loop cannot keep retrying past the budget.
func (r *run) budget(path string) error {
	if len(r.calls) >= r.c.MaxCalls {
		return fmt.Errorf("over budget: more than %d calls in one run (limits.calls)", r.c.MaxCalls)
	}
	for pattern, most := range r.c.ToolCalls {
		if !matchTool(pattern, path) {
			continue
		}
		n := 0
		for _, rec := range r.calls {
			if !(rec.Connector == "cast" && rec.Method == "step") && matchTool(pattern, rec.Connector+"."+rec.Method) {
				n++
			}
		}
		if n >= most {
			return fmt.Errorf("over budget: %s may be called %d times in one run (limits.tools[%q])", path, most, pattern)
		}
	}
	return nil
}

// execute calls the tool and records the call.
func (r *run) execute(ctx context.Context, rec CallRecord) (string, error) {
	if err := r.flowCheck(ctx, rec); err != nil {
		return "", err
	}
	began := time.Now()
	out, err := r.call(ctx, rec.Connector, rec.Method, string(rec.Args))
	rec.Millis, rec.Bytes, rec.Done = time.Since(began).Milliseconds(), len(out), true
	if err != nil {
		rec.Error = err.Error()
	}
	r.record(rec, out)
	return out, err
}

// again answers a call of a resumed run from the log. The code must make
// the same calls in the same order as before; if it does not, the run
// stops rather than act on a different course.
func (r *run) again(ctx context.Context, prev CallRecord, connector, method, args string) (string, error) {
	if prev.Connector != connector || prev.Method != method || !sameJSON(prev.Args, []byte(args)) {
		return "", r.diverged(prev, connector+"."+method+"("+args+")")
	}
	switch {
	case prev.Decision == "pending":
		r.record(prev, "")
		r.pending = &Pending{Seq: prev.Seq, Connector: connector, Method: method, Args: prev.Args, Reason: prev.Reason}
		return "", &abort{ErrPaused}
	case prev.Decision == "approved" && !prev.Done:
		return r.execute(ctx, prev)
	case prev.Decision == "rejected":
		prev.Done = true
		prev.Error = fmt.Sprintf("%s.%s rejected by a person", connector, method)
		if prev.Note != "" {
			prev.Error += ": " + prev.Note
		}
		r.record(prev, "")
		return "", errors.New(prev.Error)
	}
	r.replayed++
	r.calls = append(r.calls, prev)
	if prev.Error != "" {
		return "", errors.New(prev.Error)
	}
	data, err := r.c.Store.CallResult(r.id, prev.Seq)
	if err != nil {
		return "", &abort{fmt.Errorf("replay: the result of call %d is missing: %w", prev.Seq, err)}
	}
	return string(data), nil
}

func (r *run) diverged(prev CallRecord, now string) error {
	return &abort{fmt.Errorf("replay diverged at call %d: the first run made %s.%s(%s), this one %s. "+
		"Code that resumes must make the same calls in the same order: wrap values that change between runs, such as times and random numbers, in cast.step",
		prev.Seq, prev.Connector, prev.Method, prev.Args, now)}
}

func sameJSON(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return bytes.Equal(a, b)
	}
	ca, _ := json.Marshal(x)
	cb, _ := json.Marshal(y)
	return bytes.Equal(ca, cb)
}

func (r *run) call(ctx context.Context, connector, method, args string) (string, error) {
	cl, tools, err := r.c.connect(ctx, connector)
	if err != nil {
		return "", err
	}
	if _, ok := findTool(tools, method); !ok {
		return "", fmt.Errorf("%s has no tool %q: find one with cast.search(%q)", connector, method, method)
	}
	res, err := cl.Call(ctx, method, json.RawMessage(args))
	if err != nil {
		return "", fmt.Errorf("%s.%s: %w", connector, method, err)
	}
	return value(connector+"."+method, res)
}

func findTool(tools []Tool, name string) (Tool, bool) {
	for _, t := range tools {
		if t.Name == name {
			return t, true
		}
	}
	return Tool{}, false
}

// Meta answers cast.search, cast.describe, cast.peek, cast.load and the
// steps of cast.step.
func (r *run) Meta(ctx context.Context, op, arg string) (string, error) {
	if r.test && (op == "search" || op == "describe") {
		return "", &abort{errors.New("a snippet cannot use cast.search or cast.describe")}
	}
	switch op {
	case "run":
		return r.c.snippet(arg)
	case "search":
		return r.c.search(ctx, arg)
	case "describe":
		return r.c.describe(ctx, arg)
	case "load":
		data, err := r.c.result(arg)
		return string(data), err
	case "peek":
		var o PeekOptions
		if err := json.Unmarshal([]byte(arg), &o); err != nil {
			return "", errors.New("cast.peek takes a handle and { path, offset, limit }")
		}
		data, err := r.c.result(o.Handle)
		if err != nil {
			return "", err
		}
		return Peek(data, o)
	case "step":
		return r.stepBegin(arg)
	case "step:end", "step:fail":
		return "null", r.stepEnd(op == "step:fail", arg)
	}
	return "", fmt.Errorf("unknown cast.%s", op)
}

// stepBegin opens a cast.step. In a resumed run a finished step answers
// from the log and skips the calls it made; the code does not run it.
func (r *run) stepBegin(name string) (string, error) {
	args, _ := json.Marshal(map[string]string{"name": name})
	seq := len(r.calls) + 1
	if seq <= len(r.replay) {
		prev := r.replay[seq-1]
		if prev.Connector != "cast" || prev.Method != "step" || !sameJSON(prev.Args, args) {
			return "", r.diverged(prev, "cast.step("+string(args)+")")
		}
		if !prev.Done && !r.test {
			// The run paused inside this step: run it again.
			r.calls = append(r.calls, prev)
			r.steps = append(r.steps, seq-1)
			return `{"replay":false}`, nil
		}
		if seq+prev.Span > len(r.replay) {
			return "", &abort{fmt.Errorf("replay: step %q at call %d lost its calls", name, seq)}
		}
		r.calls = append(r.calls, r.replay[seq-1:seq+prev.Span]...)
		r.replayed += 1 + prev.Span
		if prev.Error != "" {
			e, _ := json.Marshal(prev.Error)
			return `{"replay":true,"error":` + string(e) + `}`, nil
		}
		data, err := r.c.Store.CallResult(r.id, seq)
		if err != nil {
			return "", &abort{fmt.Errorf("replay: the value of step %q is missing: %w", name, err)}
		}
		return `{"replay":true,"value":` + string(data) + `}`, nil
	}
	if r.c.Store == nil || r.storeErr != nil {
		// Nothing to replay from: steps just run.
		return `{"replay":false,"untracked":true}`, nil
	}
	if len(r.calls) >= r.c.MaxCalls {
		return "", &abort{fmt.Errorf("over budget: more than %d calls in one run (limits.calls)", r.c.MaxCalls)}
	}
	r.record(CallRecord{Seq: seq, Connector: "cast", Method: "step", Args: args}, "")
	r.steps = append(r.steps, seq-1)
	return `{"replay":false}`, nil
}

func (r *run) stepEnd(failed bool, value string) error {
	if len(r.steps) == 0 {
		return errors.New("cast.step ended without a start")
	}
	i := r.steps[len(r.steps)-1]
	r.steps = r.steps[:len(r.steps)-1]
	rec := r.calls[i]
	rec.Span, rec.Done = len(r.calls)-i-1, true
	if failed {
		rec.Error = value
		value = ""
	} else {
		rec.Bytes = len(value)
	}
	r.record(rec, value)
	return nil
}
