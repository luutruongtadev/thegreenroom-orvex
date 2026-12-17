// Package bpmn compiles a deliberately narrow BPMN profile for offline previews.
package bpmn

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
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

func attr(tag xml.StartElement, ns, key string) string {
	for _, a := range tag.Attr {
		if a.Name.Space == ns && a.Name.Local == key {
			return strings.TrimSpace(a.Value)
		}
	}
	return ""
}

func newStep(t xml.StartElement, id string) (*ir.Step, error) {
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
	if key == "exclusiveGateway" {
		current.Default = attr(t, "", "default")
	}
	for _, a := range t.Attr {
		ns := a.Name.Space
		if ns != camunda && ns != flowable {
			continue
		}
		if key != "serviceTask" || (a.Name.Local != "topic" && a.Name.Local != "type") {
			return nil, fmt.Errorf("%s: unsupported %s", id, a.Name.Local)
		}
		if a.Name.Local == "type" && a.Value != "external" && a.Value != "external-worker" {
			return nil, fmt.Errorf("%s: unsupported worker type", id)
		}
		if a.Name.Local == "topic" {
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
	d := xml.NewDecoder(input)
	g := &ir.Workflow{}
	language := "unspecified"
	ids := map[string]bool{}
	var stack []xml.Name
	var current *ir.Step
	root := false
	type message struct{ name, key string }
	messages := map[string]message{}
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
				if err := d.Skip(); err != nil {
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
			} else if depth == 1 {
				if key != "process" || t.Name.Space != model || id == "" || g.Process != "" {
					return nil, fmt.Errorf("expected one process with id, found %s %q", key, id)
				}
				g.Process = id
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
					case depth == 4 && current != nil && x.Name == "orvex.results" && current.Results == nil:
						if err := json.Unmarshal([]byte(x.Value), &current.Results); err != nil {
							return nil, err
						}
					default:
						return nil, fmt.Errorf("unsupported or duplicate property %s", x.Name)
					}
				}
				continue
			} else if depth == 4 && current != nil && stack[3].Local == "extensionElements" && t.Name == (xml.Name{Space: zeebe, Local: "assignmentDefinition"}) && current.Assignee == "" {
				current.Assignee = attr(t, "", "assignee")
				current.CandidateGroups = list(attr(t, "", "candidateGroups"))
				current.CandidateUsers = list(attr(t, "", "candidateUsers"))
				if current.Assignee == "" && current.CandidateGroups == nil && current.CandidateUsers == nil {
					return nil, fmt.Errorf("assignee or candidates required")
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
			} else if depth == 2 {
				if t.Name.Space != model || id == "" {
					return nil, fmt.Errorf("unexpected namespace or missing id on %s", key)
				}
				switch key {
				case "sequenceFlow":
					g.Edges = append(g.Edges, ir.Edge{ID: id, Source: attr(t, "", "sourceRef"), Target: attr(t, "", "targetRef")})
				case "intermediateCatchEvent", "boundaryEvent", "startEvent", "endEvent", "serviceTask", "userTask", "task", "parallelGateway", "exclusiveGateway", "eventBasedGateway":
					current, err = newStep(t, id)
					if err != nil {
						return nil, err
					}

					g.Nodes = append(g.Nodes, *current)
					current = &g.Nodes[len(g.Nodes)-1]
				default:
					return nil, fmt.Errorf("%s: unsupported element %s", id, key)
				}
			} else if depth == 3 && current != nil && current.Kind == "timer" && current.Seconds == 0 && t.Name == (xml.Name{Space: model, Local: "messageEventDefinition"}) {
				// Resolved against definitions-level messages after parsing.
				current.Kind = "message"
				current.Message = "#" + attr(t, "", "messageRef")
				if err := d.Skip(); err != nil {
					return nil, err
				}
				continue
			} else if depth == 3 && current != nil && (current.Kind == "timer" || current.Kind == "boundaryTimer") && t.Name == (xml.Name{Space: model, Local: "timerEventDefinition"}) && current.Seconds == 0 {
				var timer struct {
					Duration []string   `xml:"http://www.omg.org/spec/BPMN/20100524/MODEL timeDuration"`
					Other    []struct{} `xml:",any"`
				}
				if err := d.DecodeElement(&timer, &t); err != nil {
					return nil, err
				}
				if len(timer.Duration) != 1 || len(timer.Other) > 0 {
					return nil, fmt.Errorf("%s: only fixed timer durations supported", current.ID)
				}
				value := strings.TrimSpace(timer.Duration[0])
				seconds, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(value, "PT"), "S"), 10, 32)
				if err != nil || seconds <= 0 || value != fmt.Sprintf("PT%dS", seconds) {
					return nil, fmt.Errorf("%s: expected PT<n>S", current.ID)
				}
				current.Seconds = seconds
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
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if n.Kind != "message" {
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
