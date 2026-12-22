// Package verify compares two workflows using isolated, deterministic scenarios.
package verify

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/expression"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/feel"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/schedule"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/workflow"
)

var ErrMissingMock = errors.New("missing mock")

type Source struct {
	Format, Source string
	// Decisions holds the DMN documents the workflow's decisions call.
	Decisions []string `json:",omitempty"`
}
type Request struct {
	Before, After Source
	Suite         Suite
}
type Suite struct {
	Variables map[string]Declaration `json:",omitempty"`

	FailOnMappingChange bool
	FailOnChange        bool
	Domains             map[string][]any
	Types               map[string]string
	Cases               []Case
	Mocks               map[string]Mock
	Policies            []Policy
	// ActionCases check the action rules of job steps. FailOnActionChange
	// makes any case whose decision differs from before a violation.
	ActionCases        []ActionCase `json:",omitempty"`
	FailOnActionChange bool         `json:",omitempty"`
	// Evals score the answers of AI tasks. Answers holds recorded model
	// answers by request digest, so that they run without a model.
	Evals   []Eval            `json:",omitempty"`
	Answers map[string]string `json:",omitempty"`
}
type Case struct {
	Start        Nodes           `json:"start,omitempty"`
	Stop         Nodes           `json:"stop,omitempty"`
	StartOnly    string          `json:"startOnly,omitempty"`
	Mocks        map[string]Mock `json:"mocks,omitempty"`
	Assert       []string        `json:"assert,omitempty"`
	AssertBefore []string        `json:"assertBefore,omitempty"`
	Generated    bool            `json:"generated,omitempty"`
	Reason       string          `json:"reason,omitempty"`

	Expect    *Expected `json:",omitempty"`
	ID        string
	Variables map[string]any
	Now       int64
}
type VisitMock struct {
	Error   string `json:",omitempty"`
	Seconds int64
	Output  map[string]any
}
type Failure struct {
	Kind    string
	Seconds int64
}
type Mock struct {
	// Error makes the job, or the called process, end with this BPMN error
	// code instead of its output. ErrorMessage goes with it.
	Error        string    `json:",omitempty"`
	ErrorMessage string    `json:",omitempty"`
	Failures     []Failure `json:",omitempty"`
	// Visits overrides Seconds and Output for successive user or service tasks using this mock.
	// After the listed visits, the base mock applies.
	Visits []VisitMock `json:",omitempty"`
	// Additional message deliveries, in seconds from subscription creation.
	RepeatAt []int64 `json:",omitempty"`
	Seconds  int64
	Output   map[string]any
}

type TaskVisit struct {
	Step          string
	Input, Output map[string]any
}
type Trace struct {
	Flows     []string
	Waiting   []string
	Warnings  []string
	States    map[string]string
	Snapshots map[string]map[string]any `json:"-"`

	Executions []Execution
	Incident   string `json:",omitempty"`
	// Error is the code of a BPMN error nothing caught.
	Error      string      `json:",omitempty"`
	TaskVisits []TaskVisit `json:",omitempty"`
	Outputs    map[string]map[string]any
	Inputs     map[string]map[string]any
	Variables  map[string]any
	Path       []string
	Decisions  []string
	Now        int64
	Missing    []string
	// inner marks what ran inside repeated subprocesses.
	inner map[string]bool
	// visits counts the mocks used, to go on with in the next run of a
	// repeated subprocess.
	visits map[string]int
}
type Result struct {
	Status         string
	FailedElements []string
	Start, Stop    Nodes
	VariablesUsed  map[string]any
	Origins        map[string]string
	Asserts        []Assertion
	BeforeSkipped  bool

	ID                      string
	Before, After           Trace
	Changed, MappingChanged bool
}
type Report struct {
	Status          string
	Impacts         []Impact
	CaseDetails     []CaseDetail `json:"cases"`
	Metrics         Metrics      `json:"coverage"`
	ChangedCoverage Measure      `json:"changedCoverage"`
	Generated       int          `json:"generated"`
	Summary         string       `json:"summary"`

	Coverage                            map[string]Coverage
	Differences                         []Difference
	Changed, Violations, MappingChanges int
	Cases                               []Result
	Findings                            []Finding
	Scope                               string
	Untested                            map[string][]string

	// Actions reports the suite's action cases. ActionChanges counts the
	// calls whose decision differs, ActionLoosened those that were blocked
	// or sent for approval before and now get through or skip approval.
	Actions                       []ActionResult `json:",omitempty"`
	ActionChanges, ActionLoosened int            `json:",omitempty"`
	// Evals reports the scores of AI tasks.
	Evals []EvalResult `json:",omitempty"`
}
type route struct {
	ir.Edge
	test expression.Condition
}
type Program struct {
	previewWarnings []string
	scenario        Case

	captureVisits bool
	checkpoints   map[string][]Policy
	Types         map[string]string
	paths         map[string][]string
	joins         map[string][]string
	nodes         map[string]*ir.Step
	// inner holds what one run of a repeated task does; the plan's step
	// writes only the output collection. until holds its end condition.
	inner map[string]*ir.Step
	// exprs holds the compiled FEEL of mappings, by source. now is the
	// clock they read.
	exprs  map[string]*feel.Expr
	now    int64
	until  map[string]expression.Condition
	Degree map[string]int
	plan   *ir.Plan
	routes map[string][]route
	// rules holds the compiled rows of each decision table.
	rules map[string][]route
	// actions holds the compiled action rules of each job.
	actions map[string][]actionRule
	// Subprocess scopes, the events attached to each scope or to the
	// process, and the steps that enter and leave each subprocess.
	scopeMap map[string]ir.Scope
	events   map[string][]*ir.Step
	opens    map[string]string
	closes   map[string]string
	trigger  map[string]*ir.Step
	// terminates lists the ends that end each scope or the process early.
	terminates map[string][]*ir.Step
	// parts are the repeated subprocesses, by ID, each run on its own.
	parts map[string]Program
	// visits are the mocks used before this program started, see Trace.
	visits map[string]int
}

// CompileSuite compiles a source with the declarations of a suite.
func CompileSuite(src Source, s Suite) (Program, error) {
	s, err := declarations(s)
	if err != nil {
		return Program{}, err
	}
	types := map[string]string{"now": "int"}
	maps.Copy(types, s.Types)
	return compile(src, types, true)
}

func Compile(src Source, types map[string]string) (Program, error) {
	return compile(src, types, false)
}

