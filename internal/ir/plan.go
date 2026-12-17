package ir

import (
	"fmt"
	"slices"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/expression"
)

type Binding struct {
	Inputs   map[string]string `json:"inputs,omitempty"`
	Outputs  map[string]string `json:"outputs,omitempty"`
	Results  map[string]string `json:"results,omitempty"`
	Form     map[string]string `json:"form,omitempty"`
	Assignee string            `json:"assignee,omitempty"`
	// Candidates may see and claim an unassigned user task.
	CandidateGroups []string `json:"candidateGroups,omitempty"`
	CandidateUsers  []string `json:"candidateUsers,omitempty"`
}
type Step struct {
	Binding
	ID      string
	Kind    string
	Name    string
	Worker  string
	Retries string
	Next    []string
	Seconds int64  `json:",omitempty"`
	Default string `json:"-"`
	// Message and Correlation describe a message catch event. Correlation is
	// a variable path whose value must equal the published correlation key.
	Message     string `json:",omitempty"`
	Correlation string `json:",omitempty"`
	// AttachedTo names the task an interrupting boundaryTimer belongs to.
	// Compile sets Boundary on that task. Boundaries never appear in Next.
	AttachedTo string `json:",omitempty"`
	Boundary   string `json:",omitempty"`
	// NonInterrupting boundary timers leave the task running and start a
	// side path that must end on its own and never write variables.
	NonInterrupting bool `json:",omitempty"`
}

type Plan struct {
	Process string
	Steps   []*Step
}

type Workflow struct {
	Variables map[string]string
	Process   string
	Nodes     []Step
	Edges     []Edge
}
type Edge struct {
	ID, Source, Target string
	Condition          *expression.Expression
}

// A topological pass simulates one token per edge. Only parallel gateways
// may fork or join, so a node becomes ready after all inputs arrive.
func (g *Workflow) Compile() (*Plan, error) {
	return g.plan(false)
}

// Topology orders all possible paths for Verify. It does not select a route.
func (g *Workflow) Topology() (*Plan, error) { return g.plan(true) }
func (g *Workflow) plan(verify bool) (*Plan, error) {
	nodes := make(map[string]*Step)
	start := ""
	for _, n := range g.Nodes {
		if n.ID == "" || nodes[n.ID] != nil {
			return nil, fmt.Errorf("empty or duplicate id %q", n.ID)
		}
		if n.Kind == "startEvent" {
			if start != "" {
				return nil, fmt.Errorf("multiple starts")
			}
			start = n.ID
		}
		n.Next = nil
		n.Boundary = ""
		nodes[n.ID] = &n
	}
	for _, n := range nodes {
		if n.Kind != "boundaryTimer" {
			continue
		}
		task := nodes[n.AttachedTo]
		// BPMN only attaches boundary events to activities, not to events.
		if task == nil || (task.Kind != "userTask" && task.Kind != "serviceTask") {
			return nil, fmt.Errorf("%s: boundary timer must attach to a job or human step", n.ID)
		}
		if task.Boundary != "" {
			return nil, fmt.Errorf("%s: only one boundary timer per step", task.ID)
		}
		task.Boundary = n.ID
	}

	if start == "" {
		return nil, fmt.Errorf("missing startEvent")
	}
	incoming := map[string]int{}
	for _, e := range g.Edges {
		if x := e.Condition; x != nil && !verify {
			return nil, fmt.Errorf("%s at %d:%d: unsupported %s condition", e.Source, x.Line, x.Column, x.Language)
		}

		src := nodes[e.Source]
		if src == nil || nodes[e.Target] == nil {
			return nil, fmt.Errorf("%s: invalid references %q -> %q", e.ID, e.Source, e.Target)
		}
		src.Next = append(src.Next, e.Target)
		incoming[e.Target]++
	}
	for _, n := range nodes {
		if n.Kind == "boundaryTimer" {
			incoming[n.ID]++
		}
	}
	for _, node := range g.Nodes {
		n := nodes[node.ID]
		in, out := incoming[n.ID], len(n.Next)
		valid := in == 1 && out == 1
		switch n.Kind {
		case "startEvent":
			valid = in == 0 && out == 1
		case "endEvent":
			valid = in == 1 && out == 0
		case "task", "userTask", "serviceTask", "message":
		case "timer":
			valid = verify && valid && n.Seconds > 0
		case "boundaryTimer":
			valid = valid && n.Seconds > 0
		case "exclusiveGateway":
			valid = verify && in > 0 && out > 0
		case "parallelGateway":
			valid = in > 0 && out > 0
		case "eventBasedGateway":
			// The first catch event to fire wins and the others are dropped.
			valid = in > 0 && out > 1
			for _, id := range n.Next {
				// A target with one incoming flow cannot also be a duplicate.
				if t := nodes[id]; t.Kind != "timer" && t.Kind != "message" || incoming[id] != 1 {
					return nil, fmt.Errorf("%s: event gateway targets must be timer or message steps with no other incoming flow", n.ID)
				}
			}
		default:
			return nil, fmt.Errorf("%s: unsupported kind %q", n.ID, n.Kind)
		}
		if !valid {
			return nil, fmt.Errorf("%s: invalid degree (%d in, %d out)", n.ID, in, out)
		}
	}
	p := &Plan{Process: g.Process, Steps: []*Step{nodes[start]}}
	for i := 0; i < len(p.Steps); i++ {
		next := p.Steps[i].Next
		if b := p.Steps[i].Boundary; b != "" {
			next = append(slices.Clone(next), b)
		}
		for _, id := range next {
			incoming[id]--
			if incoming[id] == 0 {
				p.Steps = append(p.Steps, nodes[id])
			}
		}
	}
	if len(p.Steps) != len(nodes) {
		return nil, fmt.Errorf("cycle or unreachable nodes")
	}
	for _, n := range p.Steps {
		if n.Kind == "boundaryTimer" && n.NonInterrupting {
			if err := sidePath(n, nodes, g.Edges); err != nil {
				return nil, err
			}
		}
	}
	return p, nil
}

// sidePath checks the path a non-interrupting timer starts. It runs while
// the task continues, so it must not merge back into the main flow, and
// it must not write variables the main flow could read in either order.
func sidePath(b *Step, nodes map[string]*Step, edges []Edge) error {
	side := map[string]bool{b.ID: true}
	queue := []string{b.ID}
	for len(queue) > 0 {
		n := nodes[queue[0]]
		queue = queue[1:]
		next := n.Next
		if n.Boundary != "" {
			next = append(slices.Clone(next), n.Boundary)
		}
		for _, id := range next {
			if !side[id] {
				side[id] = true
				queue = append(queue, id)
			}
		}
	}
	for _, e := range edges {
		if side[e.Target] && !side[e.Source] {
			return fmt.Errorf("%s: the path of non-interrupting timer %s must end on its own and not merge at %s", e.ID, b.ID, e.Target)
		}
	}
	for id := range side {
		if n := nodes[id]; len(n.Outputs) > 0 || len(n.Results) > 0 || len(n.Form) > 0 {
			return fmt.Errorf("%s: steps after non-interrupting timer %s cannot write variables", id, b.ID)
		}
	}
	return nil
}
