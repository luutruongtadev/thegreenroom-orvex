package verify

import (
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
)

type CaseDetail struct {
	ID        string            `json:"id"`
	Start     Nodes             `json:"start,omitempty"`
	Stop      Nodes             `json:"stop,omitempty"`
	Variables map[string]any    `json:"variablesUsed"`
	Origins   map[string]string `json:"origins"`
	Asserts   []Assertion       `json:"asserts"`
	Warnings  []string          `json:"warnings,omitempty"`
}
type Element struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Type      string `json:"type"`
	Source    string `json:"source,omitempty"`
	Target    string `json:"target,omitempty"`
	Condition string `json:"condition,omitempty"`
	Path      string `json:"path"`
	Previous  string `json:"previous,omitempty"`
	Removed   bool   `json:"removed,omitempty"`
}
type Measure struct {
	Covered   int                 `json:"covered"`
	Total     int                 `json:"total"`
	Percent   float64             `json:"percent"`
	Uncovered []Element           `json:"uncovered"`
	CoveredBy map[string][]string `json:"coveredBy"`
}

func emptyMeasure() Measure { return Measure{Uncovered: []Element{}, CoveredBy: map[string][]string{}} }

type Metrics struct {
	Node    Measure  `json:"node"`
	Flow    Measure  `json:"flow"`
	Branch  Measure  `json:"branch"`
	Event   Measure  `json:"event"`
	Rule    Measure  `json:"rule"`
	Changed Measure  `json:"changed"`
	Before  *Metrics `json:"before,omitempty"`
}

func ruleName(s *ir.Step, i int) string {
	if id := s.Rules[i].ID; id != "" {
		return id
	}
	return fmt.Sprintf("%s.rules[%d]", s.ID, i)
}
func (m Program) path(scope, id string) string {
	for scope != "" {
		sc := m.scopeMap[scope]
		if !sc.Task {
			id = scope + "/" + id
		}
		scope = sc.Parent
	}
	return id
}

type item struct {
	Element
	signature any
	traceID   string
	aliases   []string
}

