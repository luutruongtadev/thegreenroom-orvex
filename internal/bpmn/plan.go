// Package bpmn compiles a deliberately narrow BPMN profile for offline previews.
package bpmn

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/expression"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
)

const (
	model    = "http://www.omg.org/spec/BPMN/20100524/MODEL"
	zeebe    = "http://camunda.org/schema/zeebe/1.0"
	camunda  = "http://camunda.org/schema/1.0/bpmn"
	flowable = "http://flowable.org/bpmn"
)

var ErrNoExecutable = errors.New("no executable process")

func attr(tag xml.StartElement, ns, key string) string {
	for _, a := range tag.Attr {
		if a.Name.Space == ns && a.Name.Local == key {
			return strings.TrimSpace(a.Value)
		}
	}
	return ""
}

func newStep(t xml.StartElement, id string, warnings *[]string) (*ir.Step, error) {
	key := t.Name.Local
	current := &ir.Step{ID: id, Kind: key, Name: attr(t, "", "name")}
	if key == "intermediateCatchEvent" {
		current.Kind = "timer"
	}
	if key == "boundaryEvent" {
		current.Kind = "boundaryTimer"
		current.AttachedTo = attr(t, "", "attachedToRef")
		current.NonInterrupting = attr(t, "", "cancelActivity") == "false"
	}
	if key == "exclusiveGateway" || key == "inclusiveGateway" {
		current.Default = attr(t, "", "default")
	}
	if key == "callActivity" {
		current.Worker = attr(t, "", "calledElement")
	}
	for _, a := range t.Attr {
		ns := a.Name.Space
		if ns != camunda && ns != flowable {
			continue
		}
		if key == "callActivity" && ns == camunda && a.Name.Local == "calledElementBinding" && a.Value == "latest" {
			continue
		}
		field, value := a.Name.Local, strings.TrimSpace(a.Value)
		if ns == camunda && key == "userTask" && (field == "assignee" || field == "candidateGroups" || field == "candidateUsers") {
			if field == "assignee" && strings.HasPrefix(value, "${") && strings.HasSuffix(value, "}") {
				current.Assignee = value
				continue
			}
			if value == "" || strings.ContainsAny(value, "{}=") {
				return nil, fmt.Errorf("%s: unsupported dynamic or empty %s", id, field)
			}
			switch field {
			case "assignee":
				current.Assignee = value
			case "candidateGroups":
				current.CandidateGroups = list(value)
			case "candidateUsers":
				current.CandidateUsers = list(value)
			}
			if field != "assignee" && len(list(value)) == 0 {
				return nil, fmt.Errorf("%s: empty %s", id, field)
			}
			continue
		}
		if warnings != nil && ns == camunda {
			if (key == "startEvent" || key == "userTask") && field == "formKey" && value != "" && !strings.ContainsAny(value, "{}") {
				*warnings = append(*warnings, id+": static camunda:formKey ignored, supply form values in the suite")
				continue
			}
			if key == "serviceTask" && (field == "class" || field == "delegateExpression") && value != "" {
				if current.Worker != "" || attr(t, camunda, "type") != "" || attr(t, flowable, "type") != "" {
					return nil, fmt.Errorf("%s: conflicting Java and worker bindings", id)
				}
				current.Worker = "camunda:" + field + ":" + value
				*warnings = append(*warnings, id+": camunda:"+field+" is simulated only by explicit mock. Java code is not executed.")
				continue
			}
		}
		if key != "serviceTask" || (a.Name.Local != "topic" && a.Name.Local != "type") {
			return nil, fmt.Errorf("%s: unsupported %s", id, a.Name.Local)
		}
		if a.Name.Local == "type" && a.Value != "external" && a.Value != "external-worker" {
			return nil, fmt.Errorf("%s: unsupported worker type", id)
		}
		if a.Name.Local == "topic" {
			if current.Worker != "" {
				return nil, fmt.Errorf("%s: conflicting workers", id)
			}
			current.Worker = strings.TrimSpace(a.Value)
		}
	}

	return current, nil
}