func compile(src Source, types map[string]string, simulateCycles bool) (Program, error) {
	var warnings []string
	var g *ir.Workflow
	var err error
	if simulateCycles {
		g, err = workflow.ParseForVerify(strings.NewReader(src.Source), src.Format, src.Decisions, types, &warnings)
	} else {
		g, err = workflow.ParseWith(strings.NewReader(src.Source), src.Format, src.Decisions, types)
	}
	if err != nil {
		return Program{}, err
	}
	m, err := compileGraph(g, types, warnings, simulateCycles)
	if err != nil {
		return Program{}, err
	}
	for _, id := range slices.Sorted(maps.Keys(g.Parts)) {
		g.Parts[id].Variables = g.Variables
		part, err := compileGraph(g.Parts[id], types, nil, simulateCycles)
		if err != nil {
			return Program{}, fmt.Errorf("subprocess %s: %w", id, err)
		}
		m.parts[id] = part
	}
	for _, part := range m.parts {
		// A part may repeat a part of its own.
		maps.Copy(part.parts, m.parts)
	}
	return m, nil
}

func compileGraph(g *ir.Workflow, types map[string]string, warnings []string, simulateCycles bool) (Program, error) {
	var p *ir.Plan
	var err error
	if simulateCycles {
		p, err = g.VerifyTopology()
	} else {
		p, err = g.Topology()
	}
	if err != nil {
		return Program{}, err
	}
	schema := map[string]string{}
	maps.Copy(schema, types)
	for k, t := range g.Variables {
		if k == "now" || schema[k] != "" && schema[k] != t {
			return Program{}, fmt.Errorf("conflicting declaration %s", k)
		}
		schema[k] = t
	}
	if err := Schema(schema); err != nil {
		return Program{}, err
	}
	types = schema
	m := Program{previewWarnings: warnings, plan: p, routes: map[string][]route{}, rules: map[string][]route{}, Types: types, Degree: map[string]int{}}
	m.scopeMap, m.events, m.opens, m.closes, m.trigger = map[string]ir.Scope{}, map[string][]*ir.Step{}, map[string]string{}, map[string]string{}, map[string]*ir.Step{}
	for _, sc := range p.Scopes {
		m.scopeMap[sc.ID] = sc
		if !sc.Event {
			m.opens[sc.Entry] = sc.ID
		}
		if sc.Exit != "" {
			m.closes[sc.Exit] = sc.ID
		}
	}
	m.exprs, m.parts, m.terminates = map[string]*feel.Expr{}, map[string]Program{}, map[string][]*ir.Step{}
	for _, s := range p.Steps {
		if s.Terminate {
			scope := s.Scope
			if scope == "" {
				scope = p.Process
			}
			m.terminates[scope] = append(m.terminates[scope], s)
		}
		if s.Schedule != "" {
			if _, err := schedule.Parse(s.Schedule); err != nil {
				return Program{}, fmt.Errorf("%s: %w", s.ID, err)
			}
		}
	}
	m.inner, m.until = map[string]*ir.Step{}, map[string]expression.Condition{}
	for _, s := range p.Steps {
		callResults(s, types)
		if s.MultiInstance != nil {
			m.repeat(s)
		}
	}
	if err := m.scopes(); err != nil {
		return Program{}, err
	}
	seenBoundary := map[[2]string]bool{}
	for _, s := range p.Steps {
		if s.Event() && m.nodes[s.AttachedTo] == nil {
			m.events[s.AttachedTo] = append(m.events[s.AttachedTo], s)
			if ir.Trigger(m.scopeMap, p.Process, s) {
				m.trigger[s.Scope] = s
			} else if s.Kind == "boundaryMessage" {
				key := [2]string{s.AttachedTo, s.Message}
				if s.Signal {
					key[0] += "\x00signal"
				}
				if seenBoundary[key] {
					return Program{}, fmt.Errorf("%s: duplicate boundary message %q", s.AttachedTo, s.Message)
				}
				seenBoundary[key] = true
			}
			if s.Raised() {
				key := [2]string{s.AttachedTo + "\x00" + s.Kind, s.Error + s.Escalation}
				if seenBoundary[key] {
					return Program{}, fmt.Errorf("%s: two events catch the same code %q", s.AttachedTo, s.Error+s.Escalation)
				}
				seenBoundary[key] = true
			}
		}
	}
	for _, e := range g.Edges {
		r := route{Edge: e}
		if x := e.Condition; x != nil {
			r.test, err = (expression.Compiler{}).CompileCondition(*x, types)
			if err != nil {
				return Program{}, fmt.Errorf("%s/%s at %d:%d (%s): %w", e.Source, e.ID, x.Line, x.Column, x.Language, err)
			}
		}
		m.routes[e.Source] = append(m.routes[e.Source], r)
	}
	for _, s := range p.Steps {
		if simulateCycles && s.Repeat != 0 {
			return Program{}, fmt.Errorf("%s: repeating timers unsupported in Verify", s.ID)
		}
		if s.MultiInstance != nil {
			if err := m.validateMultiInstance(s, types); err != nil {
				return Program{}, fmt.Errorf("%s: %w", s.ID, err)
			}
		}
		if err := checkBinding(s, types); err != nil {
			return Program{}, fmt.Errorf("%s: %w", s.ID, err)
		}
		if s.MultiInstance == nil {
			if err := m.compute(s, types); err != nil {
				return Program{}, fmt.Errorf("%s: %w", s.ID, err)
			}
		}
		job := *m.Body(s)
		job.MultiInstance = s.MultiInstance
		if err := checkAI(&job, types); err != nil {
			return Program{}, fmt.Errorf("%s: %w", s.ID, err)
		}
		if err := checkBudget(s); err != nil {
			return Program{}, err
		}
		if err := m.compileActions(s, types); err != nil {
			return Program{}, err
		}
		for i, rule := range s.Rules {
			r := route{Edge: ir.Edge{ID: fmt.Sprintf("%s.rules[%d]", s.ID, i), Source: s.ID}}
			if x := rule.When; x != nil {
				r.test, err = (expression.Compiler{}).CompileCondition(*x, types)
				if err != nil {
					return Program{}, fmt.Errorf("%s at %d:%d (%s): %w", r.ID, x.Line, x.Column, x.Language, err)
				}
			}
			m.rules[s.ID] = append(m.rules[s.ID], r)
		}
		rs := m.routes[s.ID]
		choice := (s.Kind == "exclusiveGateway" || s.Kind == "inclusiveGateway") && len(rs) > 1
		fallback := -1
		for i, r := range rs {
			if !choice && r.test != nil {
				return Program{}, fmt.Errorf("%s: conditions require a splitting exclusive gateway", s.ID)
			}
			if choice && r.ID == s.Default {
				if r.test != nil {
					return Program{}, fmt.Errorf("%s: conditional default", s.ID)
				}
				fallback = i
			} else if choice && r.test == nil {
				return Program{}, fmt.Errorf("%s: missing condition", r.ID)
			}
		}
		if choice {
			if fallback < 0 && s.Kind == "inclusiveGateway" {
				continue
			}
			if fallback < 0 {
				return Program{}, fmt.Errorf("%s: explicit default required", s.ID)
			}
			def := rs[fallback]
			copy(rs[fallback:], rs[fallback+1:])
			rs[len(rs)-1] = def
		}
	}
	return m, nil
}

