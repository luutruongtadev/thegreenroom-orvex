package verify

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/expression"
)

type Unreachable struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}
type Suggestions struct {
	Cases       []Case        `json:"cases"`
	Unreachable []Unreachable `json:"unreachable"`
}

// Keep the legacy suite serializer intact while producing copyable v2 cases.
func (s Suggestions) MarshalJSON() ([]byte, error) {
	type proposal struct {
		ID           string         `json:"id"`
		Variables    map[string]any `json:"variables,omitempty"`
		Now          int64          `json:"now,omitempty"`
		Start        Nodes          `json:"start,omitempty"`
		Stop         Nodes          `json:"stop,omitempty"`
		StartOnly    string         `json:"startOnly,omitempty"`
		Assert       []string       `json:"assert,omitempty"`
		AssertBefore []string       `json:"assertBefore,omitempty"`
		Generated    bool           `json:"generated"`
		Reason       string         `json:"reason"`
	}
	rows := make([]proposal, 0, len(s.Cases))
	for _, c := range s.Cases {
		rows = append(rows, proposal{c.ID, c.Variables, c.Now, c.Start, c.Stop, c.StartOnly, c.Assert, c.AssertBefore, c.Generated, c.Reason})
	}
	return json.Marshal(struct {
		Cases       []proposal    `json:"cases"`
		Unreachable []Unreachable `json:"unreachable"`
	}{rows, s.Unreachable})
}

func (m Program) probe(ctx context.Context, s Suite, c Case) (Trace, error) {
	raw, _ := defaults(s, c)
	v, err := Values(raw, m.Types)
	if err != nil {
		return Trace{}, err
	}
	m.scenario = c
	return m.scenarioRun(ctx, v, s.Mocks)
}
func touched(e Element, t Trace, inv map[string]item) bool {
	switch e.Kind {
	case "node":
		return t.States[e.ID] == "executed"
	case "flow", "branch":
		return slices.Contains(t.Flows, e.ID)
	case "rule":
		rule := inv["rule:"+e.ID]
		return slices.Contains(t.Decisions, rule.traceID) || slices.ContainsFunc(rule.aliases, func(id string) bool { return slices.Contains(t.Decisions, id) })
	}
	return false
}
func targetStart(m Program, e Element) string {
	if e.Kind == "node" {
		return m.entry(e.ID)
	}
	return e.Source
}
func (m Program) stopAfter(path, other []string, e Element) Nodes {
	start := targetStart(m, e)
	if e.Target != "" {
		start = e.Target
	}
	i := slices.Index(path, start)
	if i < 0 {
		return nil
	}
	for _, id := range path[i+1:] {
		if slices.Contains(other, id) {
			return Nodes{id}
		}
	}
	return nil
}
func thresholdValues(m Program, e Element) []Case {
	var points []Case
	for _, r := range m.routes[e.Source] {
		if r.ID != e.ID || r.test == nil {
			continue
		}
		for _, p := range expression.Thresholds(r.test) {
			for _, v := range appendBoundary(nil, p.Value) {
				c := Case{Variables: map[string]any{p.Variable: v}}
				if p.Variable == "now" {
					c.Now = v
					c.Variables = nil
				}
				points = append(points, c)
			}
		}
	}
	return points
}
func suggestionChecks(m Program, t Trace, e Element, full bool) []string {
	var checks []string
	if e.Target != "" && t.States[e.Target] == "executed" {
		checks = append(checks, fmt.Sprintf("isNodeExecuted(%q)", e.Target))
	}
	if !e.Removed {
		if e.Kind == "rule" {
			for _, id := range t.Path {
				for j, rule := range m.rules[id] {
					name := ruleName(m.nodes[id], j)
					if (name == e.ID || m.nodes[id].Decision+"#"+name == e.ID) && slices.Contains(t.Decisions, rule.ID) {
						checks = append(checks, fmt.Sprintf("decisionRule(%q) == %q", id, name))
					}
				}
			}
		}
		if e.Kind == "node" {
			checks = append(checks, fmt.Sprintf("isNodeExecuted(%q)", e.ID))
		}
		if e.Kind == "flow" || e.Kind == "branch" {
			checks = append(checks, fmt.Sprintf("isFlowTaken(%q)", e.ID))
		}
	}
	if full && len(t.Path) > 0 {
		for i := len(t.Path) - 1; i >= 0; i-- {
			id := t.Path[i]
			if m.nodes[id].Kind == "endEvent" {
				checks = append(checks, fmt.Sprintf("endedAt(%q)", id))
				break
			}
		}
	}
	return checks
}

