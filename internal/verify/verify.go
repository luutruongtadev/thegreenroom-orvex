// Package verify compares two acyclic workflows using isolated, deterministic scenarios.
package verify

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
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
	Types    map[string]string
	Cases    []Case
	Mocks    map[string]Mock
	Policies []Policy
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
	Path      []string
	Decisions []string
	Now       int64
	Missing   []string
}
type Result struct {
	ID            string
	Before, After Trace
	Changed       bool
}
type Report struct {
	Changed, Violations int
	Cases               []Result
	Findings            []Finding
	Scope               string
	Untested            map[string][]string
}
type route struct {
	ir.Edge
	test expression.Condition
}
type Program struct {
	plan   *ir.Plan
	routes map[string][]route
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
	m := Program{p, map[string][]route{}}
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
		if s.Kind == "parallelGateway" {
			return Program{}, fmt.Errorf("%s: parallel execution outside Verify scope", s.ID)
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

func Values(raw map[string]any, types map[string]string) (map[string]any, error) {
	out := map[string]any{}
	for k, v := range raw {
		if k == "now" {
			return nil, fmt.Errorf("now is reserved")
		}
		if n, ok := v.(json.Number); ok {
			i, err := n.Int64()
			if err != nil {
				return nil, err
			}
			v = i
		}
		valid := false
		switch v.(type) {
		case int64:
			valid = types[k] == "int"
		case string:
			valid = types[k] == "string"
		case bool:
			valid = types[k] == "bool"
		}
		if !valid {
			return nil, fmt.Errorf("%s: undeclared or wrong type", k)
		}
		out[k] = v
	}
	return out, nil
}

func (m Program) run(ctx context.Context, vars map[string]any, now int64, mocks map[string]Mock) (Trace, error) {
	t := Trace{Now: now}
	vars = maps.Clone(vars)
	vars["now"] = now
	active := m.plan.Steps[0].ID
	for _, s := range m.plan.Steps {
		if s.ID != active {
			continue
		}
		t.Path = append(t.Path, s.ID)
		if s.Kind == "serviceTask" {
			mock, ok := mocks[s.Worker]
			if !ok || s.Worker == "" {
				return t, fmt.Errorf("%s: missing mock for %q", s.ID, s.Worker)
			}
			if t.Now > math.MaxInt64-mock.Seconds {
				return t, fmt.Errorf("clock overflow")
			}
			t.Now += mock.Seconds
			vars["now"] = t.Now
			maps.Copy(vars, mock.Output)
		}
		if s.Kind == "timer" {
			if t.Now > math.MaxInt64-s.Seconds {
				return t, fmt.Errorf("clock overflow")
			}
			t.Now += s.Seconds
			vars["now"] = t.Now
		}
		next, decision, err := m.Next(ctx, s.ID, vars)
		if err != nil {
			return t, err
		}
		if decision != "" {
			t.Decisions = append(t.Decisions, decision)
		}
		active = next
	}
	return t, nil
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
		if len(rs) > 1 {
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
		if k == "now" || (v != "int" && v != "bool" && v != "string") {
			return report, fmt.Errorf("invalid declaration %q", k)
		}
		types[k] = v
	}
	mocks := map[string]Mock{}
	for k, v := range suite.Mocks {
		out, err := Values(v.Output, types)
		if err != nil || v.Seconds < 0 {
			return report, fmt.Errorf("invalid mock %q (check output and seconds)", k)
		}
		mocks[k] = Mock{v.Seconds, out}
	}
	var policies []expression.Condition
	for _, p := range suite.Policies {
		test, err := (expression.Compiler{}).CompileCondition(expression.Expression{Language: "cel", Source: p.When}, types)
		if err != nil || p.Require == "" {
			return report, fmt.Errorf("invalid policy %q for %q: %v", p.When, p.Require, err)
		}
		policies = append(policies, test)
	}
	before, err := Compile(req.Before, types)
	if err != nil {
		return report, fmt.Errorf("before: %w", err)
	}
	after, err := Compile(req.After, types)
	if err != nil {
		return report, fmt.Errorf("after: %w", err)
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
		result.Before, err = before.run(ctx, vars, c.Now, mocks)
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
		result.Changed = !slices.Equal(result.Before.Path, result.After.Path)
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