// Non-interrupting branches are disjoint and read-only. Simulate each
// additional delivery against the same main path at its own arrival time.
// This also suppresses messages arriving after cancellation or completion.
func (m Program) run(ctx context.Context, vars map[string]any, now int64, mocks map[string]Mock) (Trace, error) {
	t, err := m.runOnce(ctx, vars, now, mocks)
	if err != nil {
		return t, err
	}
	for _, event := range m.plan.Steps {
		if event.Kind != "boundaryMessage" || !event.NonInterrupting || len(mocks[event.Message].RepeatAt) == 0 {
			continue
		}
		side := map[string]bool{event.ID: true}
		decisions := map[string]bool{}
		for _, s := range m.plan.Steps {
			if !side[s.ID] {
				continue
			}
			for _, r := range m.routes[s.ID] {
				side[r.Target] = true
				decisions[r.ID] = true
			}
		}
		repeat := maps.Clone(mocks)
		mock := mocks[event.Message]
		for _, sec := range mock.RepeatAt {
			if err := ctx.Err(); err != nil {
				return t, err
			}
			mock.Seconds = sec
			repeat[event.Message] = mock
			next, err := m.runOnce(ctx, vars, now, repeat)
			if err != nil {
				return t, err
			}
			if !slices.Contains(next.Path, event.ID) {
				continue
			}
			for _, issue := range next.Missing {
				if !slices.Contains(t.Missing, issue) {
					t.Missing = append(t.Missing, issue)
				}
			}
			if side[next.Incident] {
				t.Incident = next.Incident
			}
			for _, id := range next.Path {
				if side[id] {
					t.Path = append(t.Path, id)
				}
			}
			for _, e := range next.Executions {
				if side[e.Step] {
					t.Executions = append(t.Executions, e)
				}
			}
			for _, id := range next.Flows {
				if decisions[id] {
					t.Flows = append(t.Flows, id)
				}
			}
			for _, id := range next.Decisions {
				if decisions[id] {
					t.Decisions = append(t.Decisions, id)
				}
			}
			maps.Copy(t.Snapshots, next.Snapshots)
			t.Now = max(t.Now, next.Now)
		}
	}
	return t, nil
}

const cyclicStepLimit = 1000

func (m Program) runOnce(ctx context.Context, vars map[string]any, now int64, mocks map[string]Mock) (Trace, error) {
	thrown := map[string]int64{}
	for range maxRestarts {
		t, err := m.runThrown(ctx, vars, now, mocks, thrown)
		if !errors.Is(err, errRestart) {
			return t, err
		}
	}
	return Trace{}, fmt.Errorf("the events of this case keep interrupting each other")
}

// maxRestarts bounds the runs that find out when a case throws.
const maxRestarts = 1000

var errRestart = errors.New("restart")

