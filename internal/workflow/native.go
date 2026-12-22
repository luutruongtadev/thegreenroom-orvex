// Package workflow routes supported file formats to the shared preview compiler.
package workflow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/bpmn"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/dmn"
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
	return parseSource(r, format, nil)
}
func parseSource(r io.Reader, format string, warnings *[]string) (*ir.Workflow, error) {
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
		if warnings != nil {
			return bpmn.ParseForVerify(r, warnings)
		}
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
	for _, n := range g.Nodes {
		if n.Compensate == "" {
			continue
		}
		k := slices.IndexFunc(g.Nodes, func(h ir.Step) bool { return h.ID == n.Compensate })
		if k < 0 {
			return nil, fmt.Errorf("spec.steps.%s: undo must name a step, got %q", n.ID, n.Compensate)
		}
		g.Nodes[k].ForCompensation = true
	}
	return g, nil
}

var kinds = map[string]string{"start": "startEvent", "end": "endEvent", "job": "serviceTask", "human": "userTask", "task": "task", "parallel": "parallelGateway", "timer": "timer", "choice": "exclusiveGateway", "inclusive": "inclusiveGateway", "message": "message", "event": "eventBasedGateway", "decision": "businessRuleTask", "call": "callActivity", "send": "throwSignal", "compensate": "compensate"}

