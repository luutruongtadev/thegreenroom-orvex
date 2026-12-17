// Package workflow routes supported file formats to the shared preview compiler.
package workflow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/bpmn"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/expression"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
	"gopkg.in/yaml.v3"
)

// Compile parses a workflow and orders its steps. It checks structure only;
// engine.Definition.Check applies the deploy rules.
func Compile(r io.Reader, format string) (*ir.Plan, error) {
	g, err := Parse(r, format)
	if err != nil {
		return nil, err
	}
	return g.Topology()
}

func Parse(r io.Reader, format string) (*ir.Workflow, error) {
	switch strings.ToLower(format) {
	case ".yaml", ".yml", "application/yaml", "application/x-yaml", "text/yaml":
	case ".json", "application/json":
		data, err := io.ReadAll(r)
		if err != nil {
			return nil, err
		}
		if !json.Valid(data) {
			return nil, fmt.Errorf("invalid JSON")
		}
		r = bytes.NewReader(data)
	default:
		return bpmn.Parse(r)
	}
	return parseNative(r)
}

type fields map[string]*yaml.Node

func mapping(n *yaml.Node, path string, allowed ...string) (fields, error) {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: expected mapping", path)
	}
	f := fields{}
	for i := 0; i < len(n.Content); i += 2 {
		k := n.Content[i]
		if !isString(k) || (len(allowed) > 0 && !slices.Contains(allowed, k.Value)) {
			return nil, fmt.Errorf("%s line %d: invalid key %q", path, k.Line, k.Value)
		}
		if f[k.Value] != nil {
			return nil, fmt.Errorf("%s line %d: duplicate key %q", path, k.Line, k.Value)
		}
		f[k.Value] = n.Content[i+1]
	}
	return f, nil
}

func isString(n *yaml.Node) bool {
	return n != nil && n.Kind == yaml.ScalarNode && n.Tag == "!!str" && strings.TrimSpace(n.Value) != ""
}

func parseNative(r io.Reader) (*ir.Workflow, error) {
	d := yaml.NewDecoder(r)
	var doc yaml.Node
	if err := d.Decode(&doc); err != nil {
		return nil, err
	}
	if err := d.Decode(new(yaml.Node)); err != io.EOF {
		return nil, fmt.Errorf("expected one workflow document")
	}
	root, err := mapping(doc.Content[0], "workflow", "apiVersion", "kind", "metadata", "spec")
	if err != nil {
		return nil, err
	}
	if !isString(root["apiVersion"]) || root["apiVersion"].Value != "orvex/v1" {
		return nil, fmt.Errorf("apiVersion must be orvex/v1")
	}
	if !isString(root["kind"]) || root["kind"].Value != "Workflow" {
		return nil, fmt.Errorf("kind must be Workflow")
	}
	meta, err := mapping(root["metadata"], "metadata", "id")
	if err != nil {
		return nil, err
	}
	if !isString(meta["id"]) {
		return nil, fmt.Errorf("metadata.id required")
	}
	spec, err := mapping(root["spec"], "spec", "start", "steps", "expressionLanguage", "variables")
	if err != nil {
		return nil, err
	}
	lang := "cel"
	if l := spec["expressionLanguage"]; l != nil {
		if !isString(l) || (l.Value != "cel" && l.Value != "feel") {
			return nil, fmt.Errorf("spec.expressionLanguage must be cel or feel")
		}
		lang = l.Value
	}
	steps, err := mapping(spec["steps"], "spec.steps")
	if err != nil {
		return nil, err
	}
	if !isString(spec["start"]) || steps[spec["start"].Value] == nil {
		return nil, fmt.Errorf("spec.start must reference a step")
	}
	start := spec["start"].Value
	g := &ir.Workflow{Process: meta["id"].Value}
	if v := spec["variables"]; v != nil {
		if g.Variables, err = declarations(v); err != nil {
			return nil, err
		}
	}
	for i := 0; i < len(spec["steps"].Content); i += 2 {
		id := spec["steps"].Content[i].Value
		if err := addStep(g, id, steps[id], lang); err != nil {
			return nil, fmt.Errorf("spec.steps.%s: %w", id, err)
		}
		step := g.Nodes[len(g.Nodes)-1]
		if step.Kind == "startEvent" && id != start {
			return nil, fmt.Errorf("spec.start must reference %q", id)
		}
		if id == start && step.Kind != "startEvent" {
			if steps["__start"] != nil {
				return nil, fmt.Errorf("__start reserved for implicit start")
			}
			g.Nodes = append(g.Nodes, ir.Step{ID: "__start", Kind: "startEvent"})
			g.Edges = append(g.Edges, ir.Edge{ID: "__start.next", Source: "__start", Target: id})
		}
	}
	return g, nil
}

