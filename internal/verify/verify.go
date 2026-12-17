// Package verify compares two acyclic workflows using isolated, deterministic scenarios.
package verify

import (
	"context"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/expression"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/workflow"
)

type Source struct{ Format, Source string }
type Request struct {
	Before, After Source
	Suite         Suite
}
type Suite struct {
	FailOnMappingChange bool
	Types               map[string]string
	Cases               []Case
	Mocks               map[string]Mock
	Policies            []Policy
}
type Case struct {
	ID        string
	Variables map[string]any
	Now       int64
}
type Mock struct {
	Seconds int64
	Output  map[string]any
}
type Policy struct{ When, Require string }
type Trace struct {
	Outputs   map[string]map[string]any
	Inputs    map[string]map[string]any
	Variables map[string]any
	Path      []string
	Decisions []string
	Now       int64
	Missing   []string
}
type Result struct {
	ID                      string
	Before, After           Trace
	Changed, MappingChanged bool
}
type Report struct {
	Changed, Violations, MappingChanges int
	Cases                               []Result
	Findings                            []Finding
	Scope                               string
	Untested                            map[string][]string
}
type route struct {
	ir.Edge
	test expression.Condition
}
type Program struct {
	Types  map[string]string
	paths  map[string][]string
	joins  map[string][]string
	nodes  map[string]*ir.Step
	Degree map[string]int
	plan   *ir.Plan
	routes map[string][]route
	// rules holds the compiled rows of each decision table.
	rules map[string][]route
}

func Compile(src Source, types map[string]string) (Program, error) {
	g, err := workflow.Parse(strings.NewReader(src.Source), src.Format)
	if err != nil {
		return Program{}, err
	}
	p, err := g.Topology()
	if err != nil {
		return Program{}, err
	}
	schema := map[string]string{}
	maps.Copy(schema, types)
	for k, t := range g.Variables {
		if k == "now" || schema[k] != "" && schema[k] != t {
			return Program{}, fmt.Errorf("conflicting declaration %s", k)
		}
		schema[k] = t
	}
	if err := Schema(schema); err != nil {
		return Program{}, err
	}
	types = schema
	m := Program{plan: p, routes: map[string][]route{}, rules: map[string][]route{}, Types: types, Degree: map[string]int{}}
	if err := m.scopes(); err != nil {
		return Program{}, err
	}
	for _, e := range g.Edges {
		r := route{Edge: e}
		if x := e.Condition; x != nil {
			r.test, err = (expression.Compiler{}).CompileCondition(*x, types)
			if err != nil {
				return Program{}, fmt.Errorf("%s/%s at %d:%d (%s): %w", e.Source, e.ID, x.Line, x.Column, x.Language, err)
			}
		}
		m.routes[e.Source] = append(m.routes[e.Source], r)
	}
	for _, s := range p.Steps {
		if err := checkBinding(s, types); err != nil {
			return Program{}, fmt.Errorf("%s: %w", s.ID, err)
		}
		for i, rule := range s.Rules {
			r := route{Edge: ir.Edge{ID: fmt.Sprintf("%s.rules[%d]", s.ID, i), Source: s.ID}}
			if x := rule.When; x != nil {
				r.test, err = (expression.Compiler{}).CompileCondition(*x, types)
				if err != nil {
					return Program{}, fmt.Errorf("%s at %d:%d (%s): %w", r.ID, x.Line, x.Column, x.Language, err)
				}
			}
			m.rules[s.ID] = append(m.rules[s.ID], r)
		}
		rs := m.routes[s.ID]
		choice := s.Kind == "exclusiveGateway" && len(rs) > 1
		fallback := -1
		for i, r := range rs {
			if !choice && r.test != nil {
				return Program{}, fmt.Errorf("%s: conditions require a splitting exclusive gateway", s.ID)
			}
			if choice && r.ID == s.Default {
				if r.test != nil {
					return Program{}, fmt.Errorf("%s: conditional default", s.ID)
				}
				fallback = i
			} else if choice && r.test == nil {
				return Program{}, fmt.Errorf("%s: missing condition", r.ID)
			}
		}
		if choice {
			if fallback < 0 {
				return Program{}, fmt.Errorf("%s: explicit default required", s.ID)
			}
			def := rs[fallback]
			copy(rs[fallback:], rs[fallback+1:])
			rs[len(rs)-1] = def
		}
	}
	return m, nil
}

