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

// MultiInstance runs a task or call activity once per item, one after the
// other or all at once. The activity's results are those of each run; only
// OutputCollection reaches the process.
type MultiInstance struct {
	Sequential  bool
	Collection  string
	Item        string
	Cardinality string
	Zeebe       bool
	// OutputCollection is the array variable that gathers OutputElement, a
	// path into the results of each run, in item order. Runs that never
	// completed leave null.
	OutputCollection string `json:",omitempty"`
	OutputElement    string `json:",omitempty"`
	// Until ends the activity early once it holds after a run completes.
	Until *expression.Expression `json:",omitempty"`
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
	// Error is the code a boundaryError catches, empty for every code, or
	// the code an endEvent throws.
	Error string `json:",omitempty"`
	// At and After replace Seconds: the date and time a timer fires, or how
	// long it waits, as text or as a FEEL expression starting with =.
	At    string `json:",omitempty"`
	After string `json:",omitempty"`
	// Schedule starts the process by itself: a cycle such as R/PT1H, a cron
	// expression, or a date and time. Only the startEvent has one.
	Schedule string `json:",omitempty"`
	// Terminate makes an endEvent end everything else in its subprocess, or
	// in the process.
	Terminate bool `json:",omitempty"`
	// Escalation is the code a boundaryEscalation catches, empty for every
	// code, or the code a throwEscalation or an endEvent raises.
	Escalation string `json:",omitempty"`
	// Signal marks a message event that listens for, or a throwSignal or
	// endEvent that sends, a signal named by Message: everyone waiting for
	// it gets it, without a correlation key.
	Signal bool `json:",omitempty"`
	// Compensate names the step that undoes this activity. ForCompensation
	// marks that step: only compensation runs it.
	Compensate      string `json:",omitempty"`
	ForCompensation bool   `json:",omitempty"`
	// Compensates makes an endEvent undo completed activities, as a
	// compensate step does. Undo limits it to one activity or subprocess.
	Compensates bool   `json:",omitempty"`
	Undo        string `json:",omitempty"`
	// Part marks a callActivity that runs a part of its own process: a
	// subprocess repeated per item. Workflow.Parts holds it.
	Part bool `json:",omitempty"`
	// PropagateChild copies every variable of a called process that the
	// caller declares too, when the call has no output mapping.
	PropagateChild bool `json:",omitempty"`
	// AI configures a serviceTask the engine's own model worker runs.
	AI *AI `json:",omitempty"`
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

// AIWorker is the worker type of tasks the engine's model worker runs.
const AIWorker = "orvex.ai"

// AI declares a model call: its prompt, and through the step's results the
// shape its answer must have.
type AI struct {
	// Model is an alias of the host's model configuration. Empty uses the
	// first model the tenant may use.
	Model string `json:"model,omitempty"`
	// System and Prompt may read job inputs as {{path}}.
	System string `json:"system,omitempty"`
	Prompt string `json:"prompt"`
	// Fields narrows each result beyond its type.
	Fields      map[string]AIField `json:"fields,omitempty"`
	Temperature *float64           `json:"temperature,omitempty"`
	MaxTokens   int                `json:"maxTokens,omitempty"`
	// Repairs is how many more times the model is asked when its answer
	// does not fit, within one attempt. The default is 1.
	Repairs *int   `json:"repairs,omitempty"`
	Guard   *Guard `json:"guard,omitempty"`
}

// AIField describes one result of an AI task and limits its value.
type AIField struct {
	Description string `json:"description,omitempty"`
	Enum        []any  `json:"enum,omitempty"`
	Min         *int64 `json:"min,omitempty"`
	Max         *int64 `json:"max,omitempty"`
	MaxLength   int    `json:"maxLength,omitempty"`
}

// Guard checks the content that goes to and comes from the model. PII,
// Injection and Topics take off, block or review; PII also takes redact,
// and output checks retry.
type Guard struct {
	// PII looks for emails, phone, card and national ID numbers.
	PII string `json:"pii,omitempty"`
	// OutputPII is the same for the answer.
	OutputPII string `json:"outputPii,omitempty"`
	// Injection looks for text in the inputs that tries to change the
	// task's instructions.
	Injection string `json:"injection,omitempty"`
	// Deny lists regular expressions the answer must not match, and
	// OnDeny what to do when it does: block (default), retry or review.
	Deny   []string `json:"deny,omitempty"`
	OnDeny string   `json:"onDeny,omitempty"`
	// MaxInputChars refuses longer prompts.
	MaxInputChars int `json:"maxInputChars,omitempty"`
	// Hook also asks the host's guardrail service.
	Hook bool `json:"hook,omitempty"`
	// ReviewGroups and ReviewUsers decide what review sends to people.
	ReviewGroups []string `json:"reviewGroups,omitempty"`
	ReviewUsers  []string `json:"reviewUsers,omitempty"`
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
	// Steps are in topological order of the flows that do not loop back.
	Steps  []*Step
	Scopes []Scope `json:",omitempty"`
	// Cyclic marks a plan with at least one loop.
	Cyclic bool   `json:"-"`
	Loops  []Loop `json:"-"`
}

// Loop is a flow from From back to To, an earlier step every path to From
// passes through. Body holds To and every step on a path from To to From;
// a run of the loop runs them again.
type Loop struct {
	From, To string
	Body     []string
}

// Back reports whether the flow from one step to another loops back.
func (p *Plan) Back(from, to string) bool {
	for _, l := range p.Loops {
		if l.From == from && l.To == to {
			return true
		}
	}
	return false
}

type Workflow struct {
	Variables map[string]string
	Process   string
	Nodes     []Step
	Edges     []Edge
	Scopes    []Scope `json:",omitempty"`
	// Parts are the subprocesses that run once per item, each as an
	// instance of its own, by ID.
	Parts map[string]*Workflow `json:",omitempty"`
}

// Event reports whether a step is a boundary event or the trigger of an
// event subprocess: a timer, a message, a signal, an error or an
// escalation.
func (s *Step) Event() bool {
	return s.Kind == "boundaryTimer" || s.Kind == "boundaryMessage" || s.Raised()
}

// Raised reports whether a step catches what its scope raises. It has
// nothing to wait for from outside.
func (s *Step) Raised() bool { return s.Kind == "boundaryError" || s.Kind == "boundaryEscalation" }

// Timed reports whether a timer says when it fires.
func (s *Step) Timed() bool { return s.Seconds > 0 || s.At != "" || s.After != "" }

// Activity reports whether a step waits for work: a job, a person or a
// called process. Only activities take boundary events and repeat per item.
func (s *Step) Activity() bool {
	return s.Kind == "userTask" || s.Kind == "serviceTask" || s.Kind == "callActivity"
}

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

// VerifyTopology orders a workflow for Verify. It applies the same rules as
// Topology.
func (g *Workflow) VerifyTopology() (*Plan, error) {
	return g.topology(true)
}

func (g *Workflow) topology(bool) (*Plan, error) {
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
	undoes := map[string]bool{}
	for _, n := range nodes {
		if n.Scope != "" && scopes[n.Scope].ID == "" {
			return nil, fmt.Errorf("%s: unknown scope %q", n.ID, n.Scope)
		}
		if n.MultiInstance != nil && !n.Activity() {
			return nil, fmt.Errorf("%s: only a job, human or call step repeats per item", n.ID)
		}
		if n.Compensate != "" {
			h := nodes[n.Compensate]
			if h == nil || !h.ForCompensation || !n.Activity() || h.Compensate != "" {
				return nil, fmt.Errorf("%s: compensation needs a job, human or call step marked for it, got %q", n.ID, n.Compensate)
			}
			if undoes[h.ID] {
				return nil, fmt.Errorf("%s: one step cannot undo two activities", h.ID)
			}
			undoes[h.ID] = true
		}
		if n.ForCompensation && (!n.Activity() || n.MultiInstance != nil) {
			return nil, fmt.Errorf("%s: only a job, human or call step that runs once can compensate", n.ID)
		}
		if u := nodes[n.Undo]; n.Undo != "" && scopes[n.Undo].ID == "" && (u == nil || u.Compensate == "") {
			return nil, fmt.Errorf("%s: %q is not a subprocess or a step with compensation", n.ID, n.Undo)
		}
		if n.Schedule != "" && n.Kind != "startEvent" {
			return nil, fmt.Errorf("%s: only the start has a schedule", n.ID)
		}
		if n.Error != "" && n.Kind != "endEvent" && n.Kind != "boundaryError" {
			return nil, fmt.Errorf("%s: only error events and end events name an error", n.ID)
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
		if task.ForCompensation {
			return nil, fmt.Errorf("%s: a compensation step takes no boundary events", n.ID)
		}
		if n.Kind == "boundaryEscalation" {
			return nil, fmt.Errorf("%s: an escalation is caught at a subprocess that runs once, not at a task or a repeated subprocess", n.ID)
		}
		// BPMN only attaches boundary events to activities, not to events.
		if !task.Activity() {
			return nil, fmt.Errorf("%s: a task boundary must attach to a job, human or call step", n.ID)
		}
		parent := task.Scope
		if sc := scopes[parent]; sc.Task {
			parent = sc.Parent
		}
		if n.Scope != parent {
			return nil, fmt.Errorf("%s: boundary and task must share a scope", n.ID)
		}
		// A repeated task has one deadline for all its runs, not one each.
		if n.Kind == "boundaryTimer" && n.Repeat == 0 && task.Boundary == "" && task.MultiInstance == nil {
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
			if m.ID == n.ID || m.ID == sc.Exit || m.ForCompensation {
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
		case "task", "userTask", "serviceTask", "callActivity", "message", "businessRuleTask":
		case "throwSignal", "throwEscalation", "compensate":
		case "timer":
			valid = valid && n.Timed()
		case "boundaryTimer":
			// A boundary event is entered by its trigger alone.
			valid = in == 1 && out == 1 && n.Timed()
		case "boundaryEscalation":
			valid = in == 1 && out == 1
		case "boundaryMessage":
			valid = in == 1 && out == 1 && n.Message != ""
		case "boundaryError":
			valid = in == 1 && out == 1
			if n.NonInterrupting {
				return nil, fmt.Errorf("%s: an error event always interrupts", n.ID)
			}
		case "inclusiveGateway":
			valid = in > 0 && out > 0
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
		if n.ForCompensation {
			if valid = in == 0 && out == 0; valid && !undoes[n.ID] {
				return nil, fmt.Errorf("%s: no activity is compensated by this step", n.ID)
			}
		}
		if !valid {
			return nil, fmt.Errorf("%s: invalid degree (%d in, %d out)", n.ID, in, out)
		}
	}
	loops, err := findLoops(start, nodes, scopes)
	if err != nil {
		return nil, err
	}
	for _, l := range loops {
		// The flow back does not count towards the order of its target.
		incoming[l.To]--
		// A parallel or inclusive gateway with two flows in joins them, and
		// would wait for the flow back before the loop could start.
		if k := nodes[l.To].Kind; k == "parallelGateway" || k == "inclusiveGateway" {
			return nil, fmt.Errorf("%s: a loop cannot return into a %s, which would wait for it; return to a task or an exclusive gateway before it", l.To, k)
		}
	}
	p := &Plan{Process: g.Process, Steps: []*Step{nodes[start]}, Scopes: append(slices.Clone(g.Scopes), implicit...), Loops: loops, Cyclic: len(loops) > 0}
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
		// Ending a subprocess early leads to its exit without a flow.
		if exit := scopes[n.Scope].Exit; n.Kind == "endEvent" && n.Terminate && exit != "" {
			after[n.ID] = append(after[n.ID], exit)
			incoming[exit]++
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
	for _, t := range undoFirst(g, nodes, scopes, after) {
		after[t[0]] = append(after[t[0]], t[1])
		incoming[t[1]]++
	}
	for i := 0; i < len(p.Steps); i++ {
		next := slices.Concat(p.Steps[i].Next, after[p.Steps[i].ID])
		if b := p.Steps[i].Boundary; b != "" {
			next = append(next, b)
		}
		for _, id := range next {
			if p.Back(p.Steps[i].ID, id) {
				continue
			}
			incoming[id]--
			if incoming[id] == 0 {
				p.Steps = append(p.Steps, nodes[id])
			}
		}
	}
	for _, node := range g.Nodes {
		// Compensation steps are reached by no flow.
		if n := nodes[node.ID]; n.ForCompensation {
			p.Steps = append(p.Steps, n)
		}
	}
	if len(p.Steps) != len(nodes) {
		var missing []string
		for _, n := range g.Nodes {
			if !slices.Contains(p.Steps, nodes[n.ID]) {
				missing = append(missing, n.ID)
			}
		}
		return nil, fmt.Errorf("unreachable steps: %s", strings.Join(missing, ", "))
	}
	for _, n := range p.Steps {
		if n.Event() && n.NonInterrupting {
			if err := sidePath(n, nodes, scopes, g.Edges); err != nil {
				return nil, err
			}
		}
	}
	return p, nil
}

// undoFirst orders each activity with compensation before the steps that
// may compensate it, when no flow says so already: Verify must know what
// completed on another branch by then.
func undoFirst(g *Workflow, nodes map[string]*Step, scopes map[string]Scope, after map[string][]string) [][2]string {
	next := map[string][]string{}
	for id, n := range nodes {
		next[id] = append(slices.Clone(flows(n)), after[id]...)
	}
	reaches := func(from, to string) bool {
		seen := map[string]bool{}
		queue := []string{from}
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			if id == to {
				return true
			}
			if !seen[id] {
				seen[id] = true
				queue = append(queue, next[id]...)
			}
		}
		return false
	}
	var out [][2]string
	for _, a := range g.Nodes {
		if nodes[a.ID].Compensate == "" {
			continue
		}
		for _, t := range g.Nodes {
			if n := nodes[t.ID]; n.Kind != "compensate" && !n.Compensates || reaches(t.ID, a.ID) || reaches(a.ID, t.ID) {
				continue
			}
			next[a.ID] = append(next[a.ID], t.ID)
			out = append(out, [2]string{a.ID, t.ID})
		}
	}
	return out
}

// flows lists where a token may go from a step: its flows and its boundary.
func flows(n *Step) []string {
	if n.Boundary != "" {
		return append(slices.Clone(n.Next), n.Boundary)
	}
	return n.Next
}

// findLoops finds the flows that go back to an earlier step. Each must
// return to a step every path to its source passes through, in the same
// scope: a loop has one way in.
func findLoops(start string, nodes map[string]*Step, scopes map[string]Scope) ([]Loop, error) {
	ids := slices.Sorted(func(yield func(string) bool) {
		for id := range nodes {
			if !yield(id) {
				return
			}
		}
	})
	// The events of a scope start when the scope is entered: they follow
	// its entry, or the start for the events of the process.
	events := map[string][]string{}
	for _, id := range ids {
		n := nodes[id]
		if !n.Event() || nodes[n.AttachedTo] != nil {
			continue
		}
		entry := start
		if sc, ok := scopes[n.AttachedTo]; ok {
			entry = sc.Entry
		}
		events[entry] = append(events[entry], id)
	}
	succ := func(id string) []string {
		return slices.Concat(flows(nodes[id]), events[id])
	}
	roots := []string{start}
	preds := map[string][]string{}
	for _, id := range ids {
		for _, next := range succ(id) {
			preds[next] = append(preds[next], id)
		}
	}
	// Depth-first search: a flow to a step still on the stack goes back.
	state := map[string]int{} // 1 on the stack, 2 done
	var back [][2]string
	var order []string
	var visit func(string)
	visit = func(id string) {
		state[id] = 1
		for _, next := range succ(id) {
			switch state[next] {
			case 0:
				visit(next)
			case 1:
				back = append(back, [2]string{id, next})
			}
		}
		state[id] = 2
		order = append(order, id)
	}
	for _, r := range roots {
		if state[r] == 0 {
			visit(r)
		}
	}
	if len(back) == 0 {
		return nil, nil
	}
	// Dominators over the reachable steps, in reverse postorder.
	slices.Reverse(order)
	index := map[string]int{}
	for i, id := range order {
		index[id] = i
	}
	idom := map[string]string{}
	const top = "\x00"
	for _, r := range roots {
		idom[r] = top
	}
	intersect := func(a, b string) string {
		for a != b {
			for a != top && (b == top || index[a] > index[b]) {
				a = idom[a]
			}
			for b != top && (a == top || index[b] > index[a]) {
				b = idom[b]
			}
		}
		return a
	}
	for changed := true; changed; {
		changed = false
		for _, id := range order {
			if slices.Contains(roots, id) {
				continue
			}
			d := ""
			for _, p := range preds[id] {
				if _, ok := idom[p]; !ok {
					continue
				}
				if d == "" {
					d = p
				} else {
					d = intersect(p, d)
				}
			}
			if d != "" && idom[id] != d {
				idom[id], changed = d, true
			}
		}
	}
	dominates := func(a, b string) bool {
		for ; b != top && b != ""; b = idom[b] {
			if a == b {
				return true
			}
		}
		return false
	}
	// level is the scope a step belongs to, seen from outside: the entry
	// and exit of a subprocess sit in the scope around it.
	level := func(id string) string {
		sc := nodes[id].Scope
		for sc != "" && (scopes[sc].Entry == id || scopes[sc].Exit == id) {
			sc = scopes[sc].Parent
		}
		return sc
	}
	var loops []Loop
	for _, e := range back {
		from, to := e[0], e[1]
		if !dominates(to, from) {
			return nil, fmt.Errorf("%s: the flow back to %s enters a loop that has another way in; loop back to the step where the loop starts", from, to)
		}
		if level(from) != level(to) {
			return nil, fmt.Errorf("%s: a flow back to %s cannot cross a subprocess boundary", from, to)
		}
		body := map[string]bool{to: true}
		queue := []string{from}
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			if body[id] {
				continue
			}
			body[id] = true
			queue = append(queue, preds[id]...)
		}
		// Events of a scope entered inside the loop start again with it.
		for _, id := range ids {
			if body[id] {
				for _, e := range events[id] {
					body[e] = true
				}
			}
		}
		loops = append(loops, Loop{From: from, To: to, Body: slices.Sorted(func(yield func(string) bool) {
			for id := range body {
				if !yield(id) {
					return
				}
			}
		})})
	}
	return loops, nil
}

// sidePath checks the path a non-interrupting timer starts. It runs while
// the task continues, so it must not merge back into the main flow, and
// it must not write variables the main flow could read in either order.
func sidePath(b *Step, nodes map[string]*Step, scopes map[string]Scope, edges []Edge) error {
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
		if n := nodes[id]; n.MultiInstance != nil && n.MultiInstance.OutputCollection != "" || n.PropagateChild && !n.Part || len(n.Outputs) > 0 || len(n.Results) > 0 || len(n.Form) > 0 {
			return fmt.Errorf("%s: steps after non-interrupting event %s cannot write variables", id, b.ID)
		}
		if n := nodes[id]; n.Terminate && n.Scope != "" && !scopes[n.Scope].Event {
			return fmt.Errorf("%s: a path after non-interrupting event %s cannot terminate its subprocess", id, b.ID)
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