// runThrown runs once knowing when errors and escalations are thrown and
// scopes terminated. A step sweep cannot tell that a later step throws
// while an earlier one still runs, so the first one found restarts the run
// with its time known, which then cuts short what it interrupts. Each
// restart finds an earlier one, drops one that no longer happens, or ends.
func (m Program) runThrown(ctx context.Context, vars map[string]any, now int64, mocks map[string]Mock, thrown map[string]int64) (Trace, error) {
	t := Trace{Warnings: slices.Clone(m.previewWarnings), Now: now, Outputs: map[string]map[string]any{}, Inputs: map[string]map[string]any{}}
	vars = maps.Clone(vars)
	delete(vars, "now")
	branches := Branches{}
	ready := map[string]int{}
	clocks := map[string]int64{}
	t.Path = []string{}
	t.Snapshots = map[string]map[string]any{}
	// Steps after a non-interrupting event see the variables from when the
	// event fired. Compile keeps them from writing variables.
	side := map[string]map[string]any{}
	// Scope events fire at a deadline set when their scope is entered.
	c := clock{deadline: map[string]int64{}, fired: map[string]bool{}, ready: ready, clocks: clocks, side: side,
		thrown: thrown, entries: map[string]int{}, raised: map[string]map[string]any{}, seen: map[string]bool{}}
	if err := m.arm(m.plan.Process, now, vars, mocks, c); err != nil {
		return t, err
	}
	if err := m.place(&t, c, branches, vars, now, mocks); err != nil {
		return t, err
	}
	indices := make(map[string]int, len(m.plan.Steps))
	for i, s := range m.plan.Steps {
		indices[s.ID] = i
	}
	// done marks the steps run in this round of every loop around them. A
	// flow back clears the body of its loop and resumes the sweep there.
	done := map[string]bool{}
	visits := maps.Clone(m.visits)
	if visits == nil {
		visits = map[string]int{}
	}
	t.visits = visits
	instances := 0
	// completed logs the activities compensation can undo.
	var completed []finished
	for index := 0; index < len(m.plan.Steps); index++ {
		s := m.plan.Steps[index]
		if done[s.ID] || ready[s.ID] == 0 || s.Kind == "parallelGateway" && ready[s.ID] != m.Degree[s.ID] {
			continue
		}
		done[s.ID] = true
		if m.matches(m.scenario.Stop, s.ID) {
			t.Waiting = append(t.Waiting, s.ID)
			t.Now = max(t.Now, clocks[s.ID])
			break
		}
		if m.plan.Cyclic {
			if err := ctx.Err(); err != nil {
				return t, err
			}
			if len(t.Path) >= cyclicStepLimit {
				return t, fmt.Errorf("%s: cyclic Verify run exceeded %d step visits", s.ID, cyclicStepLimit)
			}
		}
		t.Path = append(t.Path, s.ID)
		local := m.Enter(s, vars, branches)
		snapshot, onSide := side[s.ID]
		if onSide {
			local = snapshot
		}
		at := clocks[s.ID]
		m.now = at
		if sc := m.opens[s.ID]; sc != "" {
			if err := m.arm(sc, at, local, mocks, c); err != nil {
				return t, err
			}
		}
		for _, policy := range m.checkpoints[s.ID] {
			t.checkVariables(s.ID, local, policy.Variables)
		}
		exec := Execution{Step: s.ID, Kind: s.Kind, Worker: s.Worker, Started: at}
		incident := false
		var duration int64
		if s.Kind == "timer" {
			var err error
			if duration, err = m.Delay(s, local, at); err != nil {
				return t, err
			}
		}
		// raiser is the step an error comes from: s or a step undoing it.
		raiser := s
		var undone []undoing
		targets := s.Next
		// output is what the step writes once it completes in time.
		var output map[string]any
		var remind *ir.Step
		var limit int64
		writes := false
		var raised *raisedError
		if s.Kind == "endEvent" && s.Error != "" {
			raised = &raisedError{code: s.Error}
		}
		skipped := false
		runs := len(t.Executions)
		var refused error
		if s.Event() {
			// The wait was counted on the task or scope it interrupts.
			duration = 0
			if s.Raised() && !onSide {
				output, writes = declared(s, c.raised[s.ID]), true
			}
			if s.Kind == "boundaryMessage" && !onSide {
				output, writes = mocks[s.Message].Output, true
			}
		}
		if s.MultiInstance != nil {
			previous := instances
			r, err := m.runMultiInstance(ctx, &t, s, local, at, mocks, visits, &instances)
			if err != nil {
				return t, fmt.Errorf("%s: %w", s.ID, err)
			}
			duration, incident, raised, refused = r.duration, r.incident, r.raised, r.refused
			if !onSide {
				output, writes = r.output, s.Results != nil
			}
			if skipped = instances == previous; skipped {
				t.Path = t.Path[:len(t.Path)-1]
			}
		} else if s.Activity() || s.Kind == "message" {
			var err error
			if s.Kind == "message" {
				if !s.Signal {
					if _, err = m.Correlation(s, local); err != nil {
						return t, err
					}
				}
			} else {
				input, assignee, err := m.Input(s, local)
				exec.Assignee = assignee
				if err != nil {
					return t, fmt.Errorf("%s: %w", s.ID, err)
				}
				t.Inputs[s.ID] = input
			}
			mock, err := m.taskMock(s, mocks, visits)
			if err != nil {
				return t, err
			}
			duration = mock.Seconds
			if s.Kind == "serviceTask" {
				duration, exec.Attempts, incident, err = simulateAttempts(s, mock)
				if err != nil {
					return t, err
				}
			}
			if s.Kind != "message" && mock.Error != "" && !incident {
				raised = &raisedError{mock.Error, mock.ErrorMessage, mock.Output}
			}
			// A task still running when its boundary timer fires is
			// interrupted: its output is discarded and the timer path runs.
			b := m.nodes[s.Boundary]
			if b != nil {
				if limit, err = m.Delay(b, local, at); err != nil {
					return t, err
				}
			}
			if b != nil && duration > limit && b.NonInterrupting {
				// The timer starts its side path; the task carries on,
				// unless a scope event cuts it before the timer fires.
				remind = b
				b = nil
			}
			if b != nil && duration > limit {
				duration = limit
				incident, raised = false, nil
				exec.Interrupted = true
				targets = []string{b.ID}
			} else if !onSide && raised == nil {
				// Side steps never write variables.
				output, writes = mock.Output, true
				if s.Kind == "callActivity" {
					output = m.ChildOutput(s, mock.Output)
				}
			}
		}
		if s.Kind == "compensate" || s.Compensates {
			var err error
			if undone, duration, err = m.undo(s, completed, at, mocks, visits); err != nil {
				return t, err
			}
		}
		if s.Kind == "throwSignal" || s.Kind == "endEvent" && s.Signal {
			// Who listens is outside the case: a mock says when a signal
			// this workflow waits for arrives.
			input, err := m.Sends(s, local)
			if err != nil {
				return t, err
			}
			t.Inputs[s.ID] = input
		}
		if at > math.MaxInt64-duration {
			return t, fmt.Errorf("clock overflow")
		}
		// A step of a subprocess still running when an interrupting event
		// of the scope fires is cut short: no output, no next step.
		cut, cutAt := m.cut(s, at+duration, local, c)
		if remind != nil && at+limit < cutAt {
			ready[remind.ID]++
			clocks[remind.ID] = at + limit
			side[remind.ID] = maps.Clone(local)
		}
		exec.Finished = at + duration
		if cut {
			exec.Finished = cutAt
			exec.Interrupted = true
		}
		if incident {
			exec.Interrupted = true
		}
		if s.MultiInstance == nil {
			if raised != nil {
				exec.Interrupted = true
			}
			t.Executions = append(t.Executions, exec)
		} else if cut {
			t.Executions = append(t.Executions[:runs], cutRuns(t.Executions[runs:], cutAt)...)
		}
		for _, u := range undone {
			if u.exec.Started >= cutAt {
				break
			}
			h := m.nodes[u.exec.Step]
			input, assignee, err := m.Input(h, vars)
			if err != nil {
				return t, fmt.Errorf("%s: %w", h.ID, err)
			}
			t.Path, t.Inputs[h.ID], u.exec.Assignee = append(t.Path, h.ID), input, assignee
			if cut && u.exec.Finished > cutAt {
				u.exec.Finished, u.exec.Interrupted = cutAt, true
			} else if u.incident || u.raised != nil {
				raiser, incident, raised, u.exec.Interrupted = h, u.incident, u.raised, true
			} else {
				out := u.mock.Output
				if h.Kind == "callActivity" {
					out = m.ChildOutput(h, out)
				}
				if vars, err = m.Commit(h, vars, out, branches); err != nil {
					return t, fmt.Errorf("%s: %w", h.ID, err)
				}
				t.Outputs[h.ID] = m.projected(h, vars, out)
			}
			t.Executions = append(t.Executions, u.exec)
		}
		completed = slices.DeleteFunc(completed, func(f finished) bool {
			return slices.ContainsFunc(undone, func(u undoing) bool { return u.of == f })
		})
		if cut {
			continue
		}
		if refused != nil {
			return t, fmt.Errorf("%s: %w", s.ID, refused)
		}
		if incident {
			t.Incident = raiser.ID
			t.Now = max(t.Now, exec.Finished)
			t.Variables = vars
			return t, nil
		}
		if raised != nil {
			at += duration
			t.Now = max(t.Now, at)
			// The error of a step that undoes comes from where undoing began.
			e := m.catcher(s, "boundaryError", raised.code)
			if e == nil {
				t.Incident, t.Error, t.Variables = raiser.ID, raised.code, vars
				return t, nil
			}
			if !c.known(c.entry(e), at) {
				return t, errRestart
			}
			m.catch(e, at, raised.values(), c)
			continue
		}
		if s.Kind == "businessRuleTask" {
			out, rule, err := m.Decide(ctx, s.ID, local, at)
			if err != nil {
				return t, err
			}
			t.Decisions = append(t.Decisions, rule)
			output, writes = out, true
		}
		var projected map[string]any
		if writes {
			var err error
			if vars, err = m.Commit(s, vars, output, branches); err != nil {
				return t, fmt.Errorf("%s: %w", s.ID, err)
			}
			projected = m.projected(s, vars, output)
			t.Outputs[s.ID] = projected
		}
		if s.MultiInstance == nil && m.captureVisits && (s.Kind == "userTask" || s.Kind == "serviceTask" || s.Kind == "businessRuleTask" || s.Kind == "message") {
			t.TaskVisits = append(t.TaskVisits, TaskVisit{Step: s.ID, Input: t.Inputs[s.ID], Output: projected})
		}
		if !exec.Interrupted && (len(m.scenario.Assert) > 0 || len(m.scenario.AssertBefore) > 0) {
			snap := vars
			if path := m.paths[s.ID]; len(path) > 0 {
				snap = branches[path[len(path)-1]]
			}
			if onSide {
				snap = local
			}
			t.Snapshots[s.ID] = snap
		}
		at += duration
		if sc := m.scopeMap[s.Scope]; s.Kind == "endEvent" && sc.Event {
			if exit := m.scopeMap[sc.Parent].Exit; exit != "" {
				clocks[exit] = max(clocks[exit], at)
			}
		}
		t.Now = max(at, t.Now)
		if s.Compensate != "" && !skipped && !exec.Interrupted {
			completed = append(completed, finished{len(completed), s.ID, at})
		}
		if e := m.escalated(s); e != nil {
			switch {
			case !e.NonInterrupting:
				if !c.known(c.entry(e), at) {
					return t, errRestart
				}
				m.catch(e, at, EscalationValues(s.Escalation), c)
				continue
			case c.fired[e.ID]:
				return t, fmt.Errorf("%s: Verify runs non-interrupting event %s once per case, it is escalated to again", s.ID, e.ID)
			default:
				c.fired[e.ID] = true
				ready[e.ID]++
				clocks[e.ID] = at
				side[e.ID] = maps.Clone(local)
			}
		}
		if s.Terminate {
			scope := s.Scope
			if scope == "" {
				scope = m.plan.Process
			}
			if !c.known(c.end(s, scope), at) {
				return t, errRestart
			}
			if exit := m.scopeMap[scope].Exit; exit != "" {
				ready[exit]++
				clocks[exit] = at
			}
		}
		if s.Kind == "eventBasedGateway" {
			winner, err := m.race(s, local, at, mocks)
			if err != nil {
				return t, err
			}
			t.Decisions = append(t.Decisions, m.Route(s.ID, winner))
			targets = []string{winner}
		}
		if s.Kind == "inclusiveGateway" && len(m.routes[s.ID]) > 1 {
			data := maps.Clone(local)
			data["now"] = at
			var flows []string
			var err error
			if targets, flows, err = m.Inclusive(ctx, s.ID, data); err != nil {
				return t, err
			}
			t.Decisions = append(t.Decisions, flows...)
			t.Flows = append(t.Flows, flows...)
		}
		if s.Kind == "exclusiveGateway" {
			local = maps.Clone(local)
			local["now"] = at
			next, decision, err := m.Next(ctx, s.ID, local)
			if err != nil {
				return t, err
			}
			if decision != "" {
				t.Decisions = append(t.Decisions, decision)
			}
			targets = []string{next}
		}
		if s.Kind != "inclusiveGateway" || len(m.routes[s.ID]) <= 1 {
			for _, target := range targets {
				flow := m.Route(s.ID, target)
				if len(m.routes[s.ID]) > 1 && (s.Kind == "exclusiveGateway" || s.Kind == "eventBasedGateway") {
					flow = t.Decisions[len(t.Decisions)-1]
				}
				if flow != "" {
					t.Flows = append(t.Flows, flow)
				}
			}
		}
		resume := -1
		for _, id := range targets {
			if m.plan.Back(s.ID, id) {
				for _, l := range m.plan.Loops {
					if l.From != s.ID || l.To != id {
						continue
					}
					for _, b := range l.Body {
						delete(done, b)
						delete(ready, b)
						delete(clocks, b)
						delete(c.fired, b)
						delete(c.deadline, b)
					}
				}
				ready[id], clocks[id] = 1, at
				if onSide {
					side[id] = snapshot
				}
				if resume < 0 || indices[id] < resume {
					resume = indices[id]
				}
				continue
			}
			if onSide {
				side[id] = snapshot
			}
			ready[id]++
			if prev, ok := clocks[id]; !ok || prev < at {
				clocks[id] = at
			}
		}
		if resume >= 0 {
			index = resume - 1
		}
	}
	t.Variables = vars
	stale := false
	for key := range thrown {
		if !c.seen[key] {
			// Something that now happens earlier prevented it.
			delete(thrown, key)
			stale = true
		}
	}
	if stale {
		return t, errRestart
	}
	return t, nil
}