func (m Program) run(ctx context.Context, vars map[string]any, now int64, mocks map[string]Mock) (Trace, error) {
	t := Trace{Now: now, Outputs: map[string]map[string]any{}, Inputs: map[string]map[string]any{}}
	vars = maps.Clone(vars)
	delete(vars, "now")
	branches := Branches{}
	ready := map[string]int{m.plan.Steps[0].ID: 1}
	clocks := map[string]int64{m.plan.Steps[0].ID: now}
	// Steps after a non-interrupting timer see the variables from when the
	// timer fired. Compile keeps them from writing variables.
	side := map[string]map[string]any{}
	for _, s := range m.plan.Steps {
		if ready[s.ID] == 0 || s.Kind == "parallelGateway" && ready[s.ID] != m.Degree[s.ID] {
			continue
		}
		t.Path = append(t.Path, s.ID)
		local := m.Enter(s, vars, branches)
		snapshot, onSide := side[s.ID]
		if onSide {
			local = snapshot
		}
		at := clocks[s.ID]
		duration := s.Seconds
		targets := s.Next
		if s.Kind == "boundaryTimer" {
			// The wait was already counted on the task it interrupts.
			duration = 0
		}
		if s.Kind == "businessRuleTask" {
			out, rule, err := m.Decide(ctx, s.ID, local, at)
			if err != nil {
				return t, err
			}
			t.Decisions = append(t.Decisions, rule)
			if vars, err = m.Commit(s, vars, out, branches); err != nil {
				return t, fmt.Errorf("%s: %w", s.ID, err)
			}
			t.Outputs[s.ID] = m.projected(s, vars, out)
		}
		if s.Kind == "serviceTask" || s.Kind == "userTask" || s.Kind == "message" {
			var err error
			if s.Kind == "message" {
				if _, err = Correlation(s, local); err != nil {
					return t, err
				}
			} else {
				input, _, err := Input(s, local)
				if err != nil {
					return t, fmt.Errorf("%s: %w", s.ID, err)
				}
				t.Inputs[s.ID] = input
			}
			mock, ok := mocks[s.ID]
			switch s.Kind {
			case "serviceTask":
				mock, ok = mocks[s.Worker]
				if !ok || s.Worker == "" {
					return t, fmt.Errorf("%s: missing mock for %q", s.ID, s.Worker)
				}
			case "message":
				// A message mock says when it arrives and what it carries.
				mock, ok = mocks[s.Message]
				if !ok {
					return t, fmt.Errorf("%s: missing mock for message %q", s.ID, s.Message)
				}
			}
			duration = mock.Seconds
			// A task still running when its boundary timer fires is
			// interrupted: its output is discarded and the timer path runs.
			b := m.nodes[s.Boundary]
			if b != nil && duration > b.Seconds && b.NonInterrupting {
				// The timer starts its side path; the task carries on.
				ready[b.ID]++
				clocks[b.ID] = at + b.Seconds
				side[b.ID] = maps.Clone(local)
				b = nil
			}
			if b != nil && duration > b.Seconds {
				duration = b.Seconds
				targets = []string{b.ID}
				err = nil
			} else if onSide {
				// Side steps never write variables.
			} else if vars, err = m.Commit(s, vars, mock.Output, branches); err == nil {
				t.Outputs[s.ID] = m.projected(s, vars, mock.Output)
			}
			if err != nil {
				return t, fmt.Errorf("%s: %w", s.ID, err)
			}
		}
		if at > math.MaxInt64-duration {
			return t, fmt.Errorf("clock overflow")
		}
		at += duration
		t.Now = max(at, t.Now)
		if s.Kind == "eventBasedGateway" {
			winner, err := m.race(s, mocks)
			if err != nil {
				return t, err
			}
			t.Decisions = append(t.Decisions, m.Route(s.ID, winner))
			targets = []string{winner}
		}
		if s.Kind == "exclusiveGateway" {
			local = maps.Clone(local)
			local["now"] = at
			next, decision, err := m.Next(ctx, s.ID, local)
			if err != nil {
				return t, err
			}
			if decision != "" {
				t.Decisions = append(t.Decisions, decision)
			}
			targets = []string{next}
		}
		for _, id := range targets {
			if onSide {
				side[id] = snapshot
			}
			ready[id]++
			if prev, ok := clocks[id]; !ok || prev < at {
				clocks[id] = at
			}
		}
	}
	t.Variables = vars
	return t, nil
}