func addStep(g *ir.Workflow, id string, n *yaml.Node, lang string) error {
	f, err := mapping(n, "step", "type", "name", "worker", "retries", "next", "when", "routes", "seconds", "inputs", "outputs", "results", "form", "assignee", "candidateGroups", "candidateUsers", "message", "correlation", "timeout", "rules", "actions", "budget", "process", "error", "catch", "forEach", "ai", "after", "until", "schedule", "signal", "terminate", "undo", "compensate", "of")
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
	if err := events(&step, f); err != nil {
		return err
	}
	if step.Kind == "message" && !step.Signal {
		if !isString(f["message"]) || !isString(f["correlation"]) {
			return fmt.Errorf("message and correlation required")
		}
		step.Message, step.Correlation = f["message"].Value, f["correlation"].Value
	} else if f["message"] != nil || f["correlation"] != nil {
		return fmt.Errorf("message and correlation require type message")
	}
	if step.Kind == "timer" {
		if err := timing(&step, f); err != nil {
			return err
		}
	} else if f["seconds"] != nil || f["after"] != nil || f["until"] != nil {
		return fmt.Errorf("seconds, after and until require type timer")
	}
	if name := f["name"]; name != nil {
		if !isString(name) {
			return fmt.Errorf("invalid name")
		}
		step.Name = name.Value
	}
	if v := f["ai"]; v != nil {
		if step.Kind != "serviceTask" || f["worker"] != nil {
			return fmt.Errorf("ai requires a job without a worker")
		}
		if step.AI, err = aiTask(v); err != nil {
			return err
		}
		step.Worker = ir.AIWorker
	}
	if step.Kind == "callActivity" {
		if !isString(f["process"]) {
			return fmt.Errorf("process required")
		}
		step.Worker = f["process"].Value
	} else if f["process"] != nil {
		return fmt.Errorf("process requires call")
	}
	if v := f["error"]; v != nil {
		if step.Kind != "endEvent" || !isString(v) {
			return fmt.Errorf("error is the code an end step throws")
		}
		step.Error = v.Value
	}
	if v := f["forEach"]; v != nil {
		if step.MultiInstance, err = forEach(v, lang); err != nil {
			return err
		}
	}
	if step.Kind == "serviceTask" {
		if step.AI == nil {
			if !isString(f["worker"]) {
				return fmt.Errorf("worker required")
			}
			step.Worker = f["worker"].Value
		}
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
	if v := f["actions"]; v != nil {
		if step.Kind != "serviceTask" || v.Kind != yaml.SequenceNode || len(v.Content) == 0 {
			return fmt.Errorf("actions require a job and a nonempty list")
		}
		for i, item := range v.Content {
			a, err := mapping(item, "action", "tool", "args", "when", "decision", "candidateGroups", "candidateUsers")
			if err != nil {
				return err
			}
			if !isString(a["tool"]) || !isString(a["decision"]) {
				return fmt.Errorf("action %d requires tool and decision", i)
			}
			rule := ir.ActionRule{Tool: a["tool"].Value, Decision: a["decision"].Value}
			if x := a["args"]; x != nil {
				if rule.Args, err = declarations(x); err != nil {
					return fmt.Errorf("action %d: %w", i, err)
				}
			}
			if x := a["when"]; x != nil {
				if !isString(x) {
					return fmt.Errorf("action %d: invalid when", i)
				}
				rule.When = &expression.Expression{Language: lang, Source: x.Value, Line: x.Line, Column: x.Column}
			}
			for key, dst := range map[string]*[]string{"candidateGroups": &rule.CandidateGroups, "candidateUsers": &rule.CandidateUsers} {
				x := a[key]
				if x == nil {
					continue
				}
				if x.Kind != yaml.SequenceNode || len(x.Content) == 0 {
					return fmt.Errorf("action %d: %s must be a nonempty list", i, key)
				}
				for _, c := range x.Content {
					if !isString(c) {
						return fmt.Errorf("action %d: invalid %s entry", i, key)
					}
					*dst = append(*dst, c.Value)
				}
			}
			step.Actions = append(step.Actions, rule)
		}
	}
	if v := f["budget"]; v != nil {
		b, err := budget(v)
		if err != nil {
			return err
		}
		step.Budget = b
	}
	g.Nodes = append(g.Nodes, step)
	// timeout becomes an interrupting boundary timer named <step>.timeout.
	if v := f["timeout"]; v != nil {
		if !step.Activity() {
			return fmt.Errorf("timeout requires job, human or call")
		}
		t, err := mapping(v, "timeout", "seconds", "after", "until", "next", "interrupting")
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
		b := id + ".timeout"
		timer := ir.Step{ID: b, Kind: "boundaryTimer", AttachedTo: id, NonInterrupting: !interrupting}
		if err := timing(&timer, t); err != nil {
			return fmt.Errorf("timeout: %w", err)
		}
		if !isString(t["next"]) {
			return fmt.Errorf("timeout requires next")
		}
		g.Nodes = append(g.Nodes, timer)
		g.Edges = append(g.Edges, ir.Edge{ID: b + ".next", Source: b, Target: t["next"].Value})
	}
	if v := f["catch"]; v != nil {
		if err := catches(g, step, v); err != nil {
			return err
		}
	}
	if routes := f["routes"]; routes != nil {
		inclusive := step.Kind == "inclusiveGateway"
		if step.Kind != "exclusiveGateway" && !inclusive || f["next"] != nil || f["when"] != nil || routes.Kind != yaml.SequenceNode || len(routes.Content) < 2 {
			return fmt.Errorf("choice and inclusive require at least two routes and no next/when")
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
			// The last route of a choice is its default. An inclusive
			// gateway takes every route whose condition holds; a last
			// route without one is taken when no other is.
			if i == len(routes.Content)-1 && (!inclusive || route["when"] == nil) {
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

// ParseWith parses a workflow and links the decisions it calls from the
// given DMN documents. types adds declarations made outside the workflow.
func ParseWith(r io.Reader, format string, decisions []string, types map[string]string) (*ir.Workflow, error) {
	return parseLinked(r, format, decisions, types, nil)
}

func ParseForVerify(r io.Reader, format string, decisions []string, types map[string]string, warnings *[]string) (*ir.Workflow, error) {
	return parseLinked(r, format, decisions, types, warnings)
}
func parseLinked(r io.Reader, format string, decisions []string, types map[string]string, warnings *[]string) (*ir.Workflow, error) {
	g, err := parseSource(r, format, warnings)
	if err != nil {
		return nil, err
	}
	return g, Link(g, decisions, types)
}

// Link replaces each called decision with its rule table. The decision's
// outputs become the step's results, written to the result variable: the
// value itself for one output, or an object with one field per output.
// Undeclared result variables are declared from the output types.
func Link(g *ir.Workflow, sources []string, types map[string]string) error {
	decisions := map[string]dmn.Decision{}
	for i, src := range sources {
		ds, err := dmn.Parse(strings.NewReader(src))
		if err != nil {
			return fmt.Errorf("decision file %d: %w", i+1, err)
		}
		for id, d := range ds {
			if _, ok := decisions[id]; ok {
				return fmt.Errorf("decision %q defined twice", id)
			}
			decisions[id] = d
		}
	}
	declare := func(name, kind string) error {
		if g.Variables == nil {
			g.Variables = map[string]string{}
		}
		if t := g.Variables[name]; t != "" && t != kind {
			return fmt.Errorf("result variable %s is declared %s, the decision returns %s", name, t, kind)
		}
		g.Variables[name] = kind
		return nil
	}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if n.Decision == "" {
			continue
		}
		d, ok := decisions[n.Decision]
		if !ok {
			return fmt.Errorf("%s: decision %q not found; add the DMN file that defines it", n.ID, n.Decision)
		}
		if n.Rules != nil || n.Results != nil || n.Outputs != nil || n.Inputs != nil {
			return fmt.Errorf("%s: a called decision defines its own rules and results", n.ID)
		}
		known := maps.Clone(types)
		if known == nil {
			known = map[string]string{}
		}
		maps.Copy(known, g.Variables)
		rules, err := d.Table(known)
		if err != nil {
			return fmt.Errorf("%s: %w", n.ID, err)
		}
		n.Rules, n.Unique = rules, d.Hit == "UNIQUE"
		n.Results, n.Outputs = map[string]string{}, map[string]string{}
		rv := n.ResultVariable
		for _, o := range d.Outputs {
			n.Results[o.Key()] = o.Type
			target := rv + "." + o.Key()
			if len(d.Outputs) == 1 {
				target = rv
			}
			n.Outputs[target] = o.Key()
			if err := declare(target, o.Type); err != nil {
				return fmt.Errorf("%s: %w", n.ID, err)
			}
		}
		if len(d.Outputs) > 1 {
			if err := declare(rv, "object"); err != nil {
				return fmt.Errorf("%s: %w", n.ID, err)
			}
		}
	}
	return nil
}

// budget reads {tokens, cost, toolCalls, seconds}. cost is in whole units
// of the account currency and may have decimals.
func budget(n *yaml.Node) (*ir.Budget, error) {
	m, err := mapping(n, "budget", "tokens", "cost", "toolCalls", "seconds")
	if err != nil {
		return nil, err
	}
	if len(m) == 0 {
		return nil, fmt.Errorf("budget needs at least one of tokens, cost, toolCalls, seconds")
	}
	whole := func(key string) (int64, error) {
		x := m[key]
		if x == nil {
			return 0, nil
		}
		v, err := strconv.ParseInt(x.Value, 10, 64)
		if err != nil || v <= 0 || x.Kind != yaml.ScalarNode {
			return 0, fmt.Errorf("budget %s must be a positive whole number", key)
		}
		return v, nil
	}
	b := &ir.Budget{}
	if b.Tokens, err = whole("tokens"); err != nil {
		return nil, err
	}
	if b.ToolCalls, err = whole("toolCalls"); err != nil {
		return nil, err
	}
	if b.Seconds, err = whole("seconds"); err != nil {
		return nil, err
	}
	if x := m["cost"]; x != nil {
		c, err := strconv.ParseFloat(x.Value, 64)
		if err != nil || x.Kind != yaml.ScalarNode || c <= 0 || c > 1e9 {
			return nil, fmt.Errorf("budget cost must be a positive number")
		}
		b.CostMicros = int64(math.Round(c * 1e6))
	}
	return b, nil
}