// Compile parses BPMN and orders its steps. It checks structure only.
func Compile(input io.Reader) (*ir.Plan, error) {
	g, err := Parse(input)
	if err != nil {
		return nil, err
	}
	return g.Topology()
}
func Parse(input io.Reader) (*ir.Workflow, error) {
	return parse(input, nil)
}

// ParseForVerify allows mock-only bindings. Runtime compilation always uses Parse.
func ParseForVerify(input io.Reader, warnings *[]string) (*ir.Workflow, error) {
	return parse(input, warnings)
}
func parse(input io.Reader, warnings *[]string) (*ir.Workflow, error) {
	d := xml.NewDecoder(input)
	g := &ir.Workflow{}
	language := "unspecified"
	ids := map[string]bool{}
	var stack []xml.Name
	var current *ir.Step
	root := false
	var participantRefs []string
	processIDs := map[string]bool{}
	dynamicAssignees := map[string]bool{}
	nonExecutable := false
	type message struct{ name, key string }
	messages := map[string]message{}
	errorCodes := map[string]string{}
	// Subprocesses are flattened. An embedded one's start and end become
	// pass-through tasks that its flows attach to. An event subprocess's
	// start becomes an event of the enclosing scope.
	type scope struct {
		id, start    string
		event, cuts  bool
		nodes, edges int
	}
	var subs []scope
	entry, exit := map[string]string{}, map[string]string{}
	// Ends of interrupting event subprocesses flow to the exit of the
	// subprocess they interrupt, once it is known.
	pending := map[string][]string{}
	index := func(id string) *ir.Step {
		for i := range g.Nodes {
			if g.Nodes[i].ID == id {
				return &g.Nodes[i]
			}
		}
		return nil
	}
	for {
		line, col := d.InputPos()
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := token.(type) {
		case xml.CharData:
			if len(stack) == 0 && strings.TrimSpace(string(t)) != "" {
				return nil, fmt.Errorf("text outside definitions")
			}
		case xml.EndElement:
			if len(stack) == 2 && len(subs) > 0 && t.Name == (xml.Name{Space: model, Local: "subProcess"}) {
				sub := subs[len(subs)-1]
				subs = subs[:len(subs)-1]
				parent := ""
				if len(subs) > 0 {
					parent = subs[len(subs)-1].id
				}
				var starts, ends, throws []string
				for _, n := range g.Nodes[sub.nodes:] {
					if n.Scope != sub.id {
						continue
					}
					switch n.Kind {
					case "startEvent":
						starts = append(starts, n.ID)
					case "endEvent":
						// An error end leaves the subprocess by its error event.
						if n.Error != "" {
							throws = append(throws, n.ID)
						} else {
							ends = append(ends, n.ID)
						}
					}
				}
				if sub.event {
					start := index(sub.start)
					if start == nil || len(starts) > 0 || len(ends) > 1 || len(ends)+len(throws) == 0 {
						return nil, fmt.Errorf("%s: an event subprocess needs one start and one end event", sub.id)
					}
					if start.Kind == "boundaryTimer" && start.Seconds == 0 {
						return nil, fmt.Errorf("%s: an event subprocess starts with a timer, a message or an error", sub.id)
					}
					if sub.cuts && parent != "" && len(ends) == 1 {
						pending[parent] = append(pending[parent], ends[0])
					}
					g.Scopes = append(g.Scopes, ir.Scope{ID: sub.id, Parent: parent, Event: true})
					current = nil
					continue
				}
				if len(starts) != 1 || len(ends) != 1 {
					return nil, fmt.Errorf("%s: an embedded subprocess needs one start and one end event", sub.id)
				}
				index(starts[0]).Kind, index(ends[0]).Kind = "task", "task"
				for _, end := range pending[sub.id] {
					// The interrupting event subprocess completes this one.
					index(end).Kind = "task"
					index(ends[0]).Kind = "exclusiveGateway"
					g.Edges = append(g.Edges, ir.Edge{ID: end + ".done", Source: end, Target: ends[0]})
				}
				entry[sub.id], exit[sub.id] = starts[0], ends[0]
				g.Scopes = append(g.Scopes, ir.Scope{ID: sub.id, Parent: parent, Entry: starts[0], Exit: ends[0]})
				current = nil
				continue
			}
			if len(stack) == 3 {
				current = nil
			}
			stack = stack[:len(stack)-1]
		case xml.StartElement:
			depth := len(stack)
			key := t.Name.Local
			id := attr(t, "", "id")
			if id != "" {
				if ids[id] {
					return nil, fmt.Errorf("duplicate id %q", id)
				}
				ids[id] = true
			}
			if depth == 0 {
				if root || t.Name != (xml.Name{Space: model, Local: "definitions"}) {
					return nil, fmt.Errorf("expected one BPMN 2.0 definitions root")
				}
				root = true
				for _, a := range t.Attr {
					if a.Name.Space == "xmlns" && a.Value == zeebe {
						language = "feel"
					}
				}
				if l := attr(t, "", "expressionLanguage"); l != "" {
					language = l
				}
			} else if depth == 1 && t.Name == (xml.Name{Space: "http://www.omg.org/spec/BPMN/20100524/DI", Local: "BPMNDiagram"}) {
				if err := validateDiagram(d, t.Name.Space); err != nil {
					return nil, err
				}
				continue
			} else if depth == 1 && t.Name == (xml.Name{Space: model, Local: "message"}) {
				var m struct {
					Name string `xml:"name,attr"`
					Ext  struct {
						Subscription []struct {
							Key string `xml:"correlationKey,attr"`
						} `xml:"http://camunda.org/schema/zeebe/1.0 subscription"`
					} `xml:"http://www.omg.org/spec/BPMN/20100524/MODEL extensionElements"`
				}
				if err := d.DecodeElement(&m, &t); err != nil {
					return nil, err
				}
				if id == "" || len(m.Ext.Subscription) != 1 {
					return nil, fmt.Errorf("message %q requires an id and one zeebe:subscription", id)
				}
				messages[id] = message{strings.TrimSpace(m.Name), strings.TrimSpace(m.Ext.Subscription[0].Key)}
				continue
			} else if depth == 1 && t.Name == (xml.Name{Space: model, Local: "error"}) {
				if id == "" {
					return nil, fmt.Errorf("error without an id")
				}
				errorCodes[id] = attr(t, "", "errorCode")
				if err := d.Skip(); err != nil {
					return nil, err
				}
				continue
			} else if warnings != nil && depth == 1 && t.Name.Space == model && key == "collaboration" {
				// A presentation-only pool does not add tokens. Message flows and
				// executable error definitions still fail the supported profile.
				if err := layoutOnly(d, key, &participantRefs, ids); err != nil {
					return nil, err
				}
				*warnings = append(*warnings, id+": "+key+" metadata excluded from simulation")
				continue
			} else if warnings != nil && depth == 2 && t.Name == (xml.Name{Space: model, Local: "laneSet"}) {
				if err := layoutOnly(d, key, &participantRefs, ids); err != nil {
					return nil, err
				}
				*warnings = append(*warnings, id+": lanes do not assign users")
				continue
			} else if depth == 1 {
				if key != "process" || t.Name.Space != model || id == "" {
					return nil, fmt.Errorf("expected one process with id, found %s %q", key, id)
				}
				processIDs[id] = true
				if v := attr(t, "", "isExecutable"); v == "false" || v == "0" {
					if warnings == nil {
						return nil, fmt.Errorf("%s: process explicitly marked non-executable", id)
					}
					nonExecutable = true
					if err := d.Skip(); err != nil {
						return nil, err
					}
					*warnings = append(*warnings, id+": skipped non-executable process")
					continue
				}
				if g.Process != "" {
					return nil, fmt.Errorf("multiple executable processes unsupported: %s, %s", g.Process, id)
				}
				g.Process = id
			} else if depth == 2 && t.Name == (xml.Name{Space: model, Local: "documentation"}) {
				if err := d.Skip(); err != nil {
					return nil, err
				}
				continue
			} else if depth == 2 && t.Name == (xml.Name{Space: model, Local: "extensionElements"}) {
			} else if (depth == 3 || depth == 4) && stack[depth-1].Local == "extensionElements" && t.Name == (xml.Name{Space: zeebe, Local: "properties"}) {
				var props struct {
					Items []struct {
						Name  string `xml:"name,attr"`
						Value string `xml:"value,attr"`
					} `xml:"http://camunda.org/schema/zeebe/1.0 property"`
				}
				if err := d.DecodeElement(&props, &t); err != nil {
					return nil, err
				}
				for _, x := range props.Items {
					switch {
					case depth == 3 && x.Name == "orvex.variables" && g.Variables == nil:
						if err := json.Unmarshal([]byte(x.Value), &g.Variables); err != nil {
							return nil, err
						}
					case depth == 4 && current != nil && x.Name == "orvex.form" && current.Form == nil:
						if err := json.Unmarshal([]byte(x.Value), &current.Form); err != nil {
							return nil, err
						}
					case depth == 4 && current != nil && current.Kind == "businessRuleTask" && x.Name == "orvex.rules" && current.Rules == nil:
						var rows []struct {
							When *string
							Then map[string]any
						}
						dec := json.NewDecoder(strings.NewReader(x.Value))
						dec.UseNumber()
						if err := dec.Decode(&rows); err != nil {
							return nil, fmt.Errorf("%s: orvex.rules: %w", current.ID, err)
						}
						for _, r := range rows {
							rule := ir.Rule{Then: r.Then}
							if r.When != nil {
								rule.When = &expression.Expression{Language: language, Source: *r.When, Line: line, Column: col}
							}
							current.Rules = append(current.Rules, rule)
						}
					case depth == 4 && current != nil && current.Kind == "serviceTask" && x.Name == "orvex.actions" && current.Actions == nil:
						var rules []struct {
							When *string
							ir.ActionRule
						}
						if err := json.Unmarshal([]byte(x.Value), &rules); err != nil {
							return nil, fmt.Errorf("%s: orvex.actions: %w", current.ID, err)
						}
						if len(rules) == 0 {
							return nil, fmt.Errorf("%s: orvex.actions needs at least one rule", current.ID)
						}
						for _, r := range rules {
							rule := r.ActionRule
							rule.When = nil
							if r.When != nil {
								rule.When = &expression.Expression{Language: language, Source: *r.When, Line: line, Column: col}
							}
							current.Actions = append(current.Actions, rule)
						}
					case depth == 4 && current != nil && current.Kind == "serviceTask" && x.Name == "orvex.budget" && current.Budget == nil:
						current.Budget = &ir.Budget{}
						if err := json.Unmarshal([]byte(x.Value), current.Budget); err != nil {
							return nil, fmt.Errorf("%s: orvex.budget: %w", current.ID, err)
						}
					case depth == 4 && current != nil && current.Kind == "serviceTask" && x.Name == "orvex.ai" && current.AI == nil:
						dec := json.NewDecoder(strings.NewReader(x.Value))
						dec.DisallowUnknownFields()
						current.AI = &ir.AI{}
						if err := dec.Decode(current.AI); err != nil {
							return nil, fmt.Errorf("%s: orvex.ai: %w", current.ID, err)
						}
					case depth == 4 && current != nil && x.Name == "orvex.results" && current.Results == nil:
						if err := json.Unmarshal([]byte(x.Value), &current.Results); err != nil {
							return nil, err
						}
					case depth == 4 && current != nil && current.Kind == "serviceTask" && x.Name == "orvex.dev":
						// What the developer kit runs for this step. The engine
						// does not read it; "orvex dev" does, from the file.
					default:
						return nil, fmt.Errorf("unsupported or duplicate property %s", x.Name)
					}
				}
				continue
			} else if depth == 4 && current != nil && stack[3].Local == "extensionElements" && t.Name == (xml.Name{Space: zeebe, Local: "assignmentDefinition"}) && current.Assignee == "" && current.CandidateUsers == nil && current.CandidateGroups == nil {
				current.Assignee = attr(t, "", "assignee")
				current.CandidateGroups = list(attr(t, "", "candidateGroups"))
				current.CandidateUsers = list(attr(t, "", "candidateUsers"))
				if current.Assignee == "" && current.CandidateGroups == nil && current.CandidateUsers == nil {
					return nil, fmt.Errorf("assignee or candidates required")
				}
			} else if depth == 4 && current != nil && current.Kind == "businessRuleTask" && current.Decision == "" && stack[3].Local == "extensionElements" && t.Name == (xml.Name{Space: zeebe, Local: "calledDecision"}) {
				current.Decision = attr(t, "", "decisionId")
				current.ResultVariable = attr(t, "", "resultVariable")
				if current.Decision == "" || current.ResultVariable == "" {
					return nil, fmt.Errorf("%s: calledDecision needs decisionId and resultVariable", current.ID)
				}
			} else if depth == 4 && current != nil && stack[3].Local == "extensionElements" && t.Name == (xml.Name{Space: zeebe, Local: "ioMapping"}) {
				var io struct {
					Rules []struct {
						XMLName xml.Name
						Source  string `xml:"source,attr"`
						Target  string `xml:"target,attr"`
					} `xml:",any"`
				}
				if err := d.DecodeElement(&io, &t); err != nil {
					return nil, err
				}
				if len(io.Rules) == 0 {
					return nil, fmt.Errorf("empty ioMapping")
				}
				for _, r := range io.Rules {
					dst := &current.Inputs
					if r.XMLName.Local == "output" {
						dst = &current.Outputs
					} else if r.XMLName.Local != "input" {
						return nil, fmt.Errorf("invalid mapping")
					}
					if *dst == nil {
						*dst = map[string]string{}
					}
					if r.XMLName.Space != zeebe || r.Source == "" || (*dst)[r.Target] != "" {
						return nil, fmt.Errorf("invalid mapping %s", r.Target)
					}
					(*dst)[r.Target] = r.Source
				}
				continue
			} else if depth == 2 && len(subs) > 0 && t.Name.Space == model && (key == "incoming" || key == "outgoing" || key == "documentation" || key == "extensionElements") {
				// Children of the open subprocess element itself.
				if key == "extensionElements" {
					return nil, fmt.Errorf("%s: subprocess extensions are not supported", subs[len(subs)-1].id)
				}
				if err := d.Skip(); err != nil {
					return nil, err
				}
				continue
			} else if depth == 2 && t.Name.Space == model && key == "multiInstanceLoopCharacteristics" {
				return nil, fmt.Errorf("unsupported multiInstanceLoopCharacteristics on subprocess")
			} else if depth == 2 {
				if t.Name.Space != model || id == "" {
					return nil, fmt.Errorf("unexpected namespace or missing id on %s", key)
				}
				switch key {
				case "subProcess":
					event := attr(t, "", "triggeredByEvent") == "true"
					for _, a := range t.Attr {
						if a.Name.Local != "id" && a.Name.Local != "name" && a.Name.Local != "triggeredByEvent" && a.Name.Space != "xmlns" && a.Name.Local != "xmlns" {
							return nil, fmt.Errorf("%s: unsupported %s", id, a.Name.Local)
						}
					}
					subs = append(subs, scope{id: id, event: event, nodes: len(g.Nodes)})
					current = nil
					continue
				case "sequenceFlow":
					g.Edges = append(g.Edges, ir.Edge{ID: id, Name: attr(t, "", "name"), Source: attr(t, "", "sourceRef"), Target: attr(t, "", "targetRef")})
				case "callActivity", "intermediateCatchEvent", "boundaryEvent", "startEvent", "endEvent", "serviceTask", "userTask", "task", "parallelGateway", "exclusiveGateway", "inclusiveGateway", "eventBasedGateway", "businessRuleTask":
					current, err = newStep(t, id, warnings)
					if err != nil {
						return nil, err
					}
					if current.Kind == "userTask" && strings.HasPrefix(attr(t, camunda, "assignee"), "${") {
						dynamicAssignees[id] = true
					}
					if len(subs) > 0 {
						sub := &subs[len(subs)-1]
						current.Scope = sub.id
						if sub.event && key == "startEvent" {
							if sub.start != "" {
								return nil, fmt.Errorf("%s: an event subprocess needs one start", sub.id)
							}
							// The trigger is an event of the enclosing scope.
							sub.start = id
							sub.cuts = attr(t, "", "isInterrupting") != "false"
							current.Kind = "boundaryTimer"
							current.NonInterrupting = !sub.cuts
							current.AttachedTo = g.Process
							if len(subs) > 1 {
								current.AttachedTo = subs[len(subs)-2].id
							}
						}
					}

					g.Nodes = append(g.Nodes, *current)
					current = &g.Nodes[len(g.Nodes)-1]
				default:
					return nil, fmt.Errorf("%s: unsupported element %s", id, key)
				}
			} else if depth == 3 && current != nil && (current.Kind == "timer" || current.Kind == "boundaryTimer") && current.Seconds == 0 && t.Name == (xml.Name{Space: model, Local: "messageEventDefinition"}) {
				// Resolved against definitions-level messages after parsing.
				current.Kind = map[string]string{"timer": "message", "boundaryTimer": "boundaryMessage"}[current.Kind]
				current.Message = "#" + attr(t, "", "messageRef")
				if err := d.Skip(); err != nil {
					return nil, err
				}
				continue
			} else if depth == 3 && current != nil && current.Seconds == 0 && (current.Kind == "boundaryTimer" || current.Kind == "endEvent" && current.Error == "") && t.Name == (xml.Name{Space: model, Local: "errorEventDefinition"}) {
				// Resolved against definitions-level errors after parsing.
				ref := attr(t, "", "errorRef")
				if current.Kind == "endEvent" && ref == "" {
					return nil, fmt.Errorf("%s: an error end event needs an error with a code", current.ID)
				}
				if ref != "" {
					current.Error = "#" + ref
				}
				if current.Kind == "boundaryTimer" {
					current.Kind = "boundaryError"
					for name, source := range map[string]string{"errorCodeVariable": "errorCode", "errorMessageVariable": "errorMessage"} {
						if target := attr(t, camunda, name); target != "" {
							if current.Outputs == nil {
								current.Results, current.Outputs = map[string]string{}, map[string]string{}
							}
							current.Results[source], current.Outputs[target] = "string", source
						}
					}
				}
				if err := d.Skip(); err != nil {
					return nil, err
				}
				continue
			} else if depth == 3 && current != nil && (current.Kind == "timer" || current.Kind == "boundaryTimer") && t.Name == (xml.Name{Space: model, Local: "timerEventDefinition"}) && current.Seconds == 0 {
				var timer struct {
					Duration []string   `xml:"http://www.omg.org/spec/BPMN/20100524/MODEL timeDuration"`
					Cycle    []string   `xml:"http://www.omg.org/spec/BPMN/20100524/MODEL timeCycle"`
					Other    []struct{} `xml:",any"`
				}
				if err := d.DecodeElement(&timer, &t); err != nil {
					return nil, err
				}
				if len(timer.Duration)+len(timer.Cycle) != 1 || len(timer.Other) > 0 {
					return nil, fmt.Errorf("%s: a timer needs one timeDuration or timeCycle; timeDate is not supported", current.ID)
				}
				value := strings.Join(append(timer.Duration, timer.Cycle...), "")
				seconds, repeat, err := Timer(value, len(timer.Cycle) == 1)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", current.ID, err)
				}
				if repeat != 0 && current.Kind == "timer" {
					return nil, fmt.Errorf("%s: a timer catch event cannot repeat; use timeDuration", current.ID)
				}
				current.Seconds, current.Repeat = seconds, repeat
				continue
			} else if depth == 3 && stack[2].Local == "sequenceFlow" && t.Name == (xml.Name{Space: model, Local: "conditionExpression"}) {
				e := &g.Edges[len(g.Edges)-1]
				if e.Condition != nil {
					return nil, fmt.Errorf("%s: duplicate condition", e.ID)
				}
				l := attr(t, "", "language")
				if l == "" {
					l = language
				}
				var source string
				if err := d.DecodeElement(&source, &t); err != nil {
					return nil, err
				}
				e.Condition = &expression.Expression{Language: l, Source: source, Line: line, Column: col}
				continue
			} else if depth == 3 && current != nil && t.Name == (xml.Name{Space: model, Local: "multiInstanceLoopCharacteristics"}) && current.Activity() {
				if current.MultiInstance != nil {
					return nil, fmt.Errorf("%s: duplicate multi-instance definition", current.ID)
				}
				current.MultiInstance, err = parseMultiInstance(d, t, language)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", current.ID, err)
				}
				continue
			} else if depth == 4 && current != nil && current.Kind == "callActivity" && stack[3].Local == "extensionElements" && t.Name == (xml.Name{Space: zeebe, Local: "calledElement"}) {
				process := attr(t, "", "processId")
				if process == "" || current.Worker != "" {
					return nil, fmt.Errorf("%s: missing or conflicting called process", current.ID)
				}
				if b := attr(t, "", "bindingType"); b != "" && b != "latest" {
					return nil, fmt.Errorf("%s: unsupported bindingType %s, only latest", current.ID, b)
				}
				current.Worker = process
				current.PropagateChild = attr(t, "", "propagateAllChildVariables") == "true"
				if err := d.Skip(); err != nil {
					return nil, err
				}
				continue
			} else if depth == 4 && current != nil && current.Kind == "callActivity" && stack[3].Local == "extensionElements" && t.Name.Space == camunda && (key == "in" || key == "out") {
				source, target := attr(t, "", "source"), attr(t, "", "target")
				all := attr(t, "", "variables") == "all"
				switch {
				case all && source == "" && target == "" && key == "in" && current.Inputs == nil:
					// Without inputs the caller's variables already pass.
				case all && source == "" && target == "" && current.Outputs == nil:
					current.PropagateChild = true
				case !all && source != "" && target != "":
					dst := &current.Inputs
					if key == "out" {
						dst = &current.Outputs
					}
					if *dst == nil {
						*dst = map[string]string{}
					}
					if (*dst)[target] != "" {
						return nil, fmt.Errorf("%s: %s mapped twice", current.ID, target)
					}
					(*dst)[target] = source
				default:
					return nil, fmt.Errorf("%s: unsupported camunda:%s mapping", current.ID, key)
				}
				if err := d.Skip(); err != nil {
					return nil, err
				}
				continue
			} else if depth == 4 && stack[3].Local == "extensionElements" && t.Name == (xml.Name{Space: zeebe, Local: "taskDefinition"}) && current != nil && current.Kind == "serviceTask" {
				worker := attr(t, "", "type")
				if worker == "" || current.Worker != "" {
					return nil, fmt.Errorf("%s: missing or conflicting worker", current.ID)
				}
				current.Worker = worker
				current.Retries = attr(t, "", "retries")
			} else if depth != 3 || current == nil || t.Name.Space != model || (key != "incoming" && key != "outgoing" && key != "extensionElements" && key != "documentation") {
				return nil, fmt.Errorf("unsupported %s under %s", key, stack[depth-1].Local)
			}
			stack = append(stack, t.Name)
		}
	}
	if g.Process == "" && nonExecutable {
		return nil, ErrNoExecutable
	}
	for _, ref := range participantRefs {
		if !processIDs[ref] {
			return nil, fmt.Errorf("unknown participant process %q", ref)
		}
	}
	for i := range g.Edges {
		e := &g.Edges[i]
		if v, ok := entry[e.Target]; ok {
			e.Target = v
		}
		if v, ok := exit[e.Source]; ok {
			e.Source = v
		}
	}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if dynamicAssignees[n.ID] {
			expr := strings.TrimSpace(n.Assignee[2 : len(n.Assignee)-1])
			if n.MultiInstance == nil || n.MultiInstance.Item == "" || expr != n.MultiInstance.Item {
				return nil, fmt.Errorf("%s: unsupported dynamic assignee", n.ID)
			}
			n.Assignee = "= " + expr
		}
		if ref, ok := strings.CutPrefix(n.Error, "#"); ok {
			if n.Error = errorCodes[ref]; n.Error == "" {
				return nil, fmt.Errorf("%s: error reference needs an error with an errorCode", n.ID)
			}
		}
		if n.AI != nil && n.Worker == "" {
			n.Worker = ir.AIWorker
		}
		if n.Kind == "callActivity" && (n.Worker == "" || strings.HasPrefix(n.Worker, "=") || strings.ContainsAny(n.Worker, "{}")) {
			return nil, fmt.Errorf("%s: a call activity needs the literal ID of the called process", n.ID)
		}
		if n.Kind != "message" && n.Kind != "boundaryMessage" {
			continue
		}
		m, ok := messages[strings.TrimPrefix(n.Message, "#")]
		if !ok || m.name == "" || m.key == "" {
			return nil, fmt.Errorf("%s: message reference needs a named message with a correlation key", n.ID)
		}
		n.Message, n.Correlation = m.name, m.key
	}
	return g, nil
}

