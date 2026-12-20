package cast

import (
	"context"
	"errors"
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
		time.Sleep(400 * time.Millisecond) // longer than the deadline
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
