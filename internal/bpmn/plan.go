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
	"slices"
	"strconv"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/expression"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/feel"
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
	if key == "intermediateThrowEvent" {
		current.Kind = "throw" // its definition says what, see parse
	}
	if attr(t, "", "isForCompensation") == "true" {
		current.ForCompensation = true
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
	escalations, signals := map[string]string{}, map[string]string{}
	// Compensation boundary events only tie a task to the step that undoes
	// it, by an association.
	undo, associations := map[string]string{}, map[string]string{}
	// Subprocesses are flattened. An embedded one's start and end become
	// pass-through tasks that its flows attach to. An event subprocess's
	// start becomes an event of the enclosing scope.
	type scope struct {
		id, start   string
		name        string
		event, cuts bool
		nodes       int
		// loop repeats the subprocess per item: it becomes a part.
		loop *ir.MultiInstance
	}
	var subs, parts []scope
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
						if n.Error != "" || n.Terminate && !sub.event {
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
					if start.Kind == "boundaryTimer" && !start.Timed() {
						return nil, fmt.Errorf("%s: an event subprocess starts with a timer, a message, a signal, an error or an escalation", sub.id)
					}
					if sub.cuts && parent != "" && len(ends) == 1 {
						pending[parent] = append(pending[parent], ends[0])
					}
					g.Scopes = append(g.Scopes, ir.Scope{ID: sub.id, Parent: parent, Event: true})
					current = nil
					continue
				}
				if sub.loop != nil {
					if len(starts) != 1 || len(ends)+len(throws) == 0 {
						return nil, fmt.Errorf("%s: a repeated subprocess needs one start and an end event", sub.id)
					}
					g.Scopes = append(g.Scopes, ir.Scope{ID: sub.id, Parent: parent})
					parts = append(parts, sub)
					current = nil
					continue
				}
				if len(ends) == 0 {
					// Every end terminates: nothing else can be running, or
					// the branches would need a join.
					for _, id := range throws {
						if n := index(id); n.Terminate {
							n.Terminate = false
							ends = append(ends, id)
						}
					}
				}
				if len(starts) != 1 || len(ends) == 0 {
					return nil, fmt.Errorf("%s: an embedded subprocess needs one start and an end event", sub.id)
				}
				for _, end := range ends[1:] {
					// Other ends lead to the first, which completes the
					// subprocess whichever is reached.
					if n := index(end); n.Escalation == "" && n.Message == "" && !n.Compensates {
						n.Kind = "task"
					}
					pending[sub.id] = append(pending[sub.id], end)
				}
				endKind(index(ends[0]))
				index(starts[0]).Kind = "task"
				if index(ends[0]).Kind == "endEvent" {
					index(ends[0]).Kind = "task"
				} else {
					// An end that also throws keeps doing so before the exit.
					extra := ends[0] + ".exit"
					g.Nodes = append(g.Nodes, ir.Step{ID: extra, Kind: "task", Scope: sub.id})
					g.Edges = append(g.Edges, ir.Edge{ID: ends[0] + ".done", Source: ends[0], Target: extra})
					ends[0] = extra
				}
				for _, end := range pending[sub.id] {
					// The interrupting event subprocess completes this one.
					if endKind(index(end)); index(end).Kind == "endEvent" {
						index(end).Kind = "task"
					}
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
			} else if depth == 1 && t.Name.Space == model && (key == "escalation" || key == "signal") {
				if id == "" {
					return nil, fmt.Errorf("%s without an id", key)
				}
				if key == "signal" {
					signals[id] = attr(t, "", "name")
				} else {
					escalations[id] = attr(t, "", "escalationCode")
				}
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
				if len(subs) == 0 || subs[len(subs)-1].event || subs[len(subs)-1].loop != nil {
					return nil, fmt.Errorf("unsupported multiInstanceLoopCharacteristics")
				}
				sub := &subs[len(subs)-1]
				if sub.loop, err = parseMultiInstance(d, t, language); err != nil {
					return nil, fmt.Errorf("%s: %w", sub.id, err)
				}
				continue
			} else if depth == 2 {
				if t.Name.Space != model || id == "" {
					return nil, fmt.Errorf("unexpected namespace or missing id on %s", key)
				}
				switch key {
				case "textAnnotation", "group", "association":
					// Notes for people. An association from a compensation
					// event names the step that undoes its task.
					if key == "association" {
						associations[attr(t, "", "sourceRef")] = attr(t, "", "targetRef")
					}
					if err := d.Skip(); err != nil {
						return nil, err
					}
					continue
				case "subProcess":
					event := attr(t, "", "triggeredByEvent") == "true"
					for _, a := range t.Attr {
						if a.Name.Local != "id" && a.Name.Local != "name" && a.Name.Local != "triggeredByEvent" && a.Name.Space != "xmlns" && a.Name.Local != "xmlns" {
							return nil, fmt.Errorf("%s: unsupported %s", id, a.Name.Local)
						}
					}
					subs = append(subs, scope{id: id, name: attr(t, "", "name"), event: event, nodes: len(g.Nodes)})
					current = nil
					continue
				case "sequenceFlow":
					g.Edges = append(g.Edges, ir.Edge{ID: id, Name: attr(t, "", "name"), Source: attr(t, "", "sourceRef"), Target: attr(t, "", "targetRef")})
				case "callActivity", "intermediateThrowEvent", "intermediateCatchEvent", "boundaryEvent", "startEvent", "endEvent", "serviceTask", "userTask", "task", "parallelGateway", "exclusiveGateway", "inclusiveGateway", "eventBasedGateway", "businessRuleTask":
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
			} else if depth == 3 && current != nil && (current.Kind == "timer" || current.Kind == "boundaryTimer") && !current.Timed() && t.Name == (xml.Name{Space: model, Local: "messageEventDefinition"}) {
				// Resolved against definitions-level messages after parsing.
				current.Kind = map[string]string{"timer": "message", "boundaryTimer": "boundaryMessage"}[current.Kind]
				current.Message = "#" + attr(t, "", "messageRef")
				if err := d.Skip(); err != nil {
					return nil, err
				}
				continue
			} else if depth == 3 && current != nil && !current.Timed() && t.Name.Space == model && (key == "signalEventDefinition" || key == "escalationEventDefinition" || key == "compensateEventDefinition" || key == "terminateEventDefinition") && plainEvent(current) {
				if err := eventDefinition(current, t); err != nil {
					return nil, err
				}
				if err := d.Skip(); err != nil {
					return nil, err
				}
				continue
			} else if depth == 3 && current != nil && !current.Timed() && (current.Kind == "boundaryTimer" || current.Kind == "endEvent" && plainEvent(current)) && t.Name == (xml.Name{Space: model, Local: "errorEventDefinition"}) {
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
			} else if depth == 3 && current != nil && (current.Kind == "timer" || current.Kind == "boundaryTimer" || current.Kind == "startEvent" && len(subs) == 0) && t.Name == (xml.Name{Space: model, Local: "timerEventDefinition"}) && !current.Timed() && current.Schedule == "" {
				var timer struct {
					Duration []string   `xml:"http://www.omg.org/spec/BPMN/20100524/MODEL timeDuration"`
					Cycle    []string   `xml:"http://www.omg.org/spec/BPMN/20100524/MODEL timeCycle"`
					Date     []string   `xml:"http://www.omg.org/spec/BPMN/20100524/MODEL timeDate"`
					Other    []struct{} `xml:",any"`
				}
				if err := d.DecodeElement(&timer, &t); err != nil {
					return nil, err
				}
				if len(timer.Duration)+len(timer.Cycle)+len(timer.Date) != 1 || len(timer.Other) > 0 {
					return nil, fmt.Errorf("%s: a timer needs one timeDuration, timeCycle or timeDate", current.ID)
				}
				value := strings.TrimSpace(strings.Join(append(append(timer.Duration, timer.Cycle...), timer.Date...), ""))
				if current.Kind == "startEvent" {
					if len(timer.Duration) == 1 {
						return nil, fmt.Errorf("%s: a process starts on a timeCycle or a timeDate", current.ID)
					}
					if value == "" || strings.HasPrefix(value, "=") {
						return nil, fmt.Errorf("%s: the schedule of a start must be fixed, nothing is known before it", current.ID)
					}
					current.Schedule = value
					continue
				}
				if len(timer.Date) == 1 {
					if !strings.HasPrefix(value, "=") {
						if _, err := feel.ParseTime(value); err != nil {
							return nil, fmt.Errorf("%s: %w", current.ID, err)
						}
					}
					current.At = value
					continue
				}
				if len(timer.Duration) == 1 && strings.HasPrefix(value, "=") {
					current.After = value
					continue
				}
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
	for i := 0; i < len(g.Nodes); i++ {
		n := &g.Nodes[i]
		if n.Kind == "boundaryCompensation" {
			handler := associations[n.ID]
			if handler == "" || n.AttachedTo == "" || undo[n.AttachedTo] != "" {
				return nil, fmt.Errorf("%s: a compensation event needs one association to the step that undoes its task", n.ID)
			}
			undo[n.AttachedTo] = handler
			g.Nodes = slices.Delete(g.Nodes, i, i+1)
			i--
		}
	}
	for task, handler := range undo {
		n := index(task)
		if n == nil {
			return nil, fmt.Errorf("%s: compensation of a subprocess is not supported, compensate the tasks in it", task)
		}
		n.Compensate = handler
	}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if n.Kind == "throw" {
			n.Kind = "task" // a none event only marks a place
		}
		if ref, ok := strings.CutPrefix(n.Escalation, "#"); ok {
			if n.Escalation = escalations[ref]; n.Escalation == "" {
				return nil, fmt.Errorf("%s: escalation reference needs an escalation with an escalationCode", n.ID)
			}
		}
		if n.Signal {
			if n.Message = signals[strings.TrimPrefix(n.Message, "#")]; n.Message == "" || strings.HasPrefix(n.Message, "=") {
				return nil, fmt.Errorf("%s: signal reference needs a signal with a fixed name", n.ID)
			}
			continue
		}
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
	// Inner parts close first, so an outer one moves the step that calls it.
	for _, sub := range parts {
		extract(g, sub.id, sub.name, sub.loop)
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

// plainEvent reports whether an event has no definition yet.
func plainEvent(s *ir.Step) bool {
	switch s.Kind {
	case "timer", "boundaryTimer", "throw":
		return true
	case "endEvent":
		return s.Error == "" && s.Escalation == "" && s.Message == "" && !s.Compensates && !s.Terminate
	}
	return false
}

// eventDefinition reads the definitions that refer to nothing but a name:
// signal, escalation, compensation and terminate.
func eventDefinition(s *ir.Step, t xml.StartElement) error {
	catches := s.Kind == "timer" || s.Kind == "boundaryTimer"
	switch t.Name.Local {
	case "signalEventDefinition":
		ref := attr(t, "", "signalRef")
		if ref == "" {
			return fmt.Errorf("%s: a signal event needs a signal", s.ID)
		}
		s.Message, s.Signal = "#"+ref, true
		if kind := map[string]string{"timer": "message", "boundaryTimer": "boundaryMessage", "throw": "throwSignal"}[s.Kind]; kind != "" {
			s.Kind = kind
		}
	case "escalationEventDefinition":
		if s.Kind == "timer" {
			return fmt.Errorf("%s: an escalation is caught at a subprocess, not in the flow", s.ID)
		}
		if target := attr(t, camunda, "escalationCodeVariable"); target != "" && catches {
			s.Results, s.Outputs = map[string]string{"escalationCode": "string"}, map[string]string{target: "escalationCode"}
		}
		if ref := attr(t, "", "escalationRef"); ref != "" {
			s.Escalation = "#" + ref
		} else if !catches {
			return fmt.Errorf("%s: an escalation event needs an escalation", s.ID)
		}
		if kind := map[string]string{"boundaryTimer": "boundaryEscalation", "throw": "throwEscalation"}[s.Kind]; kind != "" {
			s.Kind = kind
		}
	case "compensateEventDefinition":
		switch s.Kind {
		case "timer":
			return fmt.Errorf("%s: compensation is not caught in the flow", s.ID)
		case "boundaryTimer":
			s.Kind = "boundaryCompensation"
			return nil
		case "throw":
			s.Kind = "compensate"
		default:
			s.Compensates = true
		}
		s.Undo = attr(t, "", "activityRef")
	case "terminateEventDefinition":
		if s.Kind != "endEvent" {
			return fmt.Errorf("%s: only an end event terminates", s.ID)
		}
		s.Terminate = true
	}
	return nil
}

// endKind turns an end that throws, inside a subprocess where a flow must
// go on to the exit, into the matching throw.
func endKind(s *ir.Step) {
	if s.Kind != "endEvent" {
		return
	}
	switch {
	case s.Signal:
		s.Kind = "throwSignal"
	case s.Escalation != "":
		s.Kind = "throwEscalation"
	case s.Compensates:
		s.Kind, s.Compensates = "compensate", false
	}
}

// extract moves a repeated subprocess into a workflow of its own, which
// each run executes with its own variables, and leaves a step calling it.
func extract(g *ir.Workflow, id, name string, loop *ir.MultiInstance) {
	inside := map[string]bool{id: true}
	parent := ""
	for changed := true; changed; {
		changed = false
		for _, sc := range g.Scopes {
			if sc.ID == id {
				parent = sc.Parent
			}
			if inside[sc.Parent] && !inside[sc.ID] {
				inside[sc.ID], changed = true, true
			}
		}
	}
	part := &ir.Workflow{Process: id, Variables: g.Variables}
	moved := map[string]bool{}
	var nodes []ir.Step
	for _, n := range g.Nodes {
		if !inside[n.Scope] {
			nodes = append(nodes, n)
			continue
		}
		moved[n.ID] = true
		if n.Scope == id {
			n.Scope = ""
		}
		part.Nodes = append(part.Nodes, n)
	}
	g.Nodes = append(nodes, ir.Step{ID: id, Name: name, Kind: "callActivity", Worker: id, Part: true, PropagateChild: true, MultiInstance: loop, Scope: parent})
	var scopes []ir.Scope
	for _, sc := range g.Scopes {
		if !inside[sc.ID] {
			scopes = append(scopes, sc)
		} else if sc.ID != id {
			if sc.Parent == id {
				sc.Parent = ""
			}
			part.Scopes = append(part.Scopes, sc)
		}
	}
	g.Scopes = scopes
	var edges []ir.Edge
	for _, e := range g.Edges {
		if moved[e.Source] || moved[e.Target] {
			part.Edges = append(part.Edges, e)
		} else {
			edges = append(edges, e)
		}
	}
	g.Edges = edges
	if g.Parts == nil {
		g.Parts = map[string]*ir.Workflow{}
	}
	g.Parts[id] = part
}
