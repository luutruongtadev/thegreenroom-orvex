package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

type ForkRequest struct {
	Revision          int64
	Step              string
	Variables, Output map[string]any
	Timeout           bool
}

// Fork advances one historical wait on a private copy. No lease, clock tick,
// external worker, publication or persistent command is involved.
func (e *Engine) Fork(ctx context.Context, t, id string, r ForkRequest) (Instance, error) {
	i, err := read(e.db.QueryRow(ctx, "SELECT snapshot FROM orvex_history WHERE tenant=$1 AND id=$2 AND revision=$3", t, id, r.Revision))
	if err != nil {
		return Instance{}, err
	}
	d, err := e.Definition(ctx, t, i.Version)
	if err != nil {
		return Instance{}, err
	}
	now := i.At
	i.Action = "sandbox"
	i.Raised, i.Thrown, i.Finished, i.Sent = nil, "", false, nil
	if r.Revision == 1 && r.Step == "" {
		if r.Timeout {
			return Instance{}, ErrConflict
		}
		if r.Variables == nil {
			r.Variables = i.Variables
		}
		i = Instance{Deployment: i.Deployment, Part: i.Part, Action: "sandbox", At: now}
		r.Output = r.Variables
	} else {
		if r.Step == "" {
			return Instance{}, ErrConflict
		}
		if err = i.focus(r.Step, r.Revision); err != nil {
			return Instance{}, err
		}
		if r.Variables != nil {
			p, err := d.of(i).program()
			if err != nil {
				return Instance{}, err
			}
			i.Variables, err = verify.Values(r.Variables, p.Types)
			if err != nil {
				return Instance{}, err
			}
		}
		if r.Timeout {
			if i.Deadline == nil {
				return Instance{}, ErrConflict
			}
			now = *i.Deadline
			i.Action = "timeout"
		} else if i.Status == "timer" && i.Due != nil {
			now = *i.Due
		}
	}
	if err = i.advance(ctx, d.of(i), r.Output, now); err != nil {
		return Instance{}, err
	}
	i.At = now
	i.Revision++
	i.ID = ""
	i.Actor = ""
	i.Action = "sandbox"
	return i, nil
}

type Fixture struct {
	Suite    verify.Suite
	Missing  []string
	Warnings []string
}

