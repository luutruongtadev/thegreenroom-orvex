package verify

import (
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
)

type Policy struct {
	When, Require             string
	Type, Before, Forbid      string
	At                        string
	Variables                 map[string]any
	MaxExecutions, MaxSeconds *int64
}

type Expected struct {
	Path, Decisions []string
	Variables       map[string]any
	Seconds         *int64
	Incident        string
}

type Execution struct {
	Step, Kind, Worker, Assignee string
	Started, Finished            int64
	Attempts                     int
	Interrupted                  bool
}

func (p Policy) validate() error {
	if p.Require == "" && p.Forbid == "" && p.At == "" && p.MaxSeconds == nil {
		return fmt.Errorf("missing requirement")
	}
	if p.Require == "" && (p.Type != "" || p.Before != "" || p.MaxExecutions != nil) {
		return fmt.Errorf("type, before and maxExecutions need require")
	}
	if (p.At == "") != (len(p.Variables) == 0) {
		return fmt.Errorf("at and variables must be paired")
	}
	if p.MaxSeconds != nil && *p.MaxSeconds < 0 || p.MaxExecutions != nil && *p.MaxExecutions < 1 {
		return fmt.Errorf("invalid policy limit")
	}
	return nil
}

func (t *Trace) checkVariables(where string, actual, expected map[string]any) {
	for _, k := range slices.Sorted(maps.Keys(expected)) {
		want, err := Normalize(expected[k])
		got, ok := lookup(actual, k)
		if err != nil || !ok || !reflect.DeepEqual(got, want) {
			t.Missing = append(t.Missing, where+" variable "+k)
		}
	}
}

func (t *Trace) checkPolicy(p Policy, start int64, program Program) {
	if p.Forbid != "" && slices.Contains(t.Path, p.Forbid) {
		t.Missing = append(t.Missing, "forbidden "+p.Forbid)
	}
	if p.MaxSeconds != nil && uint64(t.Now)-uint64(start) > uint64(*p.MaxSeconds) {
		t.Missing = append(t.Missing, "SLA exceeded")
	}
	if p.At != "" && !slices.Contains(t.Path, p.At) {
		t.Missing = append(t.Missing, "missing checkpoint "+p.At)
	}
	if p.Require == "" {
		return
	}
	kind := p.Type
	if kind == "human" {
		kind = "userTask"
	}
	if kind == "job" {
		kind = "serviceTask"
	}
	count := 0
	var finished int64
	badOrder := false
	left, right := program.paths[p.Require], program.paths[p.Before]
	common := min(len(left), len(right))
	independent := !slices.Equal(left[:common], right[:common])
	for _, e := range t.Executions {
		if e.Step == p.Before {
			// A topological traversal can visit two independent branches in either order.
			if count == 0 || finished > e.Started || independent {
				badOrder = true
			}
		}
		if e.Step == p.Require && !e.Interrupted {
			count++
			finished = e.Finished
			if kind != "" && e.Kind != kind {
				t.Missing = append(t.Missing, p.Require+" must be "+kind)
			}
		}
	}
	if badOrder {
		t.Missing = append(t.Missing, p.Require+" must complete before "+p.Before)
	} else if count == 0 {
		t.Missing = append(t.Missing, p.Require)
	}
	if p.MaxExecutions != nil && int64(count) > *p.MaxExecutions {
		t.Missing = append(t.Missing, p.Require+" exceeded execution limit")
	}
}

func (t *Trace) checkExpected(want *Expected, start int64) {
	if want == nil {
		want = &Expected{}
	}
	if t.Incident != want.Incident {
		t.Missing = append(t.Missing, fmt.Sprintf("incident expected %q, got %q", want.Incident, t.Incident))
	}
	if want.Path != nil && !slices.Equal(t.Path, want.Path) {
		t.Missing = append(t.Missing, "unexpected path")
	}
	if want.Decisions != nil && !slices.Equal(t.Decisions, want.Decisions) {
		t.Missing = append(t.Missing, "unexpected decisions")
	}
	if want.Seconds != nil && (*want.Seconds < 0 || uint64(t.Now)-uint64(start) != uint64(*want.Seconds)) {
		t.Missing = append(t.Missing, "unexpected duration")
	}
	t.checkVariables("final", t.Variables, want.Variables)
}

func simulateAttempts(s *ir.Step, m Mock) (seconds int64, attempts int, incident bool, err error) {
	limit := 3
	if s.Retries != "" {
		n, parseErr := strconv.ParseUint(s.Retries, 10, 32)
		if parseErr != nil {
			return 0, 0, false, fmt.Errorf("%s: invalid retries", s.ID)
		}
		limit = max(1, int(n))
	}
	for _, failure := range m.Failures {
		attempts++
		if failure.Seconds < 0 || (failure.Kind != "error" && failure.Kind != "timeout") {
			return 0, 0, false, fmt.Errorf("%s: invalid mock failure", s.ID)
		}
		if seconds > math.MaxInt64-failure.Seconds {
			return 0, 0, false, fmt.Errorf("clock overflow")
		}
		seconds += failure.Seconds
		if attempts >= limit {
			return seconds, attempts, true, nil
		}
		backoff := int64(1) << min(attempts-1, 8)
		if seconds > math.MaxInt64-backoff {
			return 0, 0, false, fmt.Errorf("clock overflow")
		}
		seconds += backoff
	}
	if seconds > math.MaxInt64-m.Seconds {
		return 0, 0, false, fmt.Errorf("clock overflow")
	}
	return seconds + m.Seconds, attempts + 1, false, nil
}