// list splits Zeebe's comma-separated candidate attributes.
func list(v string) []string {
	var out []string
	for _, x := range strings.Split(v, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

var (
	isoDuration = regexp.MustCompile(`^P(?:(\d+)W)?(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$`)
	isoCycle    = regexp.MustCompile(`^R(\d*)/(P.+)$`)
)

// Timer reads an ISO 8601 duration such as PT30S, PT1H30M, P1D or P2W, or a
// cycle such as R3/PT1H. repeat counts the firings of a cycle: 0 for a
// duration, n for Rn, -1 for R (until the task or scope ends). Months and
// years have no fixed length and are refused, as are FEEL expressions.
func Timer(value string, cycle bool) (seconds int64, repeat int, err error) {
	value = strings.TrimSpace(value)
	if cycle {
		m := isoCycle.FindStringSubmatch(value)
		if m == nil {
			return 0, 0, fmt.Errorf("expected a cycle such as R3/PT1H, got %q", value)
		}
		repeat = -1
		if m[1] != "" {
			n, err := strconv.Atoi(m[1])
			if err != nil || n < 1 || n > 10000 {
				return 0, 0, fmt.Errorf("invalid repetition count in %q", value)
			}
			repeat = n
		}
		value = m[2]
	}
	m := isoDuration.FindStringSubmatch(value)
	if m == nil || value == "P" || strings.HasSuffix(value, "T") {
		return 0, 0, fmt.Errorf("expected an ISO 8601 duration such as PT30S, PT1H or P1D, got %q", value)
	}
	for i, unit := range []int64{7 * 86400, 86400, 3600, 60, 1} {
		if m[i+1] == "" {
			continue
		}
		n, err := strconv.ParseInt(m[i+1], 10, 64)
		if err != nil || n > math.MaxInt32 {
			return 0, 0, fmt.Errorf("duration %q is too long", value)
		}
		seconds += n * unit
	}
	if seconds <= 0 || seconds > math.MaxInt32 {
		return 0, 0, fmt.Errorf("duration %q must be between 1 second and about 68 years", value)
	}
	if repeat == 1 {
		repeat = 0
	}
	return seconds, repeat, nil
}

// Layout is outside the executable plan, but unqualified styling on DI
// elements prevents deployment. Namespaced extensions such as bioc are valid.
func validateDiagram(d *xml.Decoder, ns string) error {
	for depth := 1; depth > 0; {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		switch el := tok.(type) {
		case xml.StartElement:
			depth++
			if el.Name.Space != ns {
				continue
			}
			for _, a := range el.Attr {
				if a.Name.Space == "" && (a.Name.Local == "stroke" || a.Name.Local == "fill") {
					return fmt.Errorf("%s: unsupported unqualified %s on %s, use a namespaced color extension", attr(el, "", "id"), a.Name.Local, el.Name.Local)
				}
			}
		case xml.EndElement:
			depth--
		}
	}
	return nil
}

// Only accept passive layout elements. In particular a collaboration with
// message flows must not be simulated as an isolated pool.
func layoutOnly(d *xml.Decoder, root string, refs *[]string, ids map[string]bool) error {
	stack := []string{root}
	for len(stack) > 0 {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			parent, child := stack[len(stack)-1], t.Name.Local
			allowed := parent == "collaboration" && child == "participant" || parent == "laneSet" && child == "lane" || parent == "lane" && child == "flowNodeRef"
			if !allowed || t.Name.Space != model {
				return fmt.Errorf("unsupported %s under %s", child, parent)
			}
			if id := attr(t, "", "id"); id != "" {
				if ids[id] {
					return fmt.Errorf("duplicate id %q", id)
				}
				ids[id] = true
			}
			if ref := attr(t, "", "processRef"); child == "participant" && ref != "" {
				*refs = append(*refs, ref)
			}
			stack = append(stack, child)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		}
	}
	return nil
}
