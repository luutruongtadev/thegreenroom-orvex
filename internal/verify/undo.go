package verify

import (
	"cmp"
	"maps"
	"math"
	"slices"

	"fmt"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
)

// All lists the program and its repeated subprocesses.
func (m Program) All() []Program {
	out := []Program{m}
	for _, id := range slices.Sorted(maps.Keys(m.parts)) {
		out = append(out, m.parts[id])
	}
	return out
}

// Part returns the program of a repeated subprocess, or m itself for "".
func (m Program) Part(id string) (Program, error) {
	if id == "" {
		return m, nil
	}
	part, ok := m.parts[id]
	if !ok {
		return Program{}, fmt.Errorf("unknown repeated subprocess %s", id)
	}
	return part, nil
}

// Sends is what a step sends with a signal: only what it maps, since every
// process that listens can read it.
func (m Program) Sends(s *ir.Step, vars map[string]any) (map[string]any, error) {
	if s.Inputs == nil {
		return map[string]any{}, nil
	}
	out, _, err := m.Input(s, vars)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", s.ID, err)
	}
	return out, nil
}

// owner is the program, or the part of it, that has a step.
func (m Program) owner(step string) Program {
	for _, p := range m.All() {
		if p.nodes[step] != nil {
			return p
		}
	}
	return m
}

// EscalationValues is what an escalation event may write.
func EscalationValues(code string) map[string]any { return map[string]any{"escalationCode": code} }

// escalated finds the event that catches what a step escalates. Nothing
// catching it is no fault: an escalation only informs.
func (m Program) escalated(s *ir.Step) *ir.Step {
	if s.Escalation == "" || s.Event() {
		return nil
	}
	return m.catcher(s, "boundaryEscalation", s.Escalation)
}

// Undoes reports whether compensation thrown at a step undoes a completed
// activity: one in the scope of the throw, or for an event subprocess in
// the scope it belongs to, and with Undo only that activity or subprocess.
func (m Program) Undoes(throw *ir.Step, activity string) bool {
	scope := throw.Scope
	for m.scopeMap[scope].Event {
		scope = m.scopeMap[scope].Parent
	}
	if scope == "" {
		scope = m.plan.Process
	}
	if !m.Within(activity, scope) {
		return false
	}
	return throw.Undo == "" || throw.Undo == activity || m.scopeMap[throw.Undo].ID != "" && m.Within(activity, throw.Undo)
}

// finished is one completion of an activity that can be undone.
type finished struct {
	n    int
	step string
	at   int64
}

// undoing is one run of a compensation step.
type undoing struct {
	of       finished
	exec     Execution
	mock     Mock
	incident bool
	raised   *raisedError
}

// undo plans the compensation steps a throw runs, one after the other and
// the last activity first, up to one that fails.
func (m Program) undo(s *ir.Step, completed []finished, at int64, mocks map[string]Mock, visits map[string]int) ([]undoing, int64, error) {
	var todo []finished
	for _, f := range completed {
		if f.at <= at && m.Undoes(s, f.step) {
			todo = append(todo, f)
		}
	}
	slices.SortStableFunc(todo, func(a, b finished) int { return cmp.Compare(a.at, b.at) })
	slices.Reverse(todo)
	var out []undoing
	clock := at
	for _, f := range todo {
		h := m.nodes[m.nodes[f.step].Compensate]
		mock, err := m.taskMock(h, mocks, visits)
		if err != nil {
			return nil, 0, err
		}
		u := undoing{of: f, mock: mock}
		seconds, attempts := mock.Seconds, 0
		if h.Kind == "serviceTask" {
			if seconds, attempts, u.incident, err = simulateAttempts(h, mock); err != nil {
				return nil, 0, err
			}
		}
		if clock > math.MaxInt64-seconds {
			return nil, 0, fmt.Errorf("clock overflow")
		}
		u.exec = Execution{Step: h.ID, Kind: h.Kind, Worker: h.Worker, Started: clock, Finished: clock + seconds, Attempts: attempts}
		clock += seconds
		if mock.Error != "" && !u.incident {
			u.raised = &raisedError{mock.Error, mock.ErrorMessage, mock.Output}
		}
		out = append(out, u)
		if u.incident || u.raised != nil {
			break
		}
	}
	return out, clock - at, nil
}