type Metric struct {
	Covered, Total int
	Percent        float64
}
type Coverage struct{ Nodes, Routes, Decisions Metric }

func (m Program) coverage(cases []Result, after bool) Coverage {
	nodes, choices := map[string]bool{}, map[string]bool{}
	for _, c := range cases {
		t := c.Before
		if after {
			t = c.After
		}
		for _, id := range t.Path {
			nodes[id] = true
		}
		for id := range t.inner {
			nodes[id] = true
		}
		for _, id := range t.Decisions {
			choices[id] = true
		}
	}
	var cov Coverage
	add := func(v *Metric, hit bool) {
		v.Total++
		if hit {
			v.Covered++
		}
		v.Percent = math.Round(10000*float64(v.Covered)/float64(v.Total)) / 100
	}
	for _, m := range m.All() {
		for _, s := range m.plan.Steps {
			add(&cov.Nodes, nodes[s.ID])
			if isChoice(s.Kind) && len(m.routes[s.ID]) > 1 {
				for _, r := range m.routes[s.ID] {
					add(&cov.Routes, choices[r.ID])
				}
			}
			for _, r := range m.rules[s.ID] {
				add(&cov.Decisions, choices[r.ID])
			}
		}
	}
	return cov
}

type Difference struct {
	Step, Field   string
	Before, After any
}

func edges(routes []route) []ir.Edge {
	var edges []ir.Edge
	for _, r := range routes {
		e := r.Edge
		if e.Condition != nil {
			x := *e.Condition
			x.Line, x.Column = 0, 0
			e.Condition = &x
		}
		edges = append(edges, e)
	}
	return edges
}
func decisionRules(rules []ir.Rule) []ir.Rule {
	out := slices.Clone(rules)
	for i, r := range out {
		if r.When != nil {
			x := *r.When
			x.Line, x.Column = 0, 0
			out[i].When = &x
		}
	}
	return out
}

func inside(a, b Program) []Difference {
	// Every part also knows the others; the caller already goes through them.
	a.parts, b.parts = nil, nil
	return differences(a, b)
}

func differences(a, b Program) []Difference {
	var changes []Difference
	for _, s := range a.plan.Steps {
		n := b.nodes[s.ID]
		if n == nil {
			changes = append(changes, Difference{s.ID, "removed", s.Kind, nil})
			continue
		}
		compare := func(field string, x, y any) {
			if !reflect.DeepEqual(x, y) {
				changes = append(changes, Difference{s.ID, field, x, y})
			}
		}
		compare("routes", edges(a.routes[s.ID]), edges(b.routes[s.ID]))
		compare("inputs", s.Inputs, n.Inputs)
		compare("outputs", s.Outputs, n.Outputs)
		compare("results", s.Results, n.Results)
		compare("form", s.Form, n.Form)
		compare("kind", s.Kind, n.Kind)
		compare("worker", s.Worker, n.Worker)
		compare("assignee", s.Assignee, n.Assignee)
		compare("candidateGroups", s.CandidateGroups, n.CandidateGroups)
		compare("candidateUsers", s.CandidateUsers, n.CandidateUsers)
		compare("timerSeconds", s.Seconds, n.Seconds)
		compare("timerDate", s.At, n.At)
		compare("timerDuration", s.After, n.After)
		compare("schedule", s.Schedule, n.Schedule)
		compare("terminate", s.Terminate, n.Terminate)
		compare("error", s.Error, n.Error)
		compare("escalation", s.Escalation, n.Escalation)
		compare("signal", s.Signal, n.Signal)
		compare("compensate", s.Compensate, n.Compensate)
		compare("compensates", s.Compensates, n.Compensates)
		compare("undo", s.Undo, n.Undo)
		compare("part", s.Part, n.Part)
		compare("repeat", s.Repeat, n.Repeat)
		compare("multiInstance", s.MultiInstance, n.MultiInstance)
		compare("retries", s.Retries, n.Retries)
		compare("rules", decisionRules(s.Rules), decisionRules(n.Rules))
		compare("unique", s.Unique, n.Unique)
		compare("next", s.Next, n.Next)
		compare("default", s.Default, n.Default)
		compare("message", s.Message, n.Message)
		compare("correlation", s.Correlation, n.Correlation)
		compare("nonInterrupting", s.NonInterrupting, n.NonInterrupting)
		compare("attachedTo", s.AttachedTo, n.AttachedTo)
	}
	for _, s := range b.plan.Steps {
		if a.nodes[s.ID] == nil {
			changes = append(changes, Difference{s.ID, "added", nil, s.Kind})
		}
	}
	for _, id := range slices.Sorted(maps.Keys(a.parts)) {
		if part, ok := b.parts[id]; ok {
			changes = append(changes, inside(a.parts[id], part)...)
		}
	}
	return changes
}