// clock tracks scope events during a run.
type clock struct {
	deadline map[string]int64
	fired    map[string]bool
	ready    map[string]int
	clocks   map[string]int64
	side     map[string]map[string]any
	// thrown holds when each error or escalation event catches and each
	// terminate end is reached, by entry of its scope, and seen those this
	// run came to; raised holds what was thrown.
	thrown  map[string]int64
	seen    map[string]bool
	entries map[string]int
	raised  map[string]map[string]any
}

func (c clock) entry(e *ir.Step) string { return c.end(e, e.AttachedTo) }
func (c clock) end(s *ir.Step, scope string) string {
	return fmt.Sprintf("%s@%d", s.ID, c.entries[scope])
}

// known records that key happens at a time. It reports false when this run
// did not expect it so early.
func (c clock) known(key string, at int64) bool {
	c.seen[key] = true
	if known, ok := c.thrown[key]; ok && known <= at {
		return true
	}
	c.thrown[key] = at
	return false
}

// catch starts the path of the event that caught something thrown at a time.
func (m Program) catch(e *ir.Step, at int64, values map[string]any, c clock) {
	if !m.Trigger(e.ID) {
		delete(c.ready, m.scopeMap[e.AttachedTo].Exit)
	}
	c.raised[e.ID] = values
	if !c.fired[e.ID] {
		c.fired[e.ID] = true
		c.ready[e.ID]++
		c.clocks[e.ID] = at
	}
}

// arm sets when the events of a scope fire: a timer after its seconds and
// a message after its mock's seconds. A message without a mock never comes.
func (m Program) arm(scope string, at int64, vars map[string]any, mocks map[string]Mock, c clock) error {
	c.entries[scope]++
	for _, e := range m.events[scope] {
		if e.Raised() {
			if at, ok := c.thrown[c.entry(e)]; ok {
				c.deadline[e.ID] = at
			}
			continue
		}
		var delay int64
		if e.Kind == "boundaryMessage" {
			mock, ok := mocks[e.Message]
			if !ok {
				continue
			}
			delay = mock.Seconds
		} else {
			var err error
			if delay, err = m.Delay(e, vars, at); err != nil {
				return err
			}
		}
		if at <= math.MaxInt64-delay {
			c.deadline[e.ID] = at + delay
		}
	}
	return nil
}

