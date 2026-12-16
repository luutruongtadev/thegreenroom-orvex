// Package bpmn compiles a deliberately narrow BPMN profile for offline previews.
package bpmn

import (
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

const (
	model    = "http://www.omg.org/spec/BPMN/20100524/MODEL"
	zeebe    = "http://camunda.org/schema/zeebe/1.0"
	camunda  = "http://camunda.org/schema/1.0/bpmn"
	flowable = "http://flowable.org/bpmn"
)

type Step struct {
	ID      string
	Kind    string
	Name    string
	Worker  string
	Retries string
	Next    []string
}

type Plan struct {
	Process string
	Steps   []*Step
}

type graph struct {
	nodes   map[string]*Step
	order   []*Step
	edges   []edge
	start   string
	process string
}

type edge struct{ id, source, target string }

func attr(tag xml.StartElement, ns, key string) string {
	for _, a := range tag.Attr {
		if a.Name.Space == ns && a.Name.Local == key {
			return strings.TrimSpace(a.Value)
		}
	}
	return ""
}

func (g *graph) newStep(t xml.StartElement, id string) (*Step, error) {
	key := t.Name.Local
	if key == "startEvent" {
		if g.start != "" {
			return nil, fmt.Errorf("multiple starts")
		}
		g.start = id
	}
	current := &Step{ID: id, Kind: key, Name: attr(t, "", "name")}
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

func Compile(input io.Reader) (*Plan, error) {
	d := xml.NewDecoder(input)
	g := graph{nodes: make(map[string]*Step)}
	ids := map[string]bool{}
	var stack []xml.Name
	var current *Step
	root := false
	for {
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
			} else if depth == 1 && t.Name == (xml.Name{Space: "http://www.omg.org/spec/BPMN/20100524/DI", Local: "BPMNDiagram"}) {
				if err := d.Skip(); err != nil {
					return nil, err
				}
				continue
			} else if depth == 1 {
				if key != "process" || t.Name.Space != model || id == "" || g.process != "" {
					return nil, fmt.Errorf("expected one process with id, found %s %q", key, id)
				}
				g.process = id
			} else if depth == 2 {
				if t.Name.Space != model || id == "" {
					return nil, fmt.Errorf("unexpected namespace or missing id on %s", key)
				}
				switch key {
				case "sequenceFlow":
					g.edges = append(g.edges, edge{id, attr(t, "", "sourceRef"), attr(t, "", "targetRef")})
				case "startEvent", "endEvent", "serviceTask", "userTask", "task", "parallelGateway":
					current, err = g.newStep(t, id)
					if err != nil {
						return nil, err
					}
					g.nodes[id] = current
					g.order = append(g.order, current)
				default:
					return nil, fmt.Errorf("%s: unsupported element %s", id, key)
				}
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
	return g.plan()
}

// A topological pass simulates one token per edge. Only parallel gateways
// may fork or join, so a node becomes ready after all inputs arrive.
func (g *graph) plan() (*Plan, error) {
	if g.start == "" {
		return nil, fmt.Errorf("missing startEvent")
	}
	incoming := map[string]int{}
	for _, e := range g.edges {
		src := g.nodes[e.source]
		if src == nil || g.nodes[e.target] == nil {
			return nil, fmt.Errorf("%s: invalid references %q -> %q", e.id, e.source, e.target)
		}
		src.Next = append(src.Next, e.target)
		incoming[e.target]++
	}
	for _, n := range g.order {
		in, out := incoming[n.ID], len(n.Next)
		valid := in == 1 && out == 1
		switch n.Kind {
		case "startEvent":
			valid = in == 0 && out == 1
		case "endEvent":
			valid = in == 1 && out == 0
		case "parallelGateway":
			valid = in > 0 && out > 0
		}
		if !valid {
			return nil, fmt.Errorf("%s: invalid degree (%d in, %d out)", n.ID, in, out)
		}
	}
	p := &Plan{Process: g.process, Steps: []*Step{g.nodes[g.start]}}
	for i := 0; i < len(p.Steps); i++ {
		for _, id := range p.Steps[i].Next {
			incoming[id]--
			if incoming[id] == 0 {
				p.Steps = append(p.Steps, g.nodes[id])
			}
		}
	}
	if len(p.Steps) != len(g.nodes) {
		return nil, fmt.Errorf("cycle or unreachable nodes")
	}
	return p, nil
}