// Fixture exports only the data needed to author a Verify suite.
func (e *Engine) Fixture(ctx context.Context, t, id string) (Fixture, error) {
	var f Fixture
	h, err := e.History(ctx, t, id)
	if err != nil {
		return f, err
	}
	if len(h) == 0 {
		return f, pgx.ErrNoRows
	}
	first := h[0]
	d, err := e.Definition(ctx, t, first.Version)
	if err != nil {
		return f, err
	}
	f.Suite = verify.Suite{Types: d.Types, Cases: []verify.Case{{ID: "replay-" + id, Variables: first.Variables, Now: first.At.Unix()}}, Mocks: map[string]verify.Mock{}, FailOnMappingChange: true}
	rows, err := e.db.Query(ctx, "SELECT revision,debug_output FROM orvex_history WHERE tenant=$1 AND id=$2 AND debug_output IS NOT NULL AND revision<=$3", t, id, h[len(h)-1].Revision)
	if err != nil {
		return f, err
	}
	defer rows.Close()
	outputs := map[int64]map[string]any{}
	for rows.Next() {
		var rev int64
		var raw []byte
		if err := rows.Scan(&rev, &raw); err != nil {
			return f, err
		}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		var v map[string]any
		if err := decoder.Decode(&v); err != nil {
			return f, err
		}
		outputs[rev] = v
	}
	if err := rows.Err(); err != nil {
		return f, err
	}
	program, err := e.programs.get(d.of(first))
	if err != nil {
		return f, err
	}
	seen := map[string]bool{}
	for n, s := range h {
		for _, w := range s.Waits {
			if seen[w.Step] || w.Status == "timer" {
				continue
			}
			seen[w.Step] = true
			if (w.Status == "message" || w.Status == "signal") && w.Scope != "" && !slices.ContainsFunc(h[n+1:], func(next Instance) bool { return next.Handled == w.Step && next.Action == "correlate" }) {
				continue
			}
			if step := program.Step(base(w.Step)); step != nil && step.Part {
				// One item of a repeated subprocess: its own steps have the
				// mocks, each used once per item in item order.
				if err := e.inside(ctx, t, w.Correlation, &f); err != nil {
					return f, err
				}
				continue
			}
			key := w.Worker
			if key == "" {
				key = base(w.Step)
			}
			_, run, repeats := repeated(w.Step)
			if _, exists := f.Suite.Mocks[key]; exists && !repeats {
				f.Warnings = append(f.Warnings, "Shared mock key: "+key)
				continue
			}
			mock := verify.Mock{Output: map[string]any{}}
			found := false
			for _, next := range h[n+1:] {
				if next.Handled != w.Step {
					continue
				}
				if next.Action == "timeout" && w.Deadline != nil {
					mock.Seconds = int64(w.Deadline.Sub(s.At)/time.Second) + 1
					found = true
					break
				}
				if next.Action == "throw" {
					mock.Error, found = next.Thrown, true
					mock.Seconds = int64(next.At.Sub(s.At) / time.Second)
					break
				}
				if next.Action == "return" {
					child, err := e.Get(ctx, t, w.Correlation)
					if err != nil {
						return f, err
					}
					mock.Output, found = child.Variables, true
					mock.Seconds = int64(next.At.Sub(s.At) / time.Second)
					break
				}
				if next.Action == "complete" || next.Action == "correlate" {
					if out, ok := outputs[next.Revision]; ok {
						mock.Output = out
						found = true
					}
					mock.Seconds = int64(next.At.Sub(s.At) / time.Second)
					if (w.Status == "message" || w.Status == "signal") && w.Scope != "" {
						for _, extra := range h[n+1:] {
							if extra.Revision > next.Revision && extra.Handled == w.Step && extra.Action == "correlate" {
								mock.RepeatAt = append(mock.RepeatAt, int64(extra.At.Sub(s.At)/time.Second))
							}
						}
					}
					break
				}
			}
			if repeats {
				// Each run of a repeated task is one visit, in item order. A
				// run its task ended without waits past every other.
				all := f.Suite.Mocks[key]
				for len(all.Visits) <= run {
					all.Visits = append(all.Visits, verify.VisitMock{Seconds: 1 << 30})
				}
				if found {
					all.Visits[run] = verify.VisitMock{Seconds: mock.Seconds, Output: mock.Output, Error: mock.Error}
				}
				f.Suite.Mocks[key] = all
				dropped := slices.ContainsFunc(h[n+1:], func(next Instance) bool {
					return !slices.ContainsFunc(next.Waits, func(o Wait) bool { return o.Step == w.Step && o.Revision == w.Revision }) && next.Handled != w.Step
				})
				if !found && !dropped {
					f.Missing = append(f.Missing, fmt.Sprintf("%s (%s)", w.Step, key))
				}
				continue
			}
			if !found {
				f.Missing = append(f.Missing, fmt.Sprintf("%s (%s)", w.Step, key))
			}
			f.Suite.Mocks[key] = mock
		}
	}
	if h[len(h)-1].Status != "completed" {
		f.Warnings = append(f.Warnings, "Incomplete run. Supply mocks for downstream steps.")
	}
	return f, nil
}

func (e *Engine) DecisionLabels(ctx context.Context, t, id string) (map[string]string, error) {
	i, err := e.Get(ctx, t, id)
	if err != nil {
		return nil, err
	}
	d, err := e.Definition(ctx, t, i.Version)
	if err != nil {
		return nil, err
	}
	p, err := d.program()
	if err != nil {
		return nil, err
	}
	return p.DecisionLabels(), nil
}

// inside adds the mocks of one run of a repeated subprocess. The runs share
// the names, so each adds one visit.
func (e *Engine) inside(ctx context.Context, t, id string, f *Fixture) error {
	child, err := e.Fixture(ctx, t, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // it never started
	}
	if err != nil {
		return err
	}
	f.Missing = append(f.Missing, child.Missing...)
	for key, m := range child.Suite.Mocks {
		all := f.Suite.Mocks[key]
		if len(m.Visits) > 0 {
			all.Visits = append(all.Visits, m.Visits...)
		} else {
			all.Visits = append(all.Visits, verify.VisitMock{Seconds: m.Seconds, Output: m.Output, Error: m.Error})
		}
		f.Suite.Mocks[key] = all
	}
	return nil
}