// cut applies the events of every scope holding s to a step that would
// finish at finish. The earliest interrupting event that fires before
// then cuts the step and starts its own path. Non-interrupting events that
// fire earlier start their side paths. It reports whether s was cut, and
// when, or MaxInt64 when it was not.
//
// Boundary events of a scope apply to every step inside it, its event
// subprocesses included: Topology orders them after all of those. The
// trigger of an event subprocess applies to the main flow of its scope. A
// step inside an event subprocess is still cut by a trigger that has fired
// unless its own event subprocess is the one that interrupted.
func (m Program) cut(s *ir.Step, finish int64, local map[string]any, c clock) (bool, int64) {
	var chain []string
	for sc := s.Scope; sc != ""; sc = m.scopeMap[sc].Parent {
		chain = append(chain, sc)
	}
	chain = append(chain, m.plan.Process)
	cutBy, cutAt := "", int64(math.MaxInt64)
	var early []*ir.Step
	prev, inEvent := "", false
	for _, a := range chain {
		skip := m.closes[s.ID] == a || s.Event() && s.AttachedTo == a
		below := m.scopeMap[prev]
		for _, e := range m.events[a] {
			d, ok := c.deadline[e.ID]
			if skip || !ok || d >= finish {
				continue
			}
			active := true
			if m.trigger[e.Scope] == e {
				// Another event subprocess of the scope: it no longer
				// starts once an interrupting one runs.
				if below.Event && (!m.trigger[prev].NonInterrupting || e.NonInterrupting) {
					continue
				}
				active = !inEvent
			}
			if e.NonInterrupting {
				if active {
					early = append(early, e)
				}
			} else if (active || c.fired[e.ID]) && d < cutAt {
				cutBy, cutAt = e.ID, d
			}
		}
		for _, e := range m.terminates[a] {
			if d, ok := c.thrown[c.end(e, a)]; ok && m.closes[s.ID] != a && d < finish && d < cutAt {
				cutBy, cutAt = e.ID, d
			}
		}
		if m.scopeMap[a].Event {
			inEvent = true
		}
		prev = a
	}
	for _, e := range early {
		if d := c.deadline[e.ID]; d < cutAt && !c.fired[e.ID] {
			c.fired[e.ID] = true
			c.ready[e.ID]++
			c.clocks[e.ID] = d
			c.side[e.ID] = maps.Clone(local)
		}
	}
	if cutBy == "" {
		return false, math.MaxInt64
	}
	if m.nodes[cutBy].Terminate {
		return true, cutAt // the end goes on to the exit by itself
	}
	if event := m.nodes[cutBy]; m.trigger[event.Scope] != event {
		delete(c.ready, m.scopeMap[event.AttachedTo].Exit)
	}
	if !c.fired[cutBy] {
		c.fired[cutBy] = true
		c.ready[cutBy]++
		c.clocks[cutBy] = cutAt
	}
	return true, cutAt
}

// projected reports what a step wrote to the process variables.
func (m Program) projected(s *ir.Step, vars, raw map[string]any) map[string]any {
	out := map[string]any{}
	if s.Outputs != nil {
		for k := range s.Outputs {
			v, _ := lookup(vars, k)
			put(out, k, v)
		}
		return out
	}
	for k := range raw {
		out[k] = vars[k]
	}
	return out
}

// Decide evaluates a decision table in order and returns the results of
// the first rule that holds, with the rule's ID. now is the clock in
// seconds, as for gateway conditions.
func (m Program) Decide(ctx context.Context, step string, vars map[string]any, now int64) (map[string]any, string, error) {
	vars = maps.Clone(vars)
	if vars == nil {
		vars = map[string]any{}
	}
	vars["now"] = now
	unique := m.nodes[step].Unique
	match := -1
	for i, r := range m.rules[step] {
		if r.test != nil {
			ok, err := r.test.Evaluate(ctx, vars)
			if err != nil {
				return nil, "", fmt.Errorf("%s: %w", r.ID, err)
			}
			if !ok {
				continue
			}
		}
		if !unique {
			return maps.Clone(m.nodes[step].Rules[i].Then), r.ID, nil
		}
		if match >= 0 {
			// Hit policy UNIQUE: overlapping rules are a modelling error.
			return nil, "", fmt.Errorf("%s: rules %s and %s both match", step, m.rules[step][match].ID, r.ID)
		}
		match = i
	}
	if match >= 0 {
		return maps.Clone(m.nodes[step].Rules[match].Then), m.rules[step][match].ID, nil
	}
	return nil, "", fmt.Errorf("%s: no rule matched", step)
}

// race picks the event that fires first after an event-based gateway: a
// timer after its seconds, a message after its mock's seconds. A message
// without a mock never arrives. Ties go to the earlier outgoing flow.
func (m Program) race(s *ir.Step, vars map[string]any, now int64, mocks map[string]Mock) (string, error) {
	winner, best := "", int64(math.MaxInt64)
	for _, id := range s.Next {
		e := m.nodes[id]
		var at int64
		if e.Kind == "message" {
			mock, ok := mocks[e.Message]
			if !ok {
				continue
			}
			at = mock.Seconds
		} else {
			var err error
			if at, err = m.Delay(e, vars, now); err != nil {
				return "", err
			}
		}
		if at < best {
			winner, best = id, at
		}
	}
	if winner == "" {
		return "", fmt.Errorf("%s: no event can fire; add a timer or a message mock", s.ID)
	}
	return winner, nil
}

func (m Program) untested(cases []Result, after bool) []string {
	covered := map[string]bool{}
	for _, c := range cases {
		t := c.Before
		if after {
			t = c.After
		}
		for _, id := range t.Decisions {
			covered[id] = true
		}
	}
	missing := []string{}
	for _, m := range m.All() {
		for _, s := range m.plan.Steps {
			rs := m.routes[s.ID]
			if s.Kind == "businessRuleTask" {
				rs = m.rules[s.ID]
			}
			if (isChoice(s.Kind) || s.Kind == "businessRuleTask") && len(rs) > 1 {
				for _, r := range rs {
					if !covered[r.ID] {
						missing = append(missing, r.ID)
					}
				}
			}
		}
	}
	return missing
}

type preparation struct {
	before, after Program
	policies      []expression.Condition
}

