package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

// Repeat is the progress of a task that runs once per item. Its runs wait
// under the task's token with a suffix for the item: "Approve#i0".
type Repeat struct {
	Items []any
	// Next is the item a sequential task runs next.
	Next, Done int
	Results    []any `json:",omitempty"`
}

func runToken(body string, k int) string { return body + "#i" + strconv.Itoa(k) }

// repeated splits the token of one run into the task's token and its item.
func repeated(token string) (body string, k int, ok bool) {
	at := strings.LastIndex(token, "#i")
	if at < 0 {
		return token, 0, false
	}
	k, err := strconv.Atoi(token[at+2:])
	if err != nil {
		return token, 0, false
	}
	return token[:at], k, true
}

// repeatEnter starts the runs of a repeated task. It reports true when
// there is nothing to run, with the empty collection written.
func (i *Instance) repeatEnter(p verify.Program, s *ir.Step, token string, local map[string]any, now time.Time) (bool, error) {
	if _, busy := i.Repeats[token]; busy {
		return false, fmt.Errorf("%s: two paths reached it at once; join them with a parallel gateway first", s.ID)
	}
	items, err := p.Items(s, local)
	if err != nil {
		return false, fmt.Errorf("%s: %w", s.ID, err)
	}
	r := &Repeat{Items: slices.Clone(items)}
	if s.MultiInstance.OutputCollection != "" {
		r.Results = make([]any, len(items))
	}
	if len(items) == 0 {
		return true, i.collect(p, s, r)
	}
	n := len(items)
	if s.MultiInstance.Sequential {
		n = 1
	}
	for k := range n {
		if err := i.repeatRun(p, s, r, token, k, local, now); err != nil {
			return false, err
		}
	}
	r.Next = n
	if i.Repeats == nil {
		i.Repeats = map[string]*Repeat{}
	}
	i.Repeats[token] = r
	return false, nil
}

func (i *Instance) repeatRun(p verify.Program, s *ir.Step, r *Repeat, token string, k int, local map[string]any, now time.Time) error {
	w, err := newWait(p, p.Body(s), p.Local(s, local, k, r.Items[k]), now, i.Revision+1)
	if err != nil {
		return err
	}
	w.Step = runToken(token, k)
	i.call(&w)
	i.Waits = append(i.Waits, w)
	return nil
}

// repeatDone records the run that ended and starts the next one, or ends
// the task once every run is done or its completion condition holds.
func (i *Instance) repeatDone(ctx context.Context, p verify.Program, s *ir.Step, body string, k int, output map[string]any, now time.Time) (bool, error) {
	r := i.Repeats[body]
	if r == nil || k >= len(r.Items) {
		return false, ErrConflict
	}
	local := p.Enter(s, i.Variables, i.Branches)
	r.Done++
	end := false
	if i.Action == "replay" {
		end = i.recorded.Finished
	} else {
		if s.Kind == "callActivity" {
			output = p.ChildOutput(s, output)
		}
		active := 0
		for _, w := range i.Waits {
			if b, _, ok := repeated(w.Step); ok && b == body {
				active++
			}
		}
		element, met, err := p.Finish(ctx, s, p.Local(s, local, k, r.Items[k]), output, k, len(r.Items), r.Done, active)
		if err != nil {
			return false, err
		}
		if r.Results != nil {
			r.Results[k] = element
		}
		end = met || r.Done == len(r.Items)
	}
	if !end {
		if s.MultiInstance.Sequential {
			next := r.Next
			r.Next++
			return false, i.repeatRun(p, s, r, body, next, local, now)
		}
		return false, nil
	}
	i.Finished = true
	i.Waits = slices.DeleteFunc(i.Waits, func(w Wait) bool {
		b, _, ok := repeated(w.Step)
		return ok && b == body
	})
	delete(i.Repeats, body)
	return true, i.collect(p, s, r)
}

func (i *Instance) collect(p verify.Program, s *ir.Step, r *Repeat) (err error) {
	if name := s.MultiInstance.OutputCollection; name != "" && i.Action != "replay" {
		i.Variables, err = p.Commit(s, i.Variables, map[string]any{name: r.Results}, i.Branches)
	}
	return err
}

var errUncaught = errors.New("uncaught error")

// haltedError marks an error end event nothing catches: an incident with
// no work to go back to.
const haltedError = "error"

func (r *Raised) String() string {
	if r.Message == "" {
		return r.Code
	}
	return r.Code + ": " + r.Message
}

// catcher finds the open error or escalation event that catches a code thrown at token,
// with the entry of its scope it belongs to.
func (i *Instance) catcher(p verify.Program, token, kind, code string) string {
	token, _, _ = repeated(token)
	for _, e := range p.Catches(base(token), kind, code) {
		best := ""
		for _, c := range i.Catching {
			if base(c) == e.ID && under(token, suffix(c)) && (best == "" || len(suffix(c)) > len(suffix(best))) {
				best = c
			}
		}
		if best != "" {
			return best
		}
	}
	return ""
}

// uncaught ends the instance when a caller catches its error, and
// otherwise returns errUncaught.
func (i *Instance) uncaught() error {
	if i.outside == nil {
		return errUncaught
	}
	caught, err := i.outside(i.Raised.Code)
	if err != nil {
		return err
	}
	if !caught {
		return errUncaught
	}
	i.Waits, i.Catching, i.Deferred, i.Arrivals, i.Repeats = nil, nil, nil, nil, nil
	i.Completed, i.Undoing = nil, nil
	i.Assignee, i.Worker, i.Due, i.Deadline, i.Form, i.Input = "", "", nil, nil, nil, nil
	i.CandidateGroups, i.CandidateUsers, i.Claimed, i.Correlation = nil, nil, false, ""
	i.Status, i.Failure = "cancelled", "ended by error "+i.Raised.String()
	return nil
}
