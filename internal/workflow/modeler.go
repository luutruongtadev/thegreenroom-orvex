package workflow

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
)

// Native projects the executable subset only. BPMN layout and extensions
// remain in the original XML held by the authoring workspace.
func Native(g *ir.Workflow) (map[string]any, error) {
	p, err := g.Topology()
	if err != nil {
		return nil, err
	}
	if len(g.Parts) > 0 {
		return nil, fmt.Errorf("repeated subprocesses can only be edited as BPMN")
	}
	steps := map[string]any{}
	spec := map[string]any{"start": p.Steps[0].ID, "steps": steps}
	if g.Variables != nil {
		spec["variables"] = g.Variables
	}
	outgoing := map[string][]ir.Edge{}
	for _, edge := range g.Edges {
		outgoing[edge.Source] = append(outgoing[edge.Source], edge)
	}
	byID := map[string]*ir.Step{}
	for _, n := range p.Steps {
		byID[n.ID] = n
	}
	// Boundary events of a task beyond its first timer hang on a scope
	// around it. YAML writes errors as catch, and the timer of a repeated
	// task as its timeout.
	catches, timeouts := map[string][]map[string]any{}, map[string]*ir.Step{}
	owner := map[string]string{}
	for _, sc := range p.Scopes {
		if sc.Task {
			owner[sc.ID] = sc.Entry
		}
	}
	for _, n := range p.Steps {
		task := owner[n.AttachedTo]
		if task == "" || len(outgoing[n.ID]) != 1 {
			continue
		}
		next := outgoing[n.ID][0].Target
		if n.Kind == "boundaryTimer" && n.Repeat == 0 && byID[task].Boundary == "" && timeouts[task] == nil {
			timeouts[task] = n
		}
		if n.Kind == "boundaryError" {
			row := map[string]any{"next": next}
			if n.Error != "" {
				row["error"] = n.Error
			}
			if n.Outputs != nil {
				row["outputs"] = n.Outputs
			}
			if n.Results != nil {
				row["results"] = n.Results
			}
			catches[task] = append(catches[task], row)
		}
	}
	for _, n := range p.Steps {
		if task := owner[n.AttachedTo]; task != "" && (n.Kind == "boundaryError" || timeouts[task] == n) {
			continue
		}
		// YAML has no subprocesses: their events and called decisions stay
		// in BPMN.
		if n.Event() && byID[n.AttachedTo] == nil {
			return nil, fmt.Errorf("%s: subprocess and event subprocess events can only be edited as BPMN", n.ID)
		}
		if n.Decision != "" {
			return nil, fmt.Errorf("%s: called DMN decisions can only be edited as BPMN", n.ID)
		}
		// Boundary timers fold into the task's timeout field.
		if n.Kind == "boundaryTimer" {
			continue
		}
		var kind string
		for k, v := range kinds {
			if n.Kind == v {
				kind = k
			}
		}
		if kind == "" {
			return nil, fmt.Errorf("%s: unsupported type", n.ID)
		}
		step := map[string]any{"type": kind}
		steps[n.ID] = step
		for key, v := range map[string]map[string]string{"inputs": n.Inputs, "outputs": n.Outputs, "results": n.Results, "form": n.Form} {
			if v != nil {
				step[key] = v
			}
		}
		if n.Assignee != "" {
			step["assignee"] = n.Assignee
		}
		if n.CandidateGroups != nil {
			step["candidateGroups"] = n.CandidateGroups
		}
		if n.CandidateUsers != nil {
			step["candidateUsers"] = n.CandidateUsers
		}
		b := byID[n.Boundary]
		if b == nil {
			b = timeouts[n.ID]
		}
		if rows := catches[n.ID]; rows != nil {
			step["catch"] = rows
		}
		if n.Kind == "endEvent" && n.Error != "" {
			step["error"] = n.Error
		}
		if n.AI != nil {
			step["ai"] = n.AI
		}
		if m := n.MultiInstance; m != nil {
			row := map[string]any{"sequential": m.Sequential}
			if m.Collection != "" {
				row["in"] = m.Collection
			} else {
				row["count"] = m.Cardinality
			}
			if m.Item != "" {
				row["as"] = m.Item
			}
			if m.OutputCollection != "" {
				row["collect"] = map[string]string{"into": m.OutputCollection, "from": m.OutputElement}
			}
			if x := m.Until; x != nil {
				lang := strings.ToLower(x.Language)
				if (lang != "cel" && lang != "feel") || (spec["expressionLanguage"] != nil && spec["expressionLanguage"] != lang) {
					return nil, fmt.Errorf("%s: choose a single supported expression language", n.ID)
				}
				spec["expressionLanguage"] = lang
				row["until"] = x.Source
			}
			if !m.Zeebe {
				return nil, fmt.Errorf("%s: Camunda 7 loop bindings can only be edited as BPMN", n.ID)
			}
			step["forEach"] = row
		}
		if n.PropagateChild {
			return nil, fmt.Errorf("%s: propagating every variable of a called process can only be edited as BPMN", n.ID)
		}
		if kind == "call" {
			step["process"] = n.Worker
		}
		if b != nil {
			if len(outgoing[b.ID]) != 1 {
				return nil, fmt.Errorf("%s: boundary timer needs one outgoing flow", b.ID)
			}
			timeout := map[string]any{"next": outgoing[b.ID][0].Target}
			when(timeout, b)
			if b.NonInterrupting {
				timeout["interrupting"] = false
			}
			step["timeout"] = timeout
		}
		if n.Signal {
			step["signal"] = n.Message
		} else if kind == "message" {
			step["message"], step["correlation"] = n.Message, n.Correlation
		}
		if n.Kind == "throwEscalation" || n.Escalation != "" {
			return nil, fmt.Errorf("%s: escalations can only be edited as BPMN", n.ID)
		}
		if n.Schedule != "" {
			step["schedule"] = n.Schedule
		}
		if n.Terminate {
			step["terminate"] = true
		}
		if n.Compensate != "" {
			step["undo"] = n.Compensate
		}
		if n.Kind == "compensate" && n.Undo != "" {
			step["of"] = n.Undo
		}
		if n.Compensates {
			step["compensate"] = true
			if n.Undo != "" {
				step["compensate"] = n.Undo
			}
		}
		if kind == "decision" {
			var rules []map[string]any
			for _, r := range n.Rules {
				row := map[string]any{"then": r.Then}
				if x := r.When; x != nil {
					lang := strings.ToLower(x.Language)
					if (lang != "cel" && lang != "feel") || (spec["expressionLanguage"] != nil && spec["expressionLanguage"] != lang) {
						return nil, fmt.Errorf("%s: choose a single supported expression language", n.ID)
					}
					spec["expressionLanguage"] = lang
					row["when"] = x.Source
				}
				rules = append(rules, row)
			}
			step["rules"] = rules
		}
		if n.Name != "" {
			step["name"] = n.Name
		}
		if kind == "timer" {
			when(step, n)
		}
		if kind == "job" {
			if n.Worker == "" {
				return nil, fmt.Errorf("%s: missing worker", n.ID)
			}
			if n.AI == nil {
				step["worker"] = n.Worker
			}
			if n.Retries != "" {
				value, err := strconv.ParseUint(n.Retries, 10, 32)
				if err != nil {
					return nil, fmt.Errorf("%s: invalid retries", n.ID)
				}
				step["retries"] = value
			}
		}
		if (kind == "choice" || kind == "inclusive") && len(n.Next) > 1 {
			var routes []map[string]string
			var fallback string
			for _, edge := range outgoing[n.ID] {
				x := edge.Condition
				if edge.ID == n.Default && x == nil {
					fallback = edge.Target
					continue
				}
				if edge.ID == n.Default || x == nil {
					return nil, fmt.Errorf("%s: invalid route", edge.ID)
				}
				lang := strings.ToLower(x.Language)
				if (lang != "cel" && lang != "feel") || (spec["expressionLanguage"] != nil && spec["expressionLanguage"] != lang) {
					return nil, fmt.Errorf("%s: choose a single supported expression language", edge.ID)
				}
				spec["expressionLanguage"] = lang
				routes = append(routes, map[string]string{"next": edge.Target, "when": x.Source})
			}
			if fallback == "" && kind == "choice" {
				return nil, fmt.Errorf("%s: default flow required", n.ID)
			}
			if fallback != "" {
				routes = append(routes, map[string]string{"next": fallback})
			}
			step["routes"] = routes
			continue
		}
		for _, e := range outgoing[n.ID] {
			if e.Condition != nil {
				return nil, fmt.Errorf("%s: unexpected condition", e.ID)
			}
		}
		if len(n.Next) == 1 {
			step["next"] = n.Next[0]
		} else if len(n.Next) > 1 {
			step["next"] = n.Next
		}
	}
	return map[string]any{"apiVersion": "orvex/v1", "kind": "Workflow", "metadata": map[string]string{"id": g.Process}, "spec": spec}, nil
}

// when writes how long a timer waits, or until when.
func when(out map[string]any, s *ir.Step) {
	switch {
	case s.At != "":
		out["until"] = s.At
	case s.After != "":
		out["after"] = s.After
	default:
		out["seconds"] = s.Seconds
	}
}