func prepare(req Request) (preparation, error) {
	var err error
	req.Suite, err = declarations(req.Suite)
	if err != nil {
		return preparation{}, err
	}
	suite := req.Suite
	types := map[string]string{"now": "int"}
	for k, v := range suite.Types {
		if k == "now" || !Type(v) {
			return preparation{}, fmt.Errorf("invalid declaration %q", k)
		}
		types[k] = v
	}
	for k, v := range suite.Mocks {
		if err := validateMock(k, v); err != nil {
			return preparation{}, err
		}
	}
	before, err := compile(req.Before, types, true)
	if err != nil {
		return preparation{}, fmt.Errorf("before: %w", err)
	}
	after, err := compile(req.After, types, true)
	if err != nil {
		return preparation{}, fmt.Errorf("after: %w", err)
	}
	before.captureVisits = before.plan.Cyclic || after.plan.Cyclic
	after.captureVisits = before.captureVisits
	types = after.Types
	var policies []expression.Condition
	for _, p := range suite.Policies {
		if err := p.validate(); err != nil {
			return preparation{}, err
		}
		if p.When == "" {
			p.When = "true"
		}
		test, err := (expression.Compiler{}).CompileCondition(expression.Expression{Language: "cel", Source: p.When}, types)
		if err != nil {
			return preparation{}, fmt.Errorf("invalid policy %q for %q: %v", p.When, p.Require, err)
		}
		policies = append(policies, test)
	}
	return preparation{before, after, policies}, nil
}

func Compare(ctx context.Context, req Request) (Report, error) {
	err := req.Suite.checkEvals()
	var r Report
	if err == nil {
		r, err = compare(ctx, req)
	}
	if err != nil {
		r.Status = Blocked(err)
		return r, err
	}
	r.pendingEvals(req.Suite)
	r.Status = Pass
	if r.Violations > 0 {
		r.Status = Fail
	}
	return r, nil
}

func compare(ctx context.Context, req Request) (Report, error) {
	report := Report{Scope: "Only supplied cases. Policies use initial inputs. Static findings cover single-variable integer comparisons only."}
	suite := req.Suite
	if len(suite.Cases) == 0 && len(suite.ActionCases) == 0 && len(suite.Evals) == 0 {
		return report, fmt.Errorf("cases required")
	}
	prepared, err := prepare(req)
	if err != nil {
		return report, err
	}
	before, after, policies := prepared.before, prepared.after, prepared.policies
	if len(suite.Cases) == 0 {
		// Only action cases or evals: there is no workflow run to measure.
		report.Scope = "Only supplied action cases and evaluations. The decision of each action case is computed from the rules of its step."
		report.Differences = differences(before, after)
		suite, _ = declarations(suite)
		return report, report.actionCases(ctx, suite, before, after)
	}
	mocks, types := suite.Mocks, after.Types
	suite, _ = declarations(suite)
	passes := 1
	for _, p := range []Program{before, after} {
		for _, s := range p.plan.Steps {
			if s.Kind == "boundaryMessage" && s.NonInterrupting {
				passes += len(mocks[s.Message].RepeatAt)
			}
		}
	}
	for _, c := range suite.Cases {
		extra := 1
		for _, m := range c.Mocks {
			extra += len(m.RepeatAt)
		}
		if extra > 1 {
			passes = max(passes, extra)
		}
	}
	cost := len(policies)
	for _, p := range []Program{before, after} {
		cost += len(p.plan.Steps)
		if p.plan.Cyclic {
			cost += cyclicStepLimit
		}
	}
	if cost > 1000000/len(suite.Cases)/passes {
		return report, fmt.Errorf("suite too large: split into smaller batches")
	}
	report.Differences = differences(before, after)
	report.Findings = append(before.analyze(ctx, "before"), after.analyze(ctx, "after")...)
	seen := map[string]bool{}
	for _, c := range suite.Cases {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		if c.ID == "" || seen[c.ID] {
			return report, fmt.Errorf("missing or duplicate case id %q", c.ID)
		}
		seen[c.ID] = true
		if c.Generated {
			report.Generated++
		}
		if c.StartOnly != "" && c.StartOnly != "after" {
			return report, fmt.Errorf("%s: invalid startOnly", c.ID)
		}
		before.scenario, after.scenario = c, c
		mocks = maps.Clone(suite.Mocks)
		if mocks == nil {
			mocks = map[string]Mock{}
		}
		for k, v := range c.Mocks {
			if err := validateMock(k, v); err != nil {
				return report, err
			}
			mocks[k] = v
		}
		raw, origins := defaults(suite, c)
		vars, err := Values(raw, types)
		if err != nil {
			return report, fmt.Errorf("%s: %w", c.ID, err)
		}
		vars["now"] = c.Now
		result := Result{ID: c.ID, Start: c.Start, Stop: c.Stop, VariablesUsed: maps.Clone(vars), Origins: origins, BeforeSkipped: c.StartOnly == "after"}
		delete(result.VariablesUsed, "now")
		var active []Policy
		before.checkpoints = map[string][]Policy{}
		after.checkpoints = before.checkpoints
		for i, test := range policies {
			applies, e := test.Evaluate(ctx, vars)
			if e != nil {
				return report, fmt.Errorf("%s policy %d: %w", c.ID, i, e)
			}
			if applies {
				policy := suite.Policies[i]
				active = append(active, policy)
				if policy.At != "" {
					before.checkpoints[policy.At] = append(before.checkpoints[policy.At], policy)
				}
			}
		}
		if !result.BeforeSkipped {
			initial, err := Values(raw, before.Types)
			if err != nil {
				return report, err
			}
			result.Before, err = before.scenarioRun(ctx, initial, mocks)
			if err != nil {
				return report, fmt.Errorf("%s before: %w", c.ID, err)
			}
		} else if len(c.AssertBefore) > 0 {
			return report, fmt.Errorf("%s: assertBefore conflicts with startOnly", c.ID)
		}
		result.After, err = after.scenarioRun(ctx, vars, mocks)
		if err != nil {
			return report, fmt.Errorf("%s after: %w", c.ID, err)
		}
		for _, id := range result.After.Path {
			for k := range result.After.Outputs[id] {
				result.VariablesUsed[k] = result.After.Variables[k]
				result.Origins[k] = "mock:" + id
				if after.nodes[id].Kind == "businessRuleTask" {
					result.Origins[k] = "decision:" + id
				}
			}
		}
		if err := evaluateAssertions(ctx, &result, before, after, c); err != nil {
			return report, fmt.Errorf("%s: %w", c.ID, err)
		}
		if len(c.Stop) > 0 && !result.BeforeSkipped && len(result.Before.Waiting) == 0 {
			result.Before.Missing = append(result.Before.Missing, "stop not reached")
			result.After.Missing = append(result.After.Missing, "before: stop not reached")
		}
		if len(c.Stop) > 0 && len(result.After.Waiting) == 0 {
			result.After.Missing = append(result.After.Missing, "stop not reached")
		}
		for _, policy := range active {
			if !result.BeforeSkipped {
				result.Before.checkPolicy(policy, c.Now, before)
			}
			result.After.checkPolicy(policy, c.Now, after)
		}
		result.After.checkExpected(c.Expect, c.Now)
		result.MappingChanged = !reflect.DeepEqual(result.Before.Outputs, result.After.Outputs) || !reflect.DeepEqual(result.Before.Inputs, result.After.Inputs) || !reflect.DeepEqual(result.Before.Variables, result.After.Variables) ||
			!reflect.DeepEqual(result.Before.TaskVisits, result.After.TaskVisits)
		if result.BeforeSkipped {
			result.MappingChanged = false
		}
		if result.MappingChanged {
			report.MappingChanges++
			if suite.FailOnMappingChange {
				result.After.Missing = append(result.After.Missing, "mapping regression")
			}
		}
		result.Changed = !slices.Equal(result.Before.Path, result.After.Path) || result.MappingChanged ||
			result.Before.Now != result.After.Now || !slices.Equal(result.Before.Decisions, result.After.Decisions) ||
			!slices.Equal(result.Before.Executions, result.After.Executions) || result.Before.Incident != result.After.Incident
		if result.BeforeSkipped {
			result.Changed = false
		}
		if suite.FailOnChange && (result.Changed || len(report.Differences) > 0) {
			result.After.Missing = append(result.After.Missing, "workflow changed")
		}
		if result.Changed {
			report.Changed++
		}
		result.verdict(active)
		if len(result.After.Missing) > 0 {
			report.Violations++
		}
		report.Cases = append(report.Cases, result)
	}
	if err := report.actionCases(ctx, suite, before, after); err != nil {
		return report, err
	}
	report.measure(before, after)
	report.Coverage = map[string]Coverage{"before": before.coverage(report.Cases, false), "after": after.coverage(report.Cases, true)}
	report.Untested = map[string][]string{"before": before.untested(report.Cases, false), "after": after.untested(report.Cases, true)}
	return report, nil
}

