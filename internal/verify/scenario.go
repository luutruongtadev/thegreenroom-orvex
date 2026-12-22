package verify

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
)

type Nodes []string

func (n *Nodes) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*n = nil
		return nil
	}
	var ids []string
	if len(b) > 0 && b[0] == '"' {
		var id string
		if err := json.Unmarshal(b, &id); err != nil {
			return err
		}
		ids = []string{id}
	} else if err := json.Unmarshal(b, &ids); err != nil {
		return err
	}
	if len(ids) == 0 {
		return fmt.Errorf("expected a node id or nonempty list")
	}
	*n = ids
	return nil
}
func (n Nodes) MarshalJSON() ([]byte, error) {
	if len(n) == 1 {
		return json.Marshal(n[0])
	}
	return json.Marshal([]string(n))
}

type Declaration struct {
	Type    string
	Default any
}

func declarations(s Suite) (Suite, error) {
	s.Types = maps.Clone(s.Types)
	if s.Types == nil {
		s.Types = map[string]string{}
	}
	for k, d := range s.Variables {
		if d.Type == "" || s.Types[k] != "" && s.Types[k] != d.Type {
			return s, fmt.Errorf("invalid declaration %s", k)
		}
		s.Types[k] = d.Type
		if d.Default != nil {
			v, err := Normalize(d.Default)
			if err != nil || !matches(v, d.Type) {
				return s, fmt.Errorf("invalid default for %s: expected %s", k, d.Type)
			}
		}
	}
	return s, nil
}
func mergeInto(dst, src map[string]any) {
	for k, v := range src {
		if v == nil {
			delete(dst, k)
			continue
		}
		if obj, ok := v.(map[string]any); ok {
			sub, _ := dst[k].(map[string]any)
			sub = maps.Clone(sub)
			if sub == nil {
				sub = map[string]any{}
			}
			mergeInto(sub, obj)
			dst[k] = sub
		} else {
			dst[k] = v
		}
	}
}
func defaults(s Suite, c Case) (map[string]any, map[string]string) {
	raw := map[string]any{}
	origins := map[string]string{}
	for k, d := range s.Variables {
		if d.Default != nil {
			raw[k] = d.Default
			origins[k] = "default"
		}
	}
	mergeInto(raw, c.Variables)
	for k, v := range c.Variables {
		origins[k] = "override"
		if v == nil {
			origins[k] = "deleted"
		}
	}
	return raw, origins
}
func (m Program) nodeDefault(id string, mocks map[string]Mock) bool {
	_, ok := mocks[id]
	return ok && !m.hasMock(m.nodes[id].Worker)
}
func (m Program) hasMock(id string) bool { _, ok := m.scenario.Mocks[id]; return ok }
func (m Program) entry(id string) string {
	if sc := m.scopeMap[id]; sc.Entry != "" {
		return sc.Entry
	}
	return id
}
func (m Program) matches(ids Nodes, id string) bool {
	for _, x := range ids {
		if m.entry(x) == id {
			return true
		}
	}
	return false
}
func (m Program) starts() Nodes {
	if len(m.scenario.Start) > 0 {
		return m.scenario.Start
	}
	return Nodes{m.plan.Steps[0].ID}
}
func (m Program) place(t *Trace, c clock, b Branches, vars map[string]any, now int64, mocks map[string]Mock) error {
	for _, id := range m.scenario.Stop {
		if m.nodes[m.entry(id)] == nil {
			return fmt.Errorf("unknown stop node %q", id)
		}
	}
	if len(m.scenario.Start) > 1 {
		for i, a := range m.scenario.Start {
			for _, other := range m.scenario.Start[:i] {
				left, right := m.paths[m.entry(a)], m.paths[m.entry(other)]
				n := min(len(left), len(right))
				if slices.Equal(left[:n], right[:n]) {
					return fmt.Errorf("start nodes %q and %q require distinct parallel branches", a, other)
				}
			}
		}
	}
	for _, name := range m.starts() {
		id := m.entry(name)
		s := m.nodes[id]
		if s == nil {
			return fmt.Errorf("unknown start node %q", name)
		}
		if c.ready[id] != 0 {
			return fmt.Errorf("duplicate start %s", name)
		}
		c.ready[id] = max(1, len(m.joins[id]))
		c.clocks[id] = now
		for _, k := range m.paths[id] {
			b[k] = vars
		}
		for sc := s.Scope; sc != ""; sc = m.scopeMap[sc].Parent {
			if err := m.arm(sc, now, vars, mocks, c); err != nil {
				return err
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(m.joins)) {
		keys := m.joins[id]
		var absent []string
		for _, key := range keys {
			if _, ok := b[key]; !ok {
				absent = append(absent, key)
			}
		}
		if len(absent) > 0 && len(absent) < len(keys) {
			c.ready[id] += len(absent)
			t.Warnings = append(t.Warnings, fmt.Sprintf("%s: assuming branches %v already completed", id, absent))
		}
	}
	return nil
}
func (m Program) scenarioRun(ctx context.Context, vars map[string]any, mocks map[string]Mock) (Trace, error) {
	if len(mocks) > 0 {
		mocks = maps.Clone(mocks)
		for _, s := range m.plan.Steps {
			if v, ok := mocks[s.ID]; ok && s.Message != "" && (!m.hasMock(s.Message) || m.hasMock(s.ID)) {
				mocks[s.Message] = v
			}
		}
	}
	t, err := m.run(ctx, vars, m.scenario.Now, mocks)
	if err != nil {
		return t, err
	}
	t.States = map[string]string{}
	for id := range m.nodes {
		t.States[id] = "notReached"
	}
	for id := range m.scopeMap {
		t.States[id] = "notReached"
	}
	for _, part := range m.parts {
		for id := range part.nodes {
			t.States[id] = "notReached"
		}
		for id := range part.scopeMap {
			t.States[id] = "notReached"
		}
	}
	for id := range t.inner {
		t.States[id] = "executed"
	}
	// Only nodes downstream of an actual diverging choice can be skipped.
	var work []string
	for _, id := range t.Path {
		s := m.nodes[id]
		t.States[id] = "executed"
		for sc := s.Scope; sc != ""; sc = m.scopeMap[sc].Parent {
			t.States[sc] = "executed"
		}
		if isChoice(s.Kind) && len(s.Next) > 1 {
			work = append(work, s.Next...)
		}
	}
	for _, id := range t.Waiting {
		t.States[id] = "waiting"
	}
	for len(work) > 0 {
		id := work[0]
		work = work[1:]
		if t.States[id] != "notReached" || m.matches(m.scenario.Stop, id) {
			continue
		}
		t.States[id] = "skipped"
		for sc := m.nodes[id].Scope; sc != ""; sc = m.scopeMap[sc].Parent {
			if t.States[sc] == "notReached" {
				t.States[sc] = "skipped"
			}
		}
		work = append(work, m.nodes[id].Next...)
	}
	return t, nil
}
func isChoice(k string) bool {
	return k == "exclusiveGateway" || k == "inclusiveGateway" || k == "eventBasedGateway"
}
