package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

// flow drives one tenant in tests of errors, repeated tasks and calls.
type flow struct {
	*testing.T
	ctx    context.Context
	e      *Engine
	tenant string
}

func newFlow(t *testing.T) flow {
	t.Helper()
	db := os.Getenv("ORVEX_TEST_DB")
	if db == "" {
		t.Skip("ORVEX_TEST_DB required")
	}
	e, err := Open(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	return flow{t, context.Background(), e, uuid.NewString()}
}

func (f flow) check(err error) {
	f.Helper()
	if err != nil {
		f.Fatal(err)
	}
}

func yamlFlow(id, variables, steps string) Definition {
	return Definition{Format: ".yaml", Source: "apiVersion: orvex/v1\nkind: Workflow\nmetadata: {id: " + id + "}\nspec:\n  start: S\n  variables: {" + variables + "}\n  steps:\n    S: {type: start, next: A}\n" + steps}
}

func (f flow) deploy(d Definition) Deployment {
	f.Helper()
	dep, err := f.e.Deploy(f.ctx, f.tenant, d)
	f.check(err)
	return dep
}

func (f flow) start(d Deployment, vars map[string]any) Instance {
	f.Helper()
	i, err := f.e.Start(f.ctx, f.tenant, StartRequest{Deployment: d, BusinessKey: uuid.NewString(), Variables: vars})
	f.check(err)
	return i
}

func (f flow) get(id string) Instance {
	f.Helper()
	i, err := f.e.Get(f.ctx, f.tenant, id)
	f.check(err)
	return i
}

func (f flow) steps(i Instance) []string {
	out := []string{}
	for _, w := range i.Waits {
		out = append(out, w.Step)
	}
	slices.Sort(out)
	return out
}

// job claims the named run and completes it, or throws when code is set.
func (f flow) job(id, step, code string, out map[string]any) Instance {
	f.Helper()
	for _, w := range f.get(id).Waits {
		if w.Step != step {
			continue
		}
		c, err := f.e.ClaimStep(f.ctx, f.tenant, id, step, w.Worker)
		f.check(err)
		cmd := Command{Step: step, Revision: c.Revision, Lease: c.Lease, Output: out, ErrorCode: code}
		var i Instance
		if code == "" {
			i, err = f.e.Complete(f.ctx, f.tenant, id, cmd)
		} else {
			cmd.ErrorMessage = "because"
			i, err = f.e.ThrowError(f.ctx, f.tenant, id, cmd)
		}
		f.check(err)
		return i
	}
	f.Fatalf("%s does not wait: %v", step, f.steps(f.get(id)))
	return Instance{}
}

func (f flow) human(id, step string, out map[string]any) Instance {
	f.Helper()
	for _, w := range f.get(id).Waits {
		if w.Step == step {
			i, err := f.e.Complete(WithActor(f.ctx, w.Assignee), f.tenant, id, Command{Step: step, Revision: w.Revision, Output: out})
			f.check(err)
			return i
		}
	}
	f.Fatalf("%s does not wait: %v", step, f.steps(f.get(id)))
	return Instance{}
}

// ended checks how an instance finished, that no wait is left behind, that
// its history replays, and that Verify takes the same path.
func (f flow) ended(id string, d Definition, mocks map[string]verify.Mock, path ...string) Instance {
	f.Helper()
	i := f.get(id)
	if i.Status != "completed" || !slices.Equal(i.Path, path) {
		f.Fatal(i.Status, i.Path, i.Failure, f.steps(i))
	}
	if len(i.Catching)+len(i.Repeats)+len(i.Waits) != 0 {
		f.Fatal("left open", i.Catching, i.Repeats, i.Waits)
	}
	f.replays(id)
	if mocks != nil {
		h, err := f.e.History(f.ctx, f.tenant, id)
		f.check(err)
		src := verify.Source{Format: d.Format, Source: d.Source}
		r, err := verify.Compare(f.ctx, verify.Request{Before: src, After: src, Suite: verify.Suite{Mocks: mocks, Cases: []verify.Case{{ID: "x", Variables: h[0].Variables}}}})
		f.check(err)
		if got := r.Cases[0].After; !slices.Equal(got.Path, path) || !reflect.DeepEqual(got.Variables, i.Variables) {
			f.Fatal("verify differs", got.Path, got.Variables, i.Variables, got.Incident)
		}
	}
	return i
}

func (f flow) replays(id string) {
	f.Helper()
	if _, err := f.e.Replay(f.ctx, f.tenant, id); err != nil {
		f.Fatal("replay", err)
	}
}

func TestErrorBoundaryOnTask(t *testing.T) {
	f := newFlow(t)
	d := yamlFlow("Pay", "paid: bool, why: string, code: string", `
    A:
      type: job
      worker: pay
      results: {paid: bool}
      timeout: {seconds: 600, next: Late}
      catch:
        - {error: CARD_REFUSED, next: Other, outputs: {why: errorMessage}}
        - {next: Any, outputs: {code: errorCode}}
      next: Done
    Other: {type: end}
    Any: {type: end}
    Late: {type: end}
    Done: {type: end}
`)
	dep := f.deploy(d)
	i := f.start(dep, nil)
	f.job(i.ID, "A", "", map[string]any{"paid": true})
	f.ended(i.ID, d, map[string]verify.Mock{"pay": {Output: map[string]any{"paid": true}}}, "S", "A", "Done")

	i = f.start(dep, nil)
	f.job(i.ID, "A", "CARD_REFUSED", nil)
	if i = f.ended(i.ID, d, map[string]verify.Mock{"pay": {Error: "CARD_REFUSED", ErrorMessage: "because"}}, "S", "A", "A.catch.CARD_REFUSED", "Other"); i.Variables["why"] != "because" {
		t.Fatal(i.Variables)
	}
	i = f.start(dep, nil)
	f.job(i.ID, "A", "OTHER", nil)
	if i = f.ended(i.ID, d, map[string]verify.Mock{"pay": {Error: "OTHER"}}, "S", "A", "A.catch", "Any"); i.Variables["code"] != "OTHER" {
		t.Fatal(i.Variables)
	}
	// A lease is required, and a stale one refused.
	i = f.start(dep, nil)
	if _, err := f.e.ThrowError(f.ctx, f.tenant, i.ID, Command{Step: "A", Revision: 1, ErrorCode: "X"}); err == nil {
		t.Fatal("threw without a lease")
	}
	if _, err := f.e.ThrowError(f.ctx, f.tenant, i.ID, Command{Step: "A", Revision: 1, Lease: "no", ErrorCode: "X"}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}

func TestUncaughtErrorIsIncident(t *testing.T) {
	f := newFlow(t)
	d := yamlFlow("Bare", "x: int", `
    A: {type: job, worker: w, next: Done, catch: [{error: KNOWN, next: Done}]}
    Done: {type: end}
`)
	i := f.start(f.deploy(d), nil)
	i = f.job(i.ID, "A", "SURPRISE", nil)
	if i.Status != "incident" || i.Failure != "uncaught error SURPRISE: because" {
		t.Fatal(i.Status, i.Failure)
	}
	f.replays(i.ID)
	_, err := f.e.Resolve(f.ctx, f.tenant, i.ID, Command{Step: "A", Revision: i.Revision})
	f.check(err)
	f.job(i.ID, "A", "KNOWN", nil)
	f.ended(i.ID, d, nil, "S", "A", "A.catch.KNOWN", "Done")

	// An error end event nothing catches stops where people can see it.
	d = yamlFlow("End", "x: int", `
    A: {type: job, worker: w, next: Bad}
    Bad: {type: end, error: BROKEN}
`)
	i = f.start(f.deploy(d), nil)
	i = f.job(i.ID, "A", "", nil)
	if i.Status != "incident" || i.Step != "Bad" || !strings.Contains(i.Failure, "BROKEN") {
		t.Fatal(i.Status, i.Step, i.Failure)
	}
	if _, err := f.e.Resolve(f.ctx, f.tenant, i.ID, Command{Step: "Bad", Revision: i.Revision}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	_, err = f.e.Cancel(f.ctx, f.tenant, i.ID, i.Revision)
	f.check(err)
}

const errorScopes = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" xmlns:camunda="http://camunda.org/schema/1.0/bpmn">
<error id="E1" name="Stock" errorCode="NO_STOCK"/><error id="E2" name="Fraud" errorCode="FRAUD"/>
<process id="Order" isExecutable="true">
<extensionElements><zeebe:properties><zeebe:property name="orvex.variables" value='{"why":"string","ok":"bool"}'/></zeebe:properties></extensionElements>
<startEvent id="S"/><sequenceFlow id="f1" sourceRef="S" targetRef="Sub"/>
<subProcess id="Sub"><startEvent id="SS"/><sequenceFlow id="g1" sourceRef="SS" targetRef="Fork"/>
<parallelGateway id="Fork"/><sequenceFlow id="g2" sourceRef="Fork" targetRef="Pick"/><sequenceFlow id="g3" sourceRef="Fork" targetRef="Check"/>
<serviceTask id="Pick"><extensionElements><zeebe:taskDefinition type="pick"/></extensionElements></serviceTask>
<serviceTask id="Check"><extensionElements><zeebe:taskDefinition type="check"/><zeebe:properties><zeebe:property name="orvex.results" value='{"ok":"bool"}'/></zeebe:properties></extensionElements></serviceTask>
<sequenceFlow id="g4" sourceRef="Check" targetRef="Ok"/><exclusiveGateway id="Ok" default="g6"/>
<sequenceFlow id="g5" sourceRef="Ok" targetRef="Join"><conditionExpression xsi:type="tFormalExpression">= ok</conditionExpression></sequenceFlow>
<sequenceFlow id="g6" sourceRef="Ok" targetRef="Fraud"/><endEvent id="Fraud"><errorEventDefinition errorRef="E2"/></endEvent>
<sequenceFlow id="g7" sourceRef="Pick" targetRef="Join"/><parallelGateway id="Join"/><sequenceFlow id="g8" sourceRef="Join" targetRef="SE"/><endEvent id="SE"/>
</subProcess>
<boundaryEvent id="NoStock" attachedToRef="Sub"><errorEventDefinition errorRef="E1" camunda:errorMessageVariable="why"/></boundaryEvent>
<sequenceFlow id="f2" sourceRef="Sub" targetRef="Done"/><endEvent id="Done"/>
<sequenceFlow id="f3" sourceRef="NoStock" targetRef="Refund"/><serviceTask id="Refund"><extensionElements><zeebe:taskDefinition type="refund"/></extensionElements></serviceTask>
<sequenceFlow id="f4" sourceRef="Refund" targetRef="Refunded"/><endEvent id="Refunded"/>
<subProcess id="OnFraud" triggeredByEvent="true"><startEvent id="FS"><errorEventDefinition errorRef="E2"/></startEvent><sequenceFlow id="h1" sourceRef="FS" targetRef="Report"/>
<userTask id="Report"/><sequenceFlow id="h2" sourceRef="Report" targetRef="FE"/><endEvent id="FE"/></subProcess>
</process></definitions>`

func TestErrorScopes(t *testing.T) {
	f := newFlow(t)
	d := Definition{Format: ".bpmn", Source: errorScopes}
	dep := f.deploy(d)
	// Thrown in one branch, it ends the other and leaves by the boundary.
	i := f.start(dep, nil)
	i = f.job(i.ID, "Pick", "NO_STOCK", nil)
	if got := f.steps(i); !slices.Equal(got, []string{"Refund"}) || i.Variables["why"] != "because" || len(i.Arrivals) != 0 {
		t.Fatal(got, i.Variables, i.Arrivals)
	}
	f.job(i.ID, "Refund", "", nil)
	f.ended(i.ID, d, map[string]verify.Mock{"pick": {Seconds: 5, Error: "NO_STOCK", ErrorMessage: "because"}, "check": {Seconds: 9, Output: map[string]any{"ok": true}}, "refund": {}},
		"S", "SS", "Fork", "Pick", "Check", "NoStock", "Refund", "Refunded")
	// An error end event is caught by the event subprocess of the process.
	i = f.start(dep, nil)
	i = f.job(i.ID, "Check", "", map[string]any{"ok": false})
	if got := f.steps(i); !slices.Equal(got, []string{"Report"}) {
		t.Fatal(got)
	}
	f.human(i.ID, "Report", nil)
	f.ended(i.ID, d, map[string]verify.Mock{"pick": {Seconds: 5}, "check": {Seconds: 1, Output: map[string]any{"ok": false}}},
		"S", "SS", "Fork", "Pick", "Check", "Ok", "Fraud", "FS", "Report", "FE")
	// Without an error the scope closes and stops catching.
	i = f.start(dep, nil)
	f.job(i.ID, "Pick", "", nil)
	f.job(i.ID, "Check", "", map[string]any{"ok": true})
	i = f.get(i.ID)
	if i.Status != "completed" {
		t.Fatal(i.Status, f.steps(i))
	}
	f.replays(i.ID)
}

func TestVerifyErrorCutsParallelBranch(t *testing.T) {
	// Pick, ordered first, runs until 50; Check throws at 1. Verify must
	// not count Pick as done.
	src := verify.Source{Format: ".bpmn", Source: errorScopes}
	r, err := verify.Compare(context.Background(), verify.Request{Before: src, After: src, Suite: verify.Suite{
		Mocks: map[string]verify.Mock{"pick": {Seconds: 50}, "check": {Seconds: 1, Error: "NO_STOCK"}, "refund": {Seconds: 2}},
		Cases: []verify.Case{{ID: "x", Assert: []string{"totalDuration() == duration('PT3S')", "errorCaught('NoStock')", "!errorCaught('FS')"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range r.Cases[0].After.Executions {
		if e.Step == "Pick" && (!e.Interrupted || e.Finished != 1) {
			t.Fatal(e)
		}
	}
	if r.Violations != 0 {
		t.Fatal(r.Cases[0].After.Missing)
	}
}

func TestRepeatSequential(t *testing.T) {
	f := newFlow(t)
	d := yamlFlow("Approvals", "people: array, votes: array", `
    A:
      type: human
      assignee: "= person"
      form: {approved: bool}
      forEach: {in: people, as: person, sequential: true, until: "!approved", collect: {into: votes, from: approved}}
      next: Done
    Done: {type: end}
`)
	dep := f.deploy(d)
	people := []any{"ana", "bob", "chi"}
	yes, no := map[string]any{"approved": true}, map[string]any{"approved": false}
	i := f.start(dep, map[string]any{"people": people})
	if got := f.steps(i); !slices.Equal(got, []string{"A#i0"}) || i.Assignee != "ana" || i.Tokens()[0].NodeID != "A" {
		t.Fatal(got, i.Assignee)
	}
	// Only the current person may answer.
	if _, err := f.e.Complete(WithActor(f.ctx, "bob"), f.tenant, i.ID, Command{Step: "A#i0", Revision: 1, Output: yes}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	f.human(i.ID, "A#i0", yes)
	f.human(i.ID, "A#i1", yes)
	f.human(i.ID, "A#i2", yes)
	i = f.ended(i.ID, d, map[string]verify.Mock{"A": {Seconds: 1, Output: yes}}, "S", "A", "Done")
	if !reflect.DeepEqual(i.Variables["votes"], []any{true, true, true}) {
		t.Fatal(i.Variables)
	}
	i = f.start(dep, map[string]any{"people": people})
	f.human(i.ID, "A#i0", yes)
	f.human(i.ID, "A#i1", no)
	i = f.ended(i.ID, d, map[string]verify.Mock{"A": {Visits: []verify.VisitMock{{Seconds: 1, Output: yes}, {Seconds: 1, Output: no}}}}, "S", "A", "Done")
	if !reflect.DeepEqual(i.Variables["votes"], []any{true, false, nil}) {
		t.Fatal(i.Variables)
	}
	// Nobody to ask: the task is passed over.
	i = f.start(dep, map[string]any{"people": []any{}})
	i = f.ended(i.ID, d, map[string]verify.Mock{}, "S", "Done")
	if !reflect.DeepEqual(i.Variables["votes"], []any{}) {
		t.Fatal(i.Variables)
	}
}

func TestRepeatParallel(t *testing.T) {
	f := newFlow(t)
	d := yamlFlow("Lines", "lines: array, booked: array", `
    A:
      type: job
      worker: book
      inputs: {line: "= line", n: "= loopCounter"}
      results: {ref: string}
      forEach: {in: lines, as: line, until: "numberOfCompletedInstances >= 2", collect: {into: booked, from: ref}}
      timeout: {seconds: 1, next: Late}
      catch: [{error: BAD_LINE, next: Bad}]
      next: Done
    Late: {type: end}
    Bad: {type: end}
    Done: {type: end}
`)
	dep := f.deploy(d)
	lines := map[string]any{"lines": []any{"x", "y", "z"}}
	i := f.start(dep, lines)
	c, err := f.e.ClaimStep(f.ctx, f.tenant, i.ID, "A#i2", "book")
	f.check(err)
	if !reflect.DeepEqual(c.Variables, map[string]any{"line": "z", "n": int64(3)}) {
		t.Fatal(c.Variables)
	}
	f.job(i.ID, "A#i1", "", map[string]any{"ref": "R1"})
	// A sibling's lease survives, and the second result ends the task.
	_, err = f.e.Complete(f.ctx, f.tenant, i.ID, Command{Step: "A#i2", Revision: c.Revision, Lease: c.Lease, Output: map[string]any{"ref": "R2"}})
	f.check(err)
	i = f.ended(i.ID, d, map[string]verify.Mock{"book": {Visits: []verify.VisitMock{{Seconds: 1}, {Output: map[string]any{"ref": "R1"}}, {Output: map[string]any{"ref": "R2"}}}}}, "S", "A", "Done")
	if !reflect.DeepEqual(i.Variables["booked"], []any{nil, "R1", "R2"}) {
		t.Fatal(i.Variables)
	}
	// Wrong results are refused without losing the run.
	i = f.start(dep, lines)
	c, err = f.e.ClaimStep(f.ctx, f.tenant, i.ID, "A#i0", "book")
	f.check(err)
	if _, err := f.e.Complete(f.ctx, f.tenant, i.ID, Command{Step: "A#i0", Revision: c.Revision, Lease: c.Lease, Output: map[string]any{"ref": 7}}); err == nil {
		t.Fatal("accepted a wrong type")
	}
	// An error in one run ends them all.
	f.job(i.ID, "A#i1", "BAD_LINE", nil)
	f.ended(i.ID, d, map[string]verify.Mock{"book": {Visits: []verify.VisitMock{{Seconds: 1}, {Error: "BAD_LINE"}, {Seconds: 1}}}}, "S", "A", "A.catch.BAD_LINE", "Bad")
	// One deadline covers every run.
	i = f.start(dep, lines)
	f.job(i.ID, "A#i0", "", map[string]any{"ref": "R0"})
	time.Sleep(1100 * time.Millisecond)
	f.check(f.e.Tick(f.ctx))
	f.ended(i.ID, d, map[string]verify.Mock{"book": {Seconds: 9}}, "S", "A", "A.timeout", "Late")
}

func TestRepeatInLoopAndBranch(t *testing.T) {
	f := newFlow(t)
	d := yamlFlow("Rounds", "ok: bool, all: array, other: bool", `
    A: {type: parallel, next: [B, C]}
    B: {type: job, worker: b, results: {r: int}, forEach: {count: 2, collect: {into: all, from: r}}, next: J}
    C: {type: job, worker: c, results: {other: bool}, next: J}
    J: {type: parallel, next: R}
    R: {type: job, worker: r, results: {ok: bool}, next: G}
    G: {type: choice, routes: [{when: ok, next: Done}, {next: A2}]}
    A2: {type: task, next: M}
    M: {type: choice, routes: [{when: other, next: L}, {next: Done}]}
    L: {type: job, worker: l, forEach: {count: 2}, next: R}
    Done: {type: end}
`)
	i := f.start(f.deploy(d), nil)
	if got := f.steps(i); !slices.Equal(got, []string{"B#i0", "B#i1", "C"}) {
		t.Fatal(got)
	}
	f.job(i.ID, "B#i1", "", map[string]any{"r": 1})
	f.job(i.ID, "C", "", map[string]any{"other": true})
	f.job(i.ID, "B#i0", "", map[string]any{"r": 0})
	f.job(i.ID, "R", "", map[string]any{"ok": false})
	f.job(i.ID, "L#i0", "", nil)
	f.job(i.ID, "L#i1", "", nil)
	f.job(i.ID, "R", "", map[string]any{"ok": false})
	c, err := f.e.ClaimStep(f.ctx, f.tenant, i.ID, "L#i0", "l")
	f.check(err)
	if c.Visit() != 2 {
		t.Fatal(c.Visit())
	}
	_, err = f.e.Complete(f.ctx, f.tenant, i.ID, Command{Step: "L#i0", Revision: c.Revision, Lease: c.Lease})
	f.check(err)
	f.job(i.ID, "L#i1", "", nil)
	i = f.job(i.ID, "R", "", map[string]any{"ok": true})
	if i.Status != "completed" || !reflect.DeepEqual(i.Variables["all"], []any{int64(0), int64(1)}) {
		t.Fatal(i.Status, i.Variables)
	}
	f.replays(i.ID)
}

func TestCallActivity(t *testing.T) {
	f := newFlow(t)
	child := yamlFlow("Credit", "customer: string, score: int, note: string", `
    A: {type: job, worker: score, results: {score: int}, next: G}
    G: {type: choice, routes: [{when: "score < 10", next: Bad}, {next: Done}]}
    Bad: {type: end, error: LOW_SCORE}
    Done: {type: end}
`)
	parent := yamlFlow("Loan", "who: string, result: int, reason: string", `
    A:
      type: call
      process: Credit
      inputs: {customer: "= who"}
      outputs: {result: "= score"}
      timeout: {seconds: 2, next: Late}
      catch: [{error: LOW_SCORE, next: Refused, outputs: {reason: errorCode}}]
      next: Done
    Late: {type: end}
    Refused: {type: end}
    Done: {type: end}
`)
	dep := f.deploy(parent)
	// The called process is not there yet: an incident, not a lost start.
	i := f.start(dep, map[string]any{"who": "ana"})
	if i.Status != "incident" || !strings.Contains(i.Failure, "not deployed") {
		t.Fatal(i.Status, i.Failure)
	}
	f.deploy(child)
	i, err := f.e.Resolve(f.ctx, f.tenant, i.ID, Command{Step: "A", Revision: i.Revision})
	f.check(err)
	if i.Status != "call" {
		t.Fatal(i.Status, i.Failure)
	}
	kid := f.get(i.Waits[0].Correlation)
	if kid.Parent == nil || kid.Parent.ID != i.ID || !reflect.DeepEqual(kid.Variables, map[string]any{"customer": "ana"}) || kid.Status != "job" {
		t.Fatal(kid.Parent, kid.Variables, kid.Status)
	}
	f.job(kid.ID, "A", "", map[string]any{"score": 42})
	i = f.ended(i.ID, parent, map[string]verify.Mock{"Credit": {Output: map[string]any{"score": 42, "note": "kept out"}}}, "S", "A", "Done")
	if i.Variables["result"] != int64(42) {
		t.Fatal(i.Variables)
	}
	f.replays(kid.ID)

	// An error the called process does not catch reaches its caller.
	i = f.start(dep, map[string]any{"who": "bob"})
	kid = f.get(i.Waits[0].Correlation)
	kid = f.job(kid.ID, "A", "", map[string]any{"score": 1})
	if kid.Status != "cancelled" || kid.Failure != "ended by error LOW_SCORE" {
		t.Fatal(kid.Status, kid.Failure)
	}
	i = f.ended(i.ID, parent, map[string]verify.Mock{"Credit": {Error: "LOW_SCORE"}}, "S", "A", "A.catch.LOW_SCORE", "Refused")
	if i.Variables["reason"] != "LOW_SCORE" {
		t.Fatal(i.Variables)
	}
	f.replays(kid.ID)

	// One nobody catches stays an incident of the called instance.
	i = f.start(dep, map[string]any{"who": "eve"})
	kid = f.job(i.Waits[0].Correlation, "A", "ODD", nil)
	if kid.Status != "incident" || f.get(i.ID).Status != "call" {
		t.Fatal(kid.Status)
	}
	// The caller's deadline cancels it.
	time.Sleep(2100 * time.Millisecond)
	f.check(f.e.Tick(f.ctx))
	f.ended(i.ID, parent, nil, "S", "A", "A.timeout", "Late")
	if kid = f.get(kid.ID); kid.Status != "cancelled" {
		t.Fatal(kid.Status)
	}

	// So does cancelling the caller. Cancelling the called instance alone
	// asks for a person, who may call again.
	i = f.start(dep, map[string]any{"who": "dan"})
	kid = f.get(i.Waits[0].Correlation)
	_, err = f.e.Cancel(f.ctx, f.tenant, kid.ID, kid.Revision)
	f.check(err)
	i = f.get(i.ID)
	if i.Status != "incident" || !strings.Contains(i.Failure, "cancelled") {
		t.Fatal(i.Status, i.Failure)
	}
	i, err = f.e.Resolve(f.ctx, f.tenant, i.ID, Command{Step: "A", Revision: i.Revision})
	f.check(err)
	again := f.get(i.Waits[0].Correlation)
	if again.ID == kid.ID || again.Status != "job" {
		t.Fatal(again.ID, again.Status)
	}
	_, err = f.e.Cancel(f.ctx, f.tenant, i.ID, i.Revision)
	f.check(err)
	if again = f.get(again.ID); again.Status != "cancelled" {
		t.Fatal(again.Status)
	}
}

func TestFixtureOfRepeatsErrorsAndCalls(t *testing.T) {
	t.Setenv("ORVEX_CAPTURE_OUTPUT", "1")
	f := newFlow(t)
	f.deploy(yamlFlow("Kid", "v: int", "    A: {type: job, worker: k, results: {v: int}, next: Done}\n    Done: {type: end}\n"))
	d := yamlFlow("Mix", "v: int, all: array", `
    A: {type: call, process: Kid, results: {v: int}, next: B}
    B: {type: job, worker: b, results: {r: int}, forEach: {count: 3, until: "r > 5", collect: {into: all, from: r}}, next: C}
    C: {type: job, worker: c, next: Done, catch: [{error: E, next: Caught}]}
    Caught: {type: end}
    Done: {type: end}
`)
	i := f.start(f.deploy(d), nil)
	f.job(i.Waits[0].Correlation, "A", "", map[string]any{"v": 3})
	f.job(i.ID, "B#i0", "", map[string]any{"r": 1})
	f.job(i.ID, "B#i2", "", map[string]any{"r": 9})
	f.job(i.ID, "C", "E", nil)
	i = f.get(i.ID)
	x, err := f.e.Fixture(f.ctx, f.tenant, i.ID)
	f.check(err)
	if len(x.Missing) != 0 || x.Suite.Mocks["c"].Error != "E" || x.Suite.Mocks["Kid"].Output["v"] != int64(3) {
		t.Fatal(x.Missing, x.Suite.Mocks)
	}
	src := verify.Source{Format: d.Format, Source: d.Source}
	r, err := verify.Compare(f.ctx, verify.Request{Before: src, After: src, Suite: x.Suite})
	f.check(err)
	if got := r.Cases[0].After; !slices.Equal(got.Path, i.Path) || !reflect.DeepEqual(got.Variables, i.Variables) {
		t.Fatal(got.Path, i.Path, got.Variables, i.Variables)
	}
}

func TestCallRecovery(t *testing.T) {
	f := newFlow(t)
	f.deploy(yamlFlow("Kid", "v: int", "    A: {type: job, worker: k, results: {v: int}, next: Done}\n    Done: {type: end}\n"))
	parent := f.deploy(yamlFlow("Boss", "v: int", "    A: {type: call, process: Kid, results: {v: int}, next: Done}\n    Done: {type: end}\n"))
	// Stop after each commit, as a crash would, and let Tick go on.
	crash := context.WithValue(f.ctx, settling{}, 1000)
	i, err := f.e.Start(crash, f.tenant, StartRequest{Deployment: parent, BusinessKey: "k", Variables: map[string]any{"v": 1}})
	f.check(err)
	kid := i.Waits[0].Correlation
	if _, err := f.e.Get(f.ctx, f.tenant, kid); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("started early", err)
	}
	f.check(f.e.Tick(f.ctx))
	f.check(f.e.Tick(f.ctx))
	c, err := f.e.ClaimStep(f.ctx, f.tenant, kid, "A", "k")
	f.check(err)
	_, err = f.e.Complete(crash, f.tenant, kid, Command{Step: "A", Revision: c.Revision, Lease: c.Lease, Output: map[string]any{"v": 2}})
	f.check(err)
	if f.get(i.ID).Status != "call" {
		t.Fatal("returned early")
	}
	f.check(f.e.Tick(f.ctx))
	if i = f.get(i.ID); i.Status != "completed" || i.Variables["v"] != int64(2) {
		t.Fatal(i.Status, i.Variables)
	}
	var children int
	f.check(f.e.db.QueryRow(f.ctx, "SELECT count(*) FROM orvex_instances WHERE tenant=$1 AND parent=$2", f.tenant, i.ID).Scan(&children))
	if children != 1 {
		t.Fatal(children)
	}
}

func TestRepeatedCall(t *testing.T) {
	f := newFlow(t)
	f.deploy(yamlFlow("Line", "line: string, total: int", `
    A: {type: job, worker: price, results: {total: int}, next: Done}
    Done: {type: end}
`))
	d := yamlFlow("Invoice", "lines: array, totals: array", `
    A: {type: call, process: Line, inputs: {line: "= line"}, results: {total: int}, forEach: {in: lines, as: line, collect: {into: totals, from: total}}, next: Done}
    Done: {type: end}
`)
	i := f.start(f.deploy(d), map[string]any{"lines": []any{"a", "b", "c"}})
	for n, w := range slices.Clone(i.Waits) {
		kid := f.get(w.Correlation)
		if kid.Variables["line"] != []string{"a", "b", "c"}[n] {
			t.Fatal(kid.Variables)
		}
		f.job(kid.ID, "A", "", map[string]any{"total": 10 * (n + 1)})
	}
	i = f.ended(i.ID, d, map[string]verify.Mock{"Line": {Visits: []verify.VisitMock{{Output: map[string]any{"total": 10}}, {Output: map[string]any{"total": 20}}, {Output: map[string]any{"total": 30}}}}}, "S", "A", "Done")
	if !reflect.DeepEqual(i.Variables["totals"], []any{int64(10), int64(20), int64(30)}) {
		t.Fatal(i.Variables)
	}
	// A process that calls itself without end stops at a depth.
	loop := f.start(f.deploy(yamlFlow("Self", "x: int", "    A: {type: call, process: Self, next: Done}\n    Done: {type: end}\n")), nil)
	for range 5 {
		f.check(f.e.Tick(f.ctx))
	}
	var deep int
	f.check(f.e.db.QueryRow(f.ctx, "SELECT count(*) FROM orvex_instances WHERE tenant=$1 AND process='Self'", f.tenant).Scan(&deep))
	if deep != maxCallDepth+1 {
		t.Fatal(deep)
	}
	loop = f.get(loop.ID)
	_, err := f.e.Cancel(f.ctx, f.tenant, loop.ID, loop.Revision)
	f.check(err)
	for range 5 {
		f.check(f.e.Tick(f.ctx))
	}
	f.check(f.e.db.QueryRow(f.ctx, "SELECT count(*) FROM orvex_instances WHERE tenant=$1 AND process='Self' AND status<>'cancelled'", f.tenant).Scan(&deep))
	if deep != 0 {
		t.Fatal(deep)
	}
}

func TestModelErrors(t *testing.T) {
	for want, steps := range map[string]string{
		"always interrupts":     "",
		"duplicate id":          "    A: {type: job, worker: w, next: D, catch: [{error: X, next: D}, {error: X, next: D}]}\n    D: {type: end}\n",
		"only a job, human":     "    A: {type: timer, seconds: 1, forEach: {count: 2}, next: D}\n    D: {type: end}\n",
		"needs in or count":     "    A: {type: job, worker: w, forEach: {as: x}, next: D}\n    D: {type: end}\n",
		"process required":      "    A: {type: call, next: D}\n    D: {type: end}\n",
		"completion condition":  "    A: {type: job, worker: w, forEach: {count: 2, until: missing}, next: D}\n    D: {type: end}\n",
		"requires a compatible": "    A: {type: job, worker: w, results: {r: int}, forEach: {count: 2, collect: {into: v, from: r}}, next: D}\n    D: {type: end}\n",
	} {
		d := yamlFlow("Bad", "v: int", steps)
		if steps == "" {
			d = Definition{Format: ".bpmn", Source: strings.Replace(errorScopes, `id="NoStock"`, `id="NoStock" cancelActivity="false"`, 1)}
		}
		if _, err := d.program(); err == nil || !strings.Contains(err.Error(), want) {
			t.Error(fmt.Sprintf("%q: %v", want, err))
		}
	}
}
