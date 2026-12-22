package verify

import (
	"maps"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
)

// raisedError is a BPMN error on its way to the event that catches it.
type raisedError struct {
	code, message string
	output        map[string]any
}

func (r raisedError) values() map[string]any { return ErrorValues(r.code, r.message, r.output) }

// ErrorValues is what an error event may write: the thrown variables with
// errorCode and errorMessage.
func ErrorValues(code, message string, output map[string]any) map[string]any {
	out := maps.Clone(output)
	if out == nil {
		out = map[string]any{}
	}
	out["errorCode"], out["errorMessage"] = code, message
	return out
}

// Raised keeps the thrown values an error event declares as results.
func (m Program) Raised(event string, values map[string]any) map[string]any {
	return declared(m.nodes[event], values)
}

func declared(s *ir.Step, values map[string]any) map[string]any {
	out := map[string]any{}
	for k := range s.Results {
		root, _, _ := strings.Cut(k, ".")
		if v, ok := values[root]; ok {
			out[root] = v
		}
	}
	return out
}

// Catches orders the error or escalation events that may catch a code thrown at a step,
// innermost scope first and an exact code before a catch-all. Inside an
// event subprocess, the other events of its scope do not apply.
func (m Program) Catches(step, kind, code string) []*ir.Step {
	s := m.nodes[step]
	if s == nil {
		return nil
	}
	var out []*ir.Step
	fromEvent := false
	for sc := s.Scope; ; sc = m.scopeMap[sc].Parent {
		scope := sc
		if scope == "" {
			scope = m.plan.Process
		}
		for _, exact := range []bool{true, false} {
			for _, e := range m.events[scope] {
				if e.Kind != kind || caught(e) != code && caught(e) != "" || (caught(e) != "") != exact || fromEvent && m.Trigger(e.ID) {
					continue
				}
				out = append(out, e)
			}
		}
		if sc == "" {
			return out
		}
		fromEvent = m.scopeMap[sc].Event
	}
}

// caught is the error or escalation code an event catches.
func caught(e *ir.Step) string { return e.Error + e.Escalation }

func (m Program) catcher(s *ir.Step, kind, code string) *ir.Step {
	if all := m.Catches(s.ID, kind, code); len(all) > 0 {
		return all[0]
	}
	return nil
}

// callResults types the variables a call activity reads from the called
// process after the caller's variables they are written to.
func callResults(s *ir.Step, types map[string]string) {
	if s.Kind != "callActivity" || s.Outputs == nil || s.Results != nil {
		return
	}
	s.Results = map[string]string{}
	for target, x := range s.Outputs {
		path := source(x)
		if !validPath(path) {
			// The types an expression reads must be declared as results.
			s.Results = nil
			return
		}
		for i, r := range path {
			if r == '.' {
				s.Results[path[:i]] = "object"
			}
		}
		if s.Results[path] == "" && types[target] != "" {
			s.Results[path] = types[target]
		}
	}
}

// ChildOutput picks what a call activity takes from the variables of the
// process it called: the roots its results name, or with PropagateChild
// every variable both declare with the same type, or nothing.
func (m Program) ChildOutput(s *ir.Step, vars map[string]any) map[string]any {
	s = m.Body(s)
	if s.Results != nil {
		return declared(s, vars)
	}
	out := map[string]any{}
	if s.PropagateChild {
		for k, v := range vars {
			if n, err := Normalize(v); err == nil && matches(n, m.Types[k]) {
				out[k] = v
			}
		}
	}
	return out
}

// Known keeps the variables this process declares with a matching type.
func (m Program) Known(vars map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range vars {
		if n, err := Normalize(v); err == nil && k != "now" && matches(n, m.Types[k]) {
			out[k] = v
		}
	}
	return out
}