// Next applies the same ordered decision table in Verify and the durable engine.
func (m Program) Next(ctx context.Context, id string, vars map[string]any) (string, string, error) {
	rs := m.routes[id]
	for _, r := range rs {
		if r.test != nil {
			ok, err := r.test.Evaluate(ctx, vars)
			if err != nil {
				return "", "", fmt.Errorf("%s/%s: %w", id, r.ID, err)
			}
			if !ok {
				continue
			}
		}
		if len(rs) > 1 {
			return r.Target, r.ID, nil
		}
		return r.Target, "", nil
	}
	return "", "", nil
}
func (m Program) Plan() *ir.Plan { return m.plan }

// Inclusive returns every target of an inclusive gateway whose condition
// holds, or its default when none does, with the flows taken.
func (m Program) Inclusive(ctx context.Context, id string, vars map[string]any) (targets, flows []string, err error) {
	rs := m.routes[id]
	for _, r := range rs {
		if r.test == nil && len(targets) > 0 {
			continue
		}
		if r.test != nil {
			ok, err := r.test.Evaluate(ctx, vars)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", id, err)
			}
			if !ok {
				continue
			}
		}
		targets = append(targets, r.Target)
		if len(rs) > 1 {
			flows = append(flows, r.ID)
		}
	}
	if len(targets) == 0 {
		return nil, nil, fmt.Errorf("%s: no match", id)
	}
	return targets, flows, nil
}

// Route returns the ID of the flow from one step to another.
func (m Program) Route(from, to string) string {
	for _, r := range m.routes[from] {
		if r.Target == to {
			return r.ID
		}
	}
	return ""
}

// Process names the process scope, which process-level events attach to.
func (m Program) Process() string { return m.plan.Process }

// Events lists the events attached to a subprocess scope or the process.
func (m Program) Events(scope string) []*ir.Step { return m.events[scope] }

// Opens and Closes name the subprocess a step enters or leaves.
func (m Program) Opens(step string) string  { return m.opens[step] }
func (m Program) Closes(step string) string { return m.closes[step] }

// Exit names the step that completes a subprocess, "" for others.
func (m Program) Exit(scope string) string { return m.scopeMap[scope].Exit }

// EventScope names the scope an event step belongs to as a trigger, or
// returns "" for task boundaries and other steps.
func (m Program) EventScope(step string) string {
	s := m.nodes[step]
	if s == nil || !s.Event() || m.nodes[s.AttachedTo] != nil {
		return ""
	}
	return s.AttachedTo
}

// Within reports whether a step lies inside a scope.
func (m Program) Within(step, scope string) bool {
	s := m.nodes[step]
	return s != nil && ir.Within(m.scopeMap, m.plan.Process, s.Scope, scope)
}

// DecisionLabels describes the selected sequence flow without re-evaluating
// a condition against variables from a later checkpoint.
func (m Program) DecisionLabels() map[string]string {
	labels := map[string]string{}
	for _, m := range m.All() {
		for id, routes := range m.routes {
			for _, r := range routes {
				reason := "default"
				if r.Condition != nil {
					reason = r.Condition.Language + " " + r.Condition.Source
				}
				labels[r.ID] = id + " → " + r.Target + " · " + reason
			}
		}
	}
	return labels
}

// Trigger reports whether an event step starts an event subprocess.
func (m Program) Trigger(step string) bool {
	s := m.nodes[step]
	return s != nil && m.trigger[s.Scope] == s
}

// TaskScope names the scope around a task that holds its extra boundary
// events, if it has any.
func (m Program) TaskScope(step string) string {
	if sc := m.opens[step]; m.scopeMap[sc].Task {
		return sc
	}
	return ""
}

func validateMock(k string, v Mock) error {
	for _, f := range v.Failures {
		if f.Seconds < 0 || (f.Kind != "timeout" && f.Kind != "error") {
			return fmt.Errorf("invalid failure for %q", k)
		}
	}
	last := v.Seconds
	for _, sec := range v.RepeatAt {
		if sec < last {
			return fmt.Errorf("mock %q: RepeatAt must be ordered after Seconds", k)
		}
		last = sec
	}
	if v.Seconds < 0 {
		return fmt.Errorf("invalid mock %q (check output and seconds)", k)
	}
	for _, visit := range v.Visits {
		if visit.Seconds < 0 {
			return fmt.Errorf("mock %q: visit seconds must be non-negative", k)
		}
	}
	return nil
}
