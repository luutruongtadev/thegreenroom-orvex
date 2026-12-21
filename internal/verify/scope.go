package verify

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/workflow"
)

// Variable describes whether a path can be read when a step starts.
//
//   - available: declared for the process or written on every path to the step.
//   - partial: written on some incoming paths only.
//   - later: written only by the step itself or a step after it.
//   - elsewhere: written only on a branch that never reaches the step, such as
//     a sibling parallel branch whose updates stay isolated until the join.
type Variable struct {
	Path, Type, Status string
	// Sources lists the writing step IDs, or "Process" for a declaration.
	Sources []string
}

// Scope resolves variable availability at a step from the same IR that
// Verify and Engine execute. It needs an acyclic graph but no valid routes,
// so a draft can be inspected while its conditions are still being written.
func Scope(src Source, types map[string]string, at string) ([]Variable, error) {
	g, err := workflow.ParseWith(strings.NewReader(src.Source), src.Format, src.Decisions, types)
	if err != nil {
		return nil, err
	}
	schema := maps.Clone(types)
	if schema == nil {
		schema = map[string]string{}
	}
	for k, t := range g.Variables {
		if schema[k] != "" && schema[k] != t {
			return nil, fmt.Errorf("conflicting declaration %s", k)
		}
		schema[k] = t
	}
	nodes := map[string]*ir.Step{}
	for i := range g.Nodes {
		nodes[g.Nodes[i].ID] = &g.Nodes[i]
	}
	if nodes[at] == nil {
		return nil, fmt.Errorf("unknown step %q", at)
	}
	preds, next := map[string][]string{}, map[string][]string{}
	for _, e := range g.Edges {
		if nodes[e.Source] == nil || nodes[e.Target] == nil {
			return nil, fmt.Errorf("%s: invalid references %q -> %q", e.ID, e.Source, e.Target)
		}
		preds[e.Target] = append(preds[e.Target], e.Source)
		next[e.Source] = append(next[e.Source], e.Target)
	}
	// Scope events see what was available when their scope was entered.
	entries := map[string]string{}
	for _, sc := range g.Scopes {
		entries[sc.ID] = sc.Entry
	}
	for _, n := range g.Nodes {
		if n.Kind == "startEvent" {
			entries[g.Process] = n.ID
		}
	}
	for id, s := range nodes {
		if !s.Event() {
			continue
		}
		from := s.AttachedTo
		if nodes[from] == nil {
			from = entries[from]
		}
		if nodes[from] != nil {
			preds[id] = append(preds[id], from)
			next[from] = append(next[from], id)
		}
	}
	order, waiting := []string{}, map[string]int{}
	for _, n := range g.Nodes {
		waiting[n.ID] = len(preds[n.ID])
		if waiting[n.ID] == 0 {
			order = append(order, n.ID)
		}
	}
	for i := 0; i < len(order); i++ {
		for _, id := range next[order[i]] {
			if waiting[id]--; waiting[id] == 0 {
				order = append(order, id)
			}
		}
	}
	if len(order) != len(nodes) {
		return nil, fmt.Errorf("variable scope requires an acyclic workflow")
	}
	type writers map[string][]string
	writes := map[string]map[string]string{}
	all := map[string]string{}
	for id, s := range nodes {
		writes[id] = written(s, schema)
		for k, t := range writes[id] {
			if all[k] == "" {
				all[k] = t
			}
		}
	}
	must, may, out := map[string]writers{}, map[string]writers{}, map[string][2]writers{}
	for _, id := range order {
		m, p := writers{}, writers{}
		join := nodes[id].Kind == "parallelGateway" && len(preds[id]) > 1
		if b := nodes[id]; b.Event() && nodes[b.AttachedTo] != nil && must[b.AttachedTo] != nil {
			// The interrupted task wrote nothing, so the timer path sees
			// only what was available when the task started.
			must[id], may[id] = maps.Clone(must[b.AttachedTo]), maps.Clone(may[b.AttachedTo])
			out[id] = [2]writers{must[id], may[id]}
			continue
		}
		for i, pred := range preds[id] {
			o := out[pred]
			for k, w := range o[1] {
				p[k] = merge(p[k], w)
			}
			for k, w := range o[0] {
				// Parallel joins wait for every branch, so each branch's writes
				// are guaranteed. Other merges keep only writes common to all paths.
				if join || i == 0 {
					m[k] = merge(m[k], w)
				} else if _, ok := m[k]; ok {
					m[k] = merge(m[k], w)
				}
			}
			if !join && i > 0 {
				for k := range m {
					if _, ok := o[0][k]; !ok {
						delete(m, k)
					}
				}
			}
		}
		must[id], may[id] = m, p
		om, op := maps.Clone(m), maps.Clone(p)
		for k := range writes[id] {
			om[k], op[k] = []string{id}, []string{id}
		}
		out[id] = [2]writers{om, op}
	}
	reach := map[string]bool{}
	for queue := []string{at}; len(queue) > 0; queue = queue[1:] {
		if !reach[queue[0]] {
			reach[queue[0]] = true
			queue = append(queue, next[queue[0]]...)
		}
	}
	paths := slices.Sorted(maps.Keys(schema))
	for k := range all {
		if schema[k] == "" {
			paths = append(paths, k)
		}
	}
	slices.Sort(paths)
	result := make([]Variable, 0, len(paths))
	for _, k := range paths {
		v := Variable{Path: k, Type: schema[k]}
		if v.Type == "" {
			v.Type = all[k]
		}
		var producers []string
		for _, id := range order {
			if _, ok := writes[id][k]; ok {
				producers = append(producers, id)
			}
		}
		switch {
		case must[at][k] != nil:
			v.Status, v.Sources = "available", must[at][k]
		case may[at][k] != nil:
			v.Status, v.Sources = "partial", may[at][k]
		case len(producers) == 0:
			v.Status, v.Sources = "available", []string{"Process"}
		default:
			v.Status, v.Sources = "elsewhere", producers
			for _, id := range producers {
				if reach[id] {
					v.Status = "later"
				}
			}
		}
		result = append(result, v)
	}
	return result, nil
}

func merge(a, b []string) []string {
	for _, x := range b {
		if !slices.Contains(a, x) {
			a = append(a, x)
		}
	}
	return a
}

// written mirrors Program.Output: explicit outputs write their targets and
// otherwise every declared result is copied to the same process variable.
func written(s *ir.Step, schema map[string]string) map[string]string {
	if mi := s.MultiInstance; mi != nil {
		if mi.OutputCollection == "" {
			return nil
		}
		return map[string]string{mi.OutputCollection: "array"}
	}
	results := s.Results
	if s.Form != nil {
		results = s.Form
	}
	out := map[string]string{}
	if s.Outputs != nil {
		for target, x := range s.Outputs {
			t := schema[target]
			if t == "" {
				t = results[source(x)]
			}
			out[target] = t
		}
		return out
	}
	maps.Copy(out, results)
	return out
}