var kinds = map[string]string{"start": "startEvent", "end": "endEvent", "job": "serviceTask", "human": "userTask", "task": "task", "parallel": "parallelGateway", "timer": "timer", "choice": "exclusiveGateway", "message": "message", "event": "eventBasedGateway", "decision": "businessRuleTask"}

func addStep(g *ir.Workflow, id string, n *yaml.Node, lang string) error {
	f, err := mapping(n, "step", "type", "name", "worker", "retries", "next", "when", "routes", "seconds", "inputs", "outputs", "results", "form", "assignee", "candidateGroups", "candidateUsers", "message", "correlation", "timeout", "rules")
	if err != nil {
		return err
	}
	if !isString(f["type"]) || kinds[f["type"].Value] == "" {
		return fmt.Errorf("missing or unsupported type")
	}
	step := ir.Step{ID: id, Kind: kinds[f["type"].Value]}
	for key, dst := range map[string]*map[string]string{"inputs": &step.Inputs, "outputs": &step.Outputs, "results": &step.Results, "form": &step.Form} {
		if v := f[key]; v != nil {
			if *dst, err = declarations(v); err != nil {
				return err
			}
		}
	}
	if v := f["assignee"]; v != nil {
		if !isString(v) {
			return fmt.Errorf("invalid assignee")
		}
		step.Assignee = v.Value
	}
	for key, dst := range map[string]*[]string{"candidateGroups": &step.CandidateGroups, "candidateUsers": &step.CandidateUsers} {
		v := f[key]
		if v == nil {
			continue
		}
		if v.Kind != yaml.SequenceNode || len(v.Content) == 0 {
			return fmt.Errorf("%s must be a nonempty list", key)
		}
		for _, item := range v.Content {
			if !isString(item) {
				return fmt.Errorf("invalid %s entry", key)
			}
			*dst = append(*dst, item.Value)
		}
	}
	if step.Kind == "message" {
		if !isString(f["message"]) || !isString(f["correlation"]) {
			return fmt.Errorf("message and correlation required")
		}
		step.Message, step.Correlation = f["message"].Value, f["correlation"].Value
	} else if f["message"] != nil || f["correlation"] != nil {
		return fmt.Errorf("message and correlation require type message")
	}
	if v := f["seconds"]; v != nil || step.Kind == "timer" {
		if step.Kind != "timer" || v == nil || v.Tag != "!!int" {
			return fmt.Errorf("seconds required only for timer")
		}
		step.Seconds, err = strconv.ParseInt(v.Value, 10, 32)
		if err != nil || step.Seconds <= 0 {
			return fmt.Errorf("expected positive timer seconds")
		}
	}
	if name := f["name"]; name != nil {
		if !isString(name) {
			return fmt.Errorf("invalid name")
		}
		step.Name = name.Value
	}
	if step.Kind == "serviceTask" {
		if !isString(f["worker"]) {
			return fmt.Errorf("worker required")
		}
		step.Worker = f["worker"].Value
		if v := f["retries"]; v != nil {
			if _, err := strconv.ParseUint(v.Value, 10, 32); err != nil || v.Tag != "!!int" {
				return fmt.Errorf("invalid retries")
			}
			step.Retries = v.Value
		}
	} else if f["worker"] != nil || f["retries"] != nil {
		return fmt.Errorf("worker and retries require job")
	}
	if v := f["rules"]; v != nil || step.Kind == "businessRuleTask" {
		if step.Kind != "businessRuleTask" || v == nil || v.Kind != yaml.SequenceNode || len(v.Content) == 0 {
			return fmt.Errorf("decision requires a nonempty rules list")
		}
		for i, item := range v.Content {
			r, err := mapping(item, "rule", "when", "then")
			if err != nil {
				return err
			}
			rule := ir.Rule{}
			if r["then"] == nil || r["then"].Kind != yaml.MappingNode {
				return fmt.Errorf("rule %d requires then", i)
			}
			if err := r["then"].Decode(&rule.Then); err != nil {
				return fmt.Errorf("rule %d: %w", i, err)
			}
			if x := r["when"]; x != nil {
				if !isString(x) {
					return fmt.Errorf("rule %d: invalid when", i)
				}
				rule.When = &expression.Expression{Language: lang, Source: x.Value, Line: x.Line, Column: x.Column}
			}
			step.Rules = append(step.Rules, rule)
		}
	}
	g.Nodes = append(g.Nodes, step)
	// timeout becomes an interrupting boundary timer named <step>.timeout.
	if v := f["timeout"]; v != nil {
		if step.Kind != "serviceTask" && step.Kind != "userTask" {
			return fmt.Errorf("timeout requires job or human")
		}
		t, err := mapping(v, "timeout", "seconds", "next", "interrupting")
		if err != nil {
			return err
		}
		interrupting := true
		if x := t["interrupting"]; x != nil {
			if x.Tag != "!!bool" {
				return fmt.Errorf("timeout interrupting must be a boolean")
			}
			interrupting = strings.EqualFold(x.Value, "true")
		}
		var seconds int64
		if n := t["seconds"]; n != nil && n.Tag == "!!int" {
			seconds, _ = strconv.ParseInt(n.Value, 10, 32)
		}
		if seconds <= 0 || !isString(t["next"]) {
			return fmt.Errorf("timeout requires positive seconds and next")
		}
		b := id + ".timeout"
		g.Nodes = append(g.Nodes, ir.Step{ID: b, Kind: "boundaryTimer", AttachedTo: id, Seconds: seconds, NonInterrupting: !interrupting})
		g.Edges = append(g.Edges, ir.Edge{ID: b + ".next", Source: b, Target: t["next"].Value})
	}
	if routes := f["routes"]; routes != nil {
		if step.Kind != "exclusiveGateway" || f["next"] != nil || f["when"] != nil || routes.Kind != yaml.SequenceNode || len(routes.Content) < 2 {
			return fmt.Errorf("choice requires at least two routes and no next/when")
		}
		for i, item := range routes.Content {
			route, err := mapping(item, "route", "when", "next")
			if err != nil {
				return err
			}
			if !isString(route["next"]) {
				return fmt.Errorf("route %d requires next", i)
			}
			e := ir.Edge{ID: fmt.Sprintf("%s.routes[%d]", id, i), Source: id, Target: route["next"].Value}
			if i == len(routes.Content)-1 {
				if route["when"] != nil {
					return fmt.Errorf("last route must be unconditional")
				}
				g.Nodes[len(g.Nodes)-1].Default = e.ID
			} else {
				x := route["when"]
				if !isString(x) {
					return fmt.Errorf("route %d requires when", i)
				}
				e.Condition = &expression.Expression{Language: lang, Source: x.Value, Line: x.Line, Column: x.Column}
			}
			g.Edges = append(g.Edges, e)
		}
		return nil
	}
	next := f["next"]
	if step.Kind == "endEvent" && (next != nil || f["when"] != nil) {
		return fmt.Errorf("end cannot have outgoing flow")
	}
	if next == nil {
		return nil
	}
	targets := []*yaml.Node{next}
	if next.Kind == yaml.SequenceNode {
		if step.Kind != "parallelGateway" && step.Kind != "eventBasedGateway" || len(next.Content) == 0 {
			return fmt.Errorf("expected one next step, or a list for parallel and event")
		}
		targets = next.Content
	}
	for i, t := range targets {
		if !isString(t) {
			return fmt.Errorf("invalid next step")
		}
		e := ir.Edge{ID: fmt.Sprintf("%s.next[%d]", id, i), Source: id, Target: t.Value}
		if x := f["when"]; x != nil {
			if !isString(x) {
				return fmt.Errorf("invalid condition")
			}
			e.Condition = &expression.Expression{Language: lang, Source: x.Value, Line: x.Line, Column: x.Column}
		}
		g.Edges = append(g.Edges, e)
	}
	return nil
}

func declarations(n *yaml.Node) (map[string]string, error) {
	fields, err := mapping(n, "declarations")
	if err != nil {
		return nil, err
	}
	if len(fields) == 0 {
		return nil, fmt.Errorf("empty declarations")
	}
	out := map[string]string{}
	for k, v := range fields {
		if !isString(v) {
			return nil, fmt.Errorf("expected nonempty string for %s", k)
		}
		out[k] = v.Value
	}
	return out, nil
}
