package cast

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

// With an Asker, a call that needs approval asks the person during the
// run: an approved call runs, a rejected one throws in the code, and no
// answer pauses the run as before. Time spent waiting does not count
// against the run's deadline.
func TestAskDuringRun(t *testing.T) {
	c, log := fakeLogged(t, nil)
	c.Limits.Timeout = 300 * time.Millisecond
	if runtime.GOOS == "js" {
		// On Node the fake server is this test binary in WebAssembly, which
		// takes longer than that to start.
		c.Limits.Timeout = 5 * time.Second
	}
	var asked []string
	answers := []struct {
		action  string
		content map[string]any
		err     error
	}{
		{"accept", map[string]any{"approve": true, "note": "fine"}, nil},
		{"accept", map[string]any{"approve": false, "note": "not twice"}, nil},
	}
	ctx := WithAsker(context.Background(), func(ctx context.Context, msg string, schema map[string]any) (string, map[string]any, error) {
		asked = append(asked, msg)
		time.Sleep(c.Limits.Timeout + 100*time.Millisecond) // longer than the deadline
		a := answers[0]
		answers = answers[1:]
		return a.action, a.content, a.err
	})
	o := c.Codemode(ctx, writeBoth)
	if o.Status != "completed" || string(o.Result) != `{"w":"wrote out-a","second":"Error: fs.write-file rejected by a person: not twice","stamp":"number"}` {
		t.Fatalf("%+v", o)
	}
	if len(asked) != 2 || !strings.Contains(asked[0], `fs.write-file needs your approval`) || !strings.Contains(asked[0], `{"path":"out-a"}`) {
		t.Fatal(asked)
	}
	if got := served(t, log); strings.Join(got, " ") != "read_file a.json | write-file out-a |" {
		t.Fatal(got)
	}
	e, err := c.Store.Execution(o.ExecutionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Calls) != 4 || e.Calls[2].Decision != "approved" || e.Calls[2].Note != "fine" || e.Calls[3].Decision != "rejected" {
		t.Fatalf("%+v", e.Calls)
	}

	// Cancel, or a client that cannot ask, pauses the run.
	for _, a := range []struct {
		action string
		err    error
	}{{"cancel", nil}, {"", errors.New("Method not found")}} {
		ctx := WithAsker(context.Background(), func(context.Context, string, map[string]any) (string, map[string]any, error) {
			return a.action, nil, a.err
		})
		o := c.Codemode(ctx, writeBoth)
		if o.Status != "paused" || o.Pending == nil || o.Pending.Seq != 3 {
			t.Fatalf("%+v", o)
		}
	}
}

type fakeFlow struct {
	decide  func(tool string) (string, string)
	checked []string
	settled []string
}

func (f *fakeFlow) Check(_ context.Context, id, tool string, args json.RawMessage) (string, string) {
	f.checked = append(f.checked, id+" "+tool+" "+string(args))
	return f.decide(tool)
}

func (f *fakeFlow) Settle(_ context.Context, id, tool string, approved bool) {
	f.settled = append(f.settled, fmt.Sprintf("%s %s %v", id, tool, approved))
}

// Inside a Dev Kit step every call that would run also asks the step's
// gate, under the name Claude Code gives the tool.
func TestFlowGate(t *testing.T) {
	c, log := fakeLogged(t, []Rule{{Tool: "*", Decision: Allow}})
	f := &fakeFlow{decide: func(tool string) (string, string) {
		if tool == "mcp__fs__write-file" {
			return Deny, "rule 1 (mcp__fs__write*)"
		}
		return Allow, "allowed"
	}}
	ctx := WithFlowGate(context.Background(), f)
	o := c.Codemode(ctx, writeBoth)
	if o.Status != "error" || !strings.Contains(o.Error, `fs.write-file denied by the flow step: rule 1`) {
		t.Fatalf("%+v", o)
	}
	if len(f.checked) != 2 || f.checked[0] != "castwork:"+o.ExecutionID+`/1 mcp__fs__read_file {"path":"a.json"}` {
		t.Fatal(f.checked)
	}
	// The denied writes never reached the server.
	if got := served(t, log); strings.Join(got, " ") != "read_file a.json |" {
		t.Fatal(got)
	}

	// ask: the person decides through the client, and the step hears it.
	f = &fakeFlow{decide: func(tool string) (string, string) {
		if tool == "mcp__fs__write-file" {
			return "ask", "Code requires your approval"
		}
		return Allow, ""
	}}
	n := 0
	ctx = WithAsker(WithFlowGate(context.Background(), f), func(_ context.Context, msg string, _ map[string]any) (string, map[string]any, error) {
		n++
		if !strings.Contains(msg, "the flow step: Code requires your approval") {
			t.Error(msg)
		}
		return "accept", map[string]any{"approve": n == 1}, nil
	})
	o = c.Codemode(ctx, writeBoth)
	if o.Status != "completed" || string(o.Result) != `{"w":"wrote out-a","second":"Error: fs.write-file rejected by a person","stamp":"number"}` {
		t.Fatalf("%+v", o)
	}
	if len(f.settled) != 2 || !strings.HasSuffix(f.settled[0], "mcp__fs__write-file true") || !strings.HasSuffix(f.settled[1], "false") {
		t.Fatal(f.settled)
	}

	// Without anyone to ask, ask refuses: the gate fails closed.
	f.settled = nil
	o = c.Codemode(WithFlowGate(context.Background(), f), writeBoth)
	if o.Status != "error" || !strings.Contains(o.Error, "no one could be asked") || len(f.settled) != 1 {
		t.Fatalf("%+v %v", o, f.settled)
	}
}