// projected reports what a step wrote to the process variables.
func (m Program) projected(s *ir.Step, vars, raw map[string]any) map[string]any {
	out := map[string]any{}
	if s.Outputs != nil {
		for k := range s.Outputs {
			v, _ := lookup(vars, k)
			put(out, k, v)
		}
		return out
	}
	for k := range raw {
		out[k] = vars[k]
	}
	return out
}

// Decide evaluates a decision table in order and returns the results of
// the first rule that holds, with the rule's ID. now is the clock in
// seconds, as for gateway conditions.
func (m Program) Decide(ctx context.Context, step string, vars map[string]any, now int64) (map[string]any, string, error) {
	vars = maps.Clone(vars)
	if vars == nil {
		vars = map[string]any{}
	}
	vars["now"] = now
	for i, r := range m.rules[step] {
		if r.test != nil {
			ok, err := r.test.Evaluate(ctx, vars)
			if err != nil {
				return nil, "", fmt.Errorf("%s: %w", r.ID, err)
			}
			if !ok {
				continue
			}
		}
		return maps.Clone(m.nodes[step].Rules[i].Then), r.ID, nil
	}
	return nil, "", fmt.Errorf("%s: no rule matched", step)
}

// race picks the event that fires first after an event-based gateway: a
// timer after its seconds, a message after its mock's seconds. A message
// without a mock never arrives. Ties go to the earlier outgoing flow.
func (m Program) race(s *ir.Step, mocks map[string]Mock) (string, error) {
	winner, best := "", int64(math.MaxInt64)
	for _, id := range s.Next {
		e := m.nodes[id]
		at := e.Seconds
		if e.Kind == "message" {
			mock, ok := mocks[e.Message]
			if !ok {
				continue
			}
			at = mock.Seconds
		}
		if at < best {
			winner, best = id, at
		}
	}
	if winner == "" {
		return "", fmt.Errorf("%s: no event can fire; add a timer or a message mock", s.ID)
	}
	return winner, nil
}

func (m Program) untested(cases []Result, after bool) []string {
	covered := map[string]bool{}
	for _, c := range cases {
		t := c.Before
		if after {
			t = c.After
		}
		for _, id := range t.Decisions {
			covered[id] = true
		}
	}
	missing := []string{}
	for _, s := range m.plan.Steps {
		rs := m.routes[s.ID]
		if s.Kind == "businessRuleTask" {
			rs = m.rules[s.ID]
		}
		if (s.Kind == "exclusiveGateway" || s.Kind == "eventBasedGateway" || s.Kind == "businessRuleTask") && len(rs) > 1 {
			for _, r := range rs {
				if !covered[r.ID] {
					missing = append(missing, r.ID)
				}
			}
		}
	}
	return missing
}