// Suggest runs every candidate. Only observed hits can be credited to a target.
func Suggest(ctx context.Context, req Request) (Suggestions, error) {
	out := Suggestions{Cases: []Case{}, Unreachable: []Unreachable{}}
	p, err := prepare(req)
	if err != nil {
		return out, err
	}
	a, b := p.before, p.after
	s, _ := declarations(req.Suite)
	var base Report
	if len(s.Cases) > 0 {
		base, err = Compare(ctx, req)
		if err != nil {
			return out, err
		}
	} else {
		base.measure(a, b)
	}
	old, inv := a.inventory(), b.inventory()
	changeset := changes(old, inv)
	targets := slices.Clone(base.Metrics.Changed.Uncovered)
	near := map[string]bool{}
	for _, e := range changeset {
		near[e.Source] = true
		near[e.ID] = true
		near[e.Target] = true
	}
	for _, local := range []bool{true, false} {
		for _, e := range base.Metrics.Branch.Uncovered {
			if near[e.Source] != local {
				continue
			}
			if slices.ContainsFunc(targets, func(x Element) bool { return x.ID == e.ID }) {
				continue
			}
			targets = append(targets, e)
		}
	}
	// Include covered edits for boundary probes and end-to-end checks.
	for _, e := range changeset {
		if !slices.ContainsFunc(targets, func(x Element) bool { return x.ID == e.ID }) {
			targets = append(targets, e)
		}
	}
	priority := map[string]int{}
	pool := []Case{{}}
	used := map[string]bool{}
	for _, c := range s.Cases {
		used[c.ID] = true
		pool = append(pool, Case{Now: c.Now, Variables: c.Variables})
	}
	expanded, genErr := Generate(ctx, req)
	if genErr == nil {
		pool = append(pool, expanded.Cases[len(s.Cases):]...)
	}
	emit := func(c Case, rank int) {
		if len(out.Cases) >= 512 {
			return
		}
		c.Generated = true
		for n := len(out.Cases) + 1; ; n++ {
			c.ID = fmt.Sprintf("suggest-%d", n)
			if !used[c.ID] {
				break
			}
		}
		used[c.ID] = true
		priority[c.ID] = rank
		out.Cases = append(out.Cases, c)
	}
	budget := 2000000 / max(1, len(a.plan.Steps)+len(b.plan.Steps))
	for _, e := range targets {
		model, index := b, inv
		if e.Removed {
			model, index = a, old
		}
		start := targetStart(model, e)
		rank := 0
		if e.Kind == "branch" {
			rank = 3
			if near[e.Source] {
				rank = 1
			}
		} else if len(base.Metrics.Changed.CoveredBy[e.ID]) > 0 {
			rank = 2
		}
		if e.Kind == "node" && e.Source != "" && a.nodes[e.Source] != nil && b.nodes[e.Source] != nil && model.nodes[start] != nil && !model.nodes[start].Event() {
			start = e.Source
		}
		reason := "covers changed " + e.Kind + " " + e.ID
		if e.Kind == "branch" {
			reason = "covers uncovered branch " + e.ID
		}
		if e.Condition != "" {
			reason += " ("
			if e.Previous != "" {
				reason += e.Previous + " → "
			}
			reason += e.Condition + ")"
		}
		points := thresholdValues(model, e)
		candidates := append(slices.Clone(points), pool...)
		if e.Kind == "branch" || e.Kind == "flow" {
			for _, r := range model.routes[e.Source] {
				if r.ID != e.ID {
					other := e
					other.ID = r.ID
					candidates = append(candidates, thresholdValues(model, other)...)
				}
			}
		}
		if len(points) > 0 && len(s.Cases) > 0 {
			for _, v := range points {
				extra := maps.Clone(s.Cases[0].Variables)
				if extra == nil {
					extra = map[string]any{}
				}
				maps.Copy(extra, v.Variables)
				v.Variables = extra
				candidates = append(candidates, v)
			}
		}
		hit, full := false, false
		why := "no matching execution with supported literal thresholds, defaults and domains"
		var boundaries []Case
		for i, seed := range candidates {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			if budget <= 0 || len(out.Cases) >= 512 {
				why = "generation limit reached"
				break
			}
			budget--
			c := seed
			c.Reason = reason
			if !hit || i < len(points) {
				c.Start = Nodes{start}
				if a.nodes[start] == nil {
					c.StartOnly = "after"
				}
				if b.nodes[start] == nil {
					c.Start = nil
				}
				at, ae := a.probe(ctx, s, c)
				bt, be := b.probe(ctx, s, c)
				if be != nil {
					why = be.Error()
				} else if ae != nil && c.StartOnly == "" {
					why = ae.Error()
				} else if bt.Incident == "" {
					trace := bt
					if e.Removed {
						trace = at
					}
					matched := touched(e, trace, index)
					if matched && !hit {
						c.Stop = model.stopAfter(bt.Path, at.Path, e)
						if len(c.Stop) > 0 {
							st, se := b.probe(ctx, s, c)
							ot, oe := a.probe(ctx, s, c)
							if se != nil || oe != nil || len(st.Waiting) == 0 || len(ot.Waiting) == 0 || !e.Removed && !touched(e, st, index) || e.Removed && !touched(e, ot, index) {
								c.Stop = nil
							} else {
								bt = st
								at = ot
							}
						}
						c.Assert = suggestionChecks(b, bt, e, false)
						if e.Removed {
							beforeElement := e
							beforeElement.Removed = false
							c.AssertBefore = suggestionChecks(a, at, beforeElement, false)
						}
						// Drop seed fields which do not change the selected segment.
						if len(c.Variables) > 1 && len(c.Variables) <= 32 {
							c.Variables = maps.Clone(c.Variables)
							for _, k := range slices.Sorted(maps.Keys(c.Variables)) {
								if budget <= 0 {
									break
								}
								budget--
								v := c.Variables[k]
								delete(c.Variables, k)
								left, le := a.probe(ctx, s, c)
								right, re := b.probe(ctx, s, c)
								same := func(x, y Trace) bool {
									return slices.Equal(x.Path, y.Path) && slices.Equal(x.Flows, y.Flows) && slices.Equal(x.Decisions, y.Decisions) && slices.Equal(x.Waiting, y.Waiting) && x.Incident == y.Incident
								}
								if re != nil || !same(right, bt) || c.StartOnly == "" && (le != nil || !same(left, at)) {
									c.Variables[k] = v
								}
							}
						}
						emit(c, rank)
						hit = true
					} else if i < len(points) && e.Kind == "flow" && bt.States[start] == "executed" {
						c.Reason = "boundary for " + e.ID
						for _, r := range b.routes[start] {
							if slices.Contains(bt.Flows, r.ID) {
								c.Assert = []string{fmt.Sprintf("isFlowTaken(%q)", r.ID)}
								break
							}
						}
						if len(c.Assert) > 0 {
							for _, id := range bt.Path[1:] {
								if slices.Contains(at.Path, id) && id != start {
									c.Stop = Nodes{id}
									break
								}
							}
							boundaries = append(boundaries, c)
						}
					}
				}
			}
			if !full && e.Kind != "branch" && len(out.Cases) < 512 {
				c = seed
				c.Reason = reason + " end-to-end"
				at, ae := a.probe(ctx, s, c)
				bt, be := b.probe(ctx, s, c)
				trace := bt
				if e.Removed {
					trace = at
				}
				if ae == nil && be == nil && bt.Incident == "" && touched(e, trace, index) {
					c.Assert = suggestionChecks(b, bt, e, true)
					emit(c, rank)
					full = true
				}
			}
			if hit && (full || e.Kind == "branch") && i+1 >= len(points) {
				break
			}
		}
		for _, c := range boundaries {
			if len(out.Cases) < 512 {
				emit(c, 2)
			}
		}
		if !hit || !full && e.Kind != "branch" {
			if genErr != nil && !strings.Contains(genErr.Error(), "no direct integer") {
				why += ": " + genErr.Error()
			}
			if hit {
				why = "end-to-end: " + why
			}
			out.Unreachable = append(out.Unreachable, Unreachable{e.ID, why})
		}
	}
	slices.SortStableFunc(out.Cases, func(a, b Case) int { return priority[a.ID] - priority[b.ID] })
	// Re-run the final minimized segment including its assertions. Do not
	// filter out violations of user policies: those are useful findings.
	valid := out.Cases[:0]
	for _, c := range out.Cases {
		if err := ctx.Err(); err != nil {
			return Suggestions{}, err
		}
		if err := replayProposal(ctx, a, b, s, c); err != nil {
			out.Unreachable = append(out.Unreachable, Unreachable{c.ID, err.Error()})
			continue
		}
		valid = append(valid, c)
	}
	out.Cases = valid
	return out, ctx.Err()
}

func replayProposal(ctx context.Context, a, b Program, s Suite, c Case) error {
	r := Result{ID: c.ID, BeforeSkipped: c.StartOnly == "after"}
	run := func(m Program, dst *Trace) error {
		t, err := m.probe(ctx, s, c)
		if err != nil {
			return err
		}
		if t.Incident != "" {
			return fmt.Errorf("incident at %s", t.Incident)
		}
		if len(c.Stop) > 0 && len(t.Waiting) == 0 {
			return fmt.Errorf("stop not reached")
		}
		*dst = t
		return nil
	}
	if !r.BeforeSkipped {
		if err := run(a, &r.Before); err != nil {
			return fmt.Errorf("before: %w", err)
		}
	}
	if err := run(b, &r.After); err != nil {
		return fmt.Errorf("after: %w", err)
	}
	if err := evaluateAssertions(ctx, &r, a, b, c); err != nil {
		return err
	}
	if len(r.After.Missing) > 0 {
		return fmt.Errorf("replay: %s", strings.Join(r.After.Missing, ", "))
	}
	return nil
}
