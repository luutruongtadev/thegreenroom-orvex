package ir

import (
	"fmt"
	"slices"
	"strings"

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

// MultiInstance is the bounded task-loop profile implemented by Verify.
type MultiInstance struct {
	Sequential  bool
	Collection  string
	Item        string
	Cardinality string
	Zeebe       bool
}

type Step struct {
	MultiInstance *MultiInstance `json:",omitempty"`
	Binding
	ID      string
	Kind    string
	Name    string
	Worker  string
	Retries string
	Next    []string
	Seconds int64 `json:",omitempty"`
	// Repeat makes a non-interrupting timer fire again every Seconds: n
	// times in all, or until its task or scope ends when -1. Interrupting
	// timers fire once.
	Repeat  int    `json:",omitempty"`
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
	// Rules form the decision table of a businessRuleTask: the first rule
	// whose condition holds sets the results. The last has no condition.
	Rules []Rule `json:",omitempty"`
	// Unique rules come from a DMN table with hit policy UNIQUE: at most
	// one may match, and none matching is an error instead of a default.
	Unique bool `json:",omitempty"`
	// Decision and ResultVariable reference a DMN decision; workflow.Link
	// replaces them with Rules, Results and Outputs.
	Decision       string `json:",omitempty"`
	ResultVariable string `json:",omitempty"`
	// Scope is the innermost subprocess holding the step; empty for the
	// process. Event steps of an event subprocess belong to its scope.
	Scope string `json:",omitempty"`
	// Actions gate what an agent working on this job may do. The first
	// rule matching a requested tool decides; no match denies.
	Actions []ActionRule `json:",omitempty"`
	// Budget limits what one attempt of an agent job may spend.
	Budget *Budget `json:",omitempty"`
}

// Budget caps one attempt of an agent job. A zero field is no limit. The
// engine stops the job with an incident, without retries, once a cap is
// passed.
type Budget struct {
	// Tokens counts input and output tokens of reported activities.
	Tokens int64 `json:",omitempty"`
	// CostMicros is in millionths of the account currency.
	CostMicros int64 `json:",omitempty"`
	// ToolCalls counts reported activities of kind tool.
	ToolCalls int64 `json:",omitempty"`
	// Seconds runs from the first reported activity.
	Seconds int64 `json:",omitempty"`
}

// ActionRule decides an action an agent requests while it holds a job.
type ActionRule struct {
	// Tool is the exact tool name, or a prefix ending in "*". "*" alone
	// matches every tool.
	Tool string
	// Args declares the arguments the rule reads and their types. A
	// request missing one or sending another type is denied.
	Args map[string]string `json:",omitempty"`
	// When further restricts the rule. It sees the process variables and
	// args, an object of the request arguments.
	When *expression.Expression `json:",omitempty"`
	// Decision is allow, deny or approve. Approve waits for one of the
	// candidates to approve or reject the action.
	Decision        string
	CandidateGroups []string `json:",omitempty"`
	CandidateUsers  []string `json:",omitempty"`
}

// Scope is an embedded or event subprocess, flattened into the plan.
// Entry and Exit are the pass-through steps its start and end became.
// Events attach to a scope as boundaryTimer or boundaryMessage steps whose
// AttachedTo is the scope, or the process for process-level events.
type Scope struct {
	ID, Parent, Entry, Exit string
	// Event marks an event subprocess. Its trigger is an event of Parent.
	Event bool `json:",omitempty"`
	// Task marks the scope around one task that holds its boundary events
	// beyond the first timer. Entry is the task; it has no Exit.
	Task bool `json:",omitempty"`
}

// Rule is one row of a decision table.
type Rule struct {
	ID   string                 `json:",omitempty"`
	When *expression.Expression `json:",omitempty"`
	Then map[string]any
}

type Plan struct {
	Process string
	Steps   []*Step
	Scopes  []Scope `json:",omitempty"`
	Cyclic  bool    `json:"-"`
}

type Workflow struct {
	Variables map[string]string
	Process   string
	Nodes     []Step
	Edges     []Edge
	Scopes    []Scope `json:",omitempty"`
}

// Event reports whether a step is a boundaryTimer or boundaryMessage.
func (s *Step) Event() bool { return s.Kind == "boundaryTimer" || s.Kind == "boundaryMessage" }

// Within reports whether step id lies inside scope, following parents.
// The process scope contains every step.
func Within(scopes map[string]Scope, process string, inner, scope string) bool {
	if scope == process {
		return true
	}
	for inner != "" {
		if inner == scope {
			return true
		}
		inner = scopes[inner].Parent
	}
	return false
}

type Edge struct {
	Name               string `json:",omitempty"`
	ID, Source, Target string
	Condition          *expression.Expression
}

// Topology orders every step a token may reach, in topological order. It
// checks references, degrees, boundaries and side paths, not conditions;
// verify.Compile type-checks those. It does not select a route.
func (g *Workflow) Topology() (*Plan, error) {
	return g.topology(false)
}

// VerifyTopology also allows inclusive gateways, which only Verify simulates.
func (g *Workflow) VerifyTopology() (*Plan, error) {
	return g.topology(true)
}

func (g *Workflow) topology(allowCycles bool) (*Plan, error) {
	if strings.Contains(g.Process, "#") {
		return nil, fmt.Errorf("reserved # in process id")
	}
	nodes := make(map[string]*Step)
	start := ""
	for _, n := range g.Nodes {
		if strings.Contains(n.ID, "#") {
			return nil, fmt.Errorf("reserved # in id %q", n.ID)
		}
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
	scopes := map[string]Scope{}
	for _, sc := range g.Scopes {
		if strings.Contains(sc.ID, "#") {
			return nil, fmt.Errorf("reserved # in id %q", sc.ID)
		}
		if sc.ID == "" || sc.ID == g.Process || scopes[sc.ID].ID != "" || nodes[sc.ID] != nil {
			return nil, fmt.Errorf("empty or duplicate scope %q", sc.ID)
		}
		scopes[sc.ID] = sc
	}
	for _, sc := range g.Scopes {
		if sc.Parent != "" && scopes[sc.Parent].ID == "" {
			return nil, fmt.Errorf("%s: unknown parent scope %q", sc.ID, sc.Parent)
		}
		if !sc.Event && (nodes[sc.Entry] == nil || nodes[sc.Exit] == nil) {
			return nil, fmt.Errorf("%s: subprocess needs a start and an end", sc.ID)
		}
	}
	for _, n := range nodes {
		if n.Scope != "" && scopes[n.Scope].ID == "" {
			return nil, fmt.Errorf("%s: unknown scope %q", n.ID, n.Scope)
		}
	}
	// A task keeps its first fixed boundary timer on the task itself. Its
	// other boundaries, messages and repeating timers, are events of a
	// scope around the task alone, entered and left with it.
	var implicit []Scope
	for _, node := range g.Nodes {
		n := nodes[node.ID]
		task := nodes[n.AttachedTo]
		if !n.Event() || task == nil {
			continue
		}
		// BPMN only attaches boundary events to activities, not to events.
		if task.Kind != "userTask" && task.Kind != "serviceTask" {
			return nil, fmt.Errorf("%s: a task boundary must attach to a job or human step", n.ID)
		}
		parent := task.Scope
		if sc := scopes[parent]; sc.Task {
			parent = sc.Parent
		}
		if n.Scope != parent {
			return nil, fmt.Errorf("%s: boundary and task must share a scope", n.ID)
		}
		if n.Kind == "boundaryTimer" && n.Repeat == 0 && task.Boundary == "" {
			task.Boundary = n.ID
			continue
		}
		id := task.ID + ":boundary"
		if nodes[id] != nil || id == g.Process || (scopes[id].ID != "" && !scopes[id].Task) {
			return nil, fmt.Errorf("%s: conflicting boundary scope", id)
		}
		if scopes[id].ID == "" {
			sc := Scope{ID: id, Parent: task.Scope, Entry: task.ID, Task: true}
			scopes[id] = sc
			implicit = append(implicit, sc)
			task.Scope = id
		}
		n.AttachedTo = id
	}
	// Scope events run once every step they can interrupt has been
	// ordered, so Verify knows whether the scope outlived the deadline. A
	// boundary event also waits for the event subprocesses of its scope,
	// which it can interrupt too. The trigger of an event subprocess waits
	// only for the main flow: two event subprocesses never wait for each
	// other.
	after := map[string][]string{}
	order := map[string]int{}
	for _, node := range g.Nodes {
		n := nodes[node.ID]
		if !n.Event() || nodes[n.AttachedTo] != nil {
			continue
		}
		sc, ok := scopes[n.AttachedTo]
		if !ok && n.AttachedTo != g.Process || n.AttachedTo == "" {
			return nil, fmt.Errorf("%s: boundary must attach to a task, a subprocess or the process", n.ID)
		}
		if sc.Event {
			return nil, fmt.Errorf("%s: events cannot attach to an event subprocess", n.ID)
		}
		trigger := Trigger(scopes, g.Process, n)
		for _, m := range nodes {
			if m.ID == n.ID || m.ID == sc.Exit {
				continue
			}
			member := MainMember(scopes, g.Process, m, n.AttachedTo)
			if !trigger {
				member = Within(scopes, g.Process, m.Scope, n.AttachedTo)
			}
			if member {
				after[m.ID] = append(after[m.ID], n.ID)
				order[n.ID]++
			}
		}
	}

	if start == "" {
		return nil, fmt.Errorf("missing startEvent")
	}
	incoming := map[string]int{}
	for _, e := range g.Edges {
		src := nodes[e.Source]
		if src == nil || nodes[e.Target] == nil {
			return nil, fmt.Errorf("%s: invalid references %q -> %q", e.ID, e.Source, e.Target)
		}
		src.Next = append(src.Next, e.Target)
		incoming[e.Target]++
	}
	for _, n := range nodes {
		if n.Event() {
			// An event has no flow in; its trigger counts as one.
			incoming[n.ID]++
		}
	}
	for _, node := range g.Nodes {
		n := nodes[node.ID]
		in, out := incoming[n.ID], len(n.Next)
		// Any step but the start may be reached from several steps: whichever
		// arrives activates it, as an exclusive merge does in BPMN.
		valid := in >= 1 && out == 1
		switch n.Kind {
		case "startEvent":
			valid = in == 0 && out == 1
		case "endEvent":
			valid = in >= 1 && out == 0
		case "task", "userTask", "serviceTask", "message", "businessRuleTask":
		case "timer":
			valid = valid && n.Seconds > 0
		case "boundaryTimer":
			// A boundary event is entered by its trigger alone.
			valid = in == 1 && out == 1 && n.Seconds > 0
		case "boundaryMessage":
			valid = in == 1 && out == 1 && n.Message != ""
		case "inclusiveGateway":
			valid = allowCycles && in > 0 && out > 0
		case "exclusiveGateway":
			valid = in > 0 && out > 0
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
	p := &Plan{Process: g.Process, Steps: []*Step{nodes[start]}, Scopes: append(slices.Clone(g.Scopes), implicit...)}
	for _, node := range g.Nodes {
		n := nodes[node.ID]
		// Order a non-interrupting handler before the containing exit without
		// adding a flow that would activate an untaken handler.
		if sc := scopes[n.Scope]; n.Kind == "endEvent" && sc.Event {
			if exit := scopes[sc.Parent].Exit; exit != "" {
				after[n.ID] = append(after[n.ID], exit)
				incoming[exit]++
			}
		}
		if n.Event() && nodes[n.AttachedTo] == nil {
			// Scope events are not reached by a flow: they wait for the
			// steps of their scope instead of a trigger.
			incoming[n.ID] += order[n.ID] - 1
			if incoming[n.ID] == 0 {
				p.Steps = append(p.Steps, n)
			}
		}
	}
	for i := 0; i < len(p.Steps); i++ {
		next := slices.Concat(p.Steps[i].Next, after[p.Steps[i].ID])
		if b := p.Steps[i].Boundary; b != "" {
			next = append(next, b)
		}
		for _, id := range next {
			incoming[id]--
			if incoming[id] == 0 {
				p.Steps = append(p.Steps, nodes[id])
			}
		}
	}
	if len(p.Steps) != len(nodes) {
		// A flow that goes back to an earlier step loops: the engine and
		// Verify both run it as a single token moving step by step.
		return g.sequentialCycle(start, nodes)
	}
	for _, n := range p.Steps {
		if n.Event() && n.NonInterrupting {
			if err := sidePath(n, nodes, g.Edges); err != nil {
				return nil, err
			}
		}
	}
	return p, nil
}

// sequentialCycle orders a flow that loops. It holds one token at a time, so
// the topological ordering that subprocesses, joins and concurrent events
// need does not apply; the engine and Verify follow the flow step by step.
func (g *Workflow) sequentialCycle(start string, nodes map[string]*Step) (*Plan, error) {
	if len(g.Scopes) != 0 {
		return nil, fmt.Errorf("a flow with a loop cannot have subprocesses or boundary events yet (or a step is unreachable)")
	}
	p := &Plan{Process: g.Process, Steps: []*Step{nodes[start]}, Cyclic: true}
	seen := map[string]bool{start: true}
	for i := 0; i < len(p.Steps); i++ {
		n := p.Steps[i]
		switch n.Kind {
		case "startEvent", "endEvent", "task", "userTask", "serviceTask", "businessRuleTask", "exclusiveGateway", "timer", "message":
		default:
			return nil, fmt.Errorf("%s: a flow with a loop must run as a single token: no parallel, inclusive or event gateways and no boundary events yet", n.ID)
		}
		for _, next := range n.Next {
			if !seen[next] {
				seen[next] = true
				p.Steps = append(p.Steps, nodes[next])
			}
		}
	}
	if len(p.Steps) != len(nodes) {
		return nil, fmt.Errorf("unreachable steps")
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
			return fmt.Errorf("%s: the path of non-interrupting event %s must end on its own and not merge at %s", e.ID, b.ID, e.Target)
		}
	}
	for id := range side {
		if n := nodes[id]; len(n.Outputs) > 0 || len(n.Results) > 0 || len(n.Form) > 0 {
			return fmt.Errorf("%s: steps after non-interrupting event %s cannot write variables", id, b.ID)
		}
	}
	return nil
}

// MainMember reports whether a step belongs to scope outside any event
// subprocess nested in it: the steps a scope event of scope can cut short.
// Events attached to scope itself are not members.
func MainMember(scopes map[string]Scope, process string, s *Step, scope string) bool {
	if s.Event() && s.AttachedTo == scope {
		return false
	}
	for c := s.Scope; ; c = scopes[c].Parent {
		if c == scope || c == "" && scope == process {
			return true
		}
		if c == "" || scopes[c].Event {
			return false
		}
	}
}

// Trigger reports whether an event starts an event subprocess, rather
// than being a boundary event of its scope.
func Trigger(scopes map[string]Scope, process string, e *Step) bool {
	sc, ok := scopes[e.Scope]
	if !ok || !sc.Event {
		return false
	}
	parent := sc.Parent
	if parent == "" {
		parent = process
	}
	return parent == e.AttachedTo
}