func Compare(ctx context.Context, req Request) (Report, error) {
	report := Report{Scope: "Only supplied cases. Policies use initial inputs. Static findings cover single-variable integer comparisons only."}
	suite := req.Suite
	if len(suite.Cases) == 0 {
		return report, fmt.Errorf("cases required")
	}
	types := map[string]string{"now": "int"}
	for k, v := range suite.Types {
		if k == "now" || !Type(v) {
			return report, fmt.Errorf("invalid declaration %q", k)
		}
		types[k] = v
	}
	mocks := map[string]Mock{}
	for k, v := range suite.Mocks {
		if v.Seconds < 0 {
			return report, fmt.Errorf("invalid mock %q (check output and seconds)", k)
		}
		mocks[k] = v
	}
	before, err := Compile(req.Before, types)
	if err != nil {
		return report, fmt.Errorf("before: %w", err)
	}
	after, err := Compile(req.After, types)
	if err != nil {
		return report, fmt.Errorf("after: %w", err)
	}
	types = after.Types
	var policies []expression.Condition
	for _, p := range suite.Policies {
		test, err := (expression.Compiler{}).CompileCondition(expression.Expression{Language: "cel", Source: p.When}, types)
		if err != nil || p.Require == "" {
			return report, fmt.Errorf("invalid policy %q for %q: %v", p.When, p.Require, err)
		}
		policies = append(policies, test)
	}
	if (len(before.plan.Steps) + len(after.plan.Steps) + len(policies)) > 1000000/len(suite.Cases) {
		return report, fmt.Errorf("suite too large: split into smaller batches")
	}
	report.Findings = append(before.analyze(ctx, "before"), after.analyze(ctx, "after")...)
	seen := map[string]bool{}
	for _, c := range suite.Cases {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		if c.ID == "" || seen[c.ID] {
			return report, fmt.Errorf("missing or duplicate case id %q", c.ID)
		}
		seen[c.ID] = true
		vars, err := Values(c.Variables, types)
		if err != nil {
			return report, fmt.Errorf("%s: %w", c.ID, err)
		}
		vars["now"] = c.Now
		result := Result{ID: c.ID}
		initial, err := Values(c.Variables, before.Types)
		if err != nil {
			return report, err
		}
		result.Before, err = before.run(ctx, initial, c.Now, mocks)
		if err != nil {
			return report, fmt.Errorf("%s before: %w", c.ID, err)
		}
		result.After, err = after.run(ctx, vars, c.Now, mocks)
		if err != nil {
			return report, fmt.Errorf("%s after: %w", c.ID, err)
		}
		for i, test := range policies {
			applies, err := test.Evaluate(ctx, vars)
			if err != nil {
				return report, fmt.Errorf("%s policy %d: %w", c.ID, i, err)
			}
			required := suite.Policies[i].Require
			for _, t := range []*Trace{&result.Before, &result.After} {
				if applies && !slices.Contains(t.Path, required) {
					t.Missing = append(t.Missing, required)
				}
			}
		}
		result.MappingChanged = !reflect.DeepEqual(result.Before.Outputs, result.After.Outputs) || !reflect.DeepEqual(result.Before.Inputs, result.After.Inputs) || !reflect.DeepEqual(result.Before.Variables, result.After.Variables)
		if result.MappingChanged {
			report.MappingChanges++
			if suite.FailOnMappingChange {
				result.After.Missing = append(result.After.Missing, "mapping regression")
			}
		}
		result.Changed = !slices.Equal(result.Before.Path, result.After.Path) || result.MappingChanged
		if result.Changed {
			report.Changed++
		}
		if len(result.After.Missing) > 0 {
			report.Violations++
		}
		report.Cases = append(report.Cases, result)
	}
	report.Untested = map[string][]string{"before": before.untested(report.Cases, false), "after": after.untested(report.Cases, true)}
	return report, nil
}

// Next applies the same ordered decision table in Verify and the durable engine.
func (m Program) Next(ctx context.Context, id string, vars map[string]any) (string, string, error) {
	rs := m.routes[id]
	for _, r := range rs {
		if r.test != nil {
			ok, err := r.test.Evaluate(ctx, vars)
			if err != nil {
				return "", "", fmt.Errorf("%s/%s: %w", id, r.ID, err)
			}
			if !ok {
				continue
			}
		}
		if len(rs) > 1 {
			return r.Target, r.ID, nil
		}
		return r.Target, "", nil
	}
	return "", "", nil
}
func (m Program) Plan() *ir.Plan { return m.plan }

// Route returns the ID of the flow from one step to another.
func (m Program) Route(from, to string) string {
	for _, r := range m.routes[from] {
		if r.Target == to {
			return r.ID
		}
	}
	return ""
}