func (m Program) inventory() map[string]item {
	out := map[string]item{}
	add := func(e Element, sig any, key string) {
		if e.Name == "" {
			e.Name = e.ID
		}
		if e.Path == "" {
			e.Path = e.ID
		}
		k := e.Kind + ":" + e.ID
		if old, ok := out[k]; ok && e.Kind == "rule" {
			old.aliases = append(old.aliases, key)
			out[k] = old
			return
		}
		out[k] = item{Element: e, signature: sig, traceID: key}
	}
	for _, sc := range m.plan.Scopes {
		if !sc.Task {
			add(Element{ID: sc.ID, Kind: "node", Type: "subProcess", Path: m.path(sc.Parent, sc.ID)}, sc, sc.ID)
		}
	}
	for id, part := range m.parts {
		part.parts = nil
		for k, v := range part.inventory() {
			v.Path = id + "/" + v.Path
			out[k] = v
		}
	}
	incoming := map[string]route{}
	for _, s := range m.plan.Steps {
		for _, r := range m.routes[s.ID] {
			if r.ID == s.ID+".done" && (m.scopeMap[s.Scope].Event || m.closes[r.Target] != "") {
				continue
			}
			incoming[r.Target] = r
			e := Element{ID: r.ID, Name: r.Name, Kind: "flow", Type: "sequenceFlow", Source: s.ID, Target: r.Target, Path: m.path(s.Scope, r.ID)}
			if r.Condition != nil {
				e.Condition = r.Condition.Source
			} else if s.Default == r.ID {
				e.Condition = "default"
			}
			edge := edges([]route{r})[0]
			edge.Name = ""
			add(e, []any{edge, s.Default == r.ID}, r.ID)
			if isChoice(s.Kind) && len(m.routes[s.ID]) > 1 {
				e.Kind = "branch"
				add(e, nil, r.ID)
			}
		}
	}
	for _, s := range m.plan.Steps {
		e := Element{ID: s.ID, Name: s.Name, Kind: "node", Type: s.Kind, Path: m.path(s.Scope, s.ID)}
		if r, ok := incoming[s.ID]; ok {
			e.Source = r.Source
			if r.Condition != nil {
				e.Condition = r.Condition.Source
			}
		}
		if sc := m.scopeMap[s.Scope]; sc.Entry == s.ID && !sc.Task {
			e.Type = "startEvent"
		} else if sc.Exit == s.ID {
			e.Type = "endEvent"
		}
		if s.Part {
			e.Type = "subProcess"
		}
		if s.Event() {
			e.Source = strings.TrimSuffix(s.AttachedTo, ":boundary")
			e.Condition = s.Message + caught(s)
			if s.Kind == "boundaryTimer" {
				e.Condition = s.At + s.After
				if s.Seconds > 0 {
					e.Condition = fmt.Sprintf("PT%dS", s.Seconds)
				}
			}
		}
		sig := *s
		sig.Rules = nil
		sig.Next = nil
		sig.Default = ""
		sig.Name = ""
		add(e, sig, s.ID)
		if s.Event() {
			e.Kind = "event"
			add(e, nil, s.ID)
		}
		for i, r := range decisionRules(s.Rules) {
			id := ruleName(s, i)
			if s.Decision != "" {
				id = s.Decision + "#" + id
			}
			rule := Element{ID: id, Name: ruleName(s, i), Kind: "rule", Type: "decisionRule", Source: s.ID, Path: m.path(s.Scope, id)}
			if r.When != nil {
				rule.Condition = r.When.Source
			}
			add(rule, []any{i, r}, m.rules[s.ID][i].ID)
		}
	}
	return out
}
func changes(a, b map[string]item) []Element {
	var changed []Element
	for k, v := range b {
		if v.Kind == "branch" || v.Kind == "event" {
			continue
		}
		old, exists := a[k]
		if !exists || !reflect.DeepEqual(old.signature, v.signature) {
			v.Previous = old.Condition
			changed = append(changed, v.Element)
		}
	}
	for k, v := range a {
		if _, ok := b[k]; !ok && v.Kind != "branch" && v.Kind != "event" {
			v.Removed = true
			changed = append(changed, v.Element)
		}
	}
	slices.SortFunc(changed, func(a, b Element) int { return strings.Compare(a.Kind+a.ID, b.Kind+b.ID) })
	return changed
}
func (v *Measure) add(e Element, hits []string) {
	if v.CoveredBy == nil {
		v.CoveredBy = map[string][]string{}
	}
	if hits == nil {
		hits = []string{}
	}
	v.CoveredBy[e.ID] = hits
	v.Total++
	if len(hits) > 0 {
		v.Covered++
	} else {
		v.Uncovered = append(v.Uncovered, e)
	}
	v.Percent = math.Round(float64(v.Covered)*1000/float64(v.Total)) / 10
}
func (m Metrics) metric(k string) Measure {
	switch k {
	case "flow":
		return m.Flow
	case "rule":
		return m.Rule
	case "branch":
		return m.Branch
	case "event":
		return m.Event
	}
	return m.Node
}
func collect(inv map[string]item, cases []Result, before bool) Metrics {
	hits := map[string][]string{}
	for _, c := range cases {
		t := c.After
		if before {
			t = c.Before
		}
		mark := func(id string) {
			v := hits[id]
			if len(v) == 0 || v[len(v)-1] != c.ID {
				hits[id] = append(v, c.ID)
			}
		}
		for id, state := range t.States {
			if state == "executed" {
				mark(id)
			}
		}
		for _, id := range t.Flows {
			mark(id)
		}
		for _, id := range t.Decisions {
			mark(id)
		}
	}
	m := Metrics{Node: emptyMeasure(), Flow: emptyMeasure(), Branch: emptyMeasure(), Event: emptyMeasure(), Rule: emptyMeasure(), Changed: emptyMeasure()}
	dest := map[string]*Measure{"node": &m.Node, "event": &m.Event, "rule": &m.Rule, "flow": &m.Flow, "branch": &m.Branch}
	for _, key := range slices.Sorted(maps.Keys(inv)) {
		v := inv[key]
		all := hits[v.traceID]
		if len(v.aliases) > 0 {
			all = slices.Clone(all)
			for _, alias := range v.aliases {
				all = append(all, hits[alias]...)
			}
			slices.Sort(all)
			all = slices.Compact(all)
		}
		dest[v.Kind].add(v.Element, all)
	}
	return m
}
func (r *Report) measure(a, b Program) {
	old, next := a.inventory(), b.inventory()
	prev := collect(old, r.Cases, true)
	m := collect(next, r.Cases, false)
	m.Before = &prev
	for _, e := range changes(old, next) {
		src := m
		if e.Removed {
			src = prev
		}
		m.Changed.add(e, src.metric(e.Kind).CoveredBy[e.ID])
	}
	r.impact(a, b, old, next)
	r.Metrics = m
	r.ChangedCoverage = m.Changed
	for _, c := range r.Cases {
		if c.Asserts == nil {
			c.Asserts = []Assertion{}
		}
		r.CaseDetails = append(r.CaseDetails, CaseDetail{c.ID, c.Start, c.Stop, c.VariablesUsed, c.Origins, c.Asserts, c.After.Warnings})
	}
	var stats, missing []string
	for _, k := range []string{"branch", "node", "flow", "event", "rule", "changed"} {
		v := m.metric(k)
		if k == "changed" {
			v = m.Changed
		}
		stats = append(stats, fmt.Sprintf("%s %d/%d (%.1f%%)", strings.ToUpper(k[:1])+k[1:], v.Covered, v.Total, v.Percent))
		for _, e := range v.Uncovered {
			missing = append(missing, fmt.Sprintf("%s %s → %s (%s)", k, e.Source, e.Path, e.Condition))
		}
	}
	r.Summary = strings.Join(stats, " · ")
	if len(missing) > 0 {
		r.Summary += "\nUncovered:\n" + strings.Join(missing, "\n")
	}
}
