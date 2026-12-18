package engine

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// rework loops back: Review sends the work to Fix, and Fix returns to Code
// for another round. Code has two incoming flows and so does Done.
const rework = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Rework}
spec:
  variables: {ok: bool, skip: bool}
  start: Check
  steps:
    Check:
      type: choice
      routes:
        - {when: "skip", next: Done}
        - {next: Code}
    Code:
      type: job
      worker: code
      actions:
        - {tool: deploy, decision: allow}
      next: Review
    Review:
      type: human
      form: {ok: bool}
      next: Decide
    Decide:
      type: choice
      routes:
        - {when: "ok", next: Done}
        - {next: Fix}
    Fix: {type: human, next: Code}
    Done: {type: end}
`

func TestLoopBack(t *testing.T) {
	db := os.Getenv("ORVEX_TEST_DB")
	if db == "" {
		t.Skip("ORVEX_TEST_DB required")
	}
	ctx := context.Background()
	tenant := uuid.NewString()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	e, err := Open(ctx, db)
	check(err)
	defer e.Close()
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: rework})
	check(err)
	i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: uuid.NewString(), Variables: map[string]any{"skip": false}})
	check(err)

	code := func(visit int) {
		t.Helper()
		job, err := e.Claim(ctx, tenant, "code")
		check(err)
		if job.Step != "Code" || job.Visit() != visit {
			t.Fatal(job.Step, job.Visit())
		}
		cmd := Command{Step: job.Step, Revision: job.Revision, Lease: job.Lease}
		// The same key on a later visit is a new action, not the old one.
		a, err := e.RequestAction(ctx, tenant, job.ID, cmd, ActionRequest{Key: "call-1", Tool: "deploy"})
		check(err)
		want := "call-1"
		if visit > 1 {
			want = "call-1@2"
		}
		if a.Key != want || !a.Permitted() {
			t.Fatal(a)
		}
		_, err = e.Complete(ctx, tenant, job.ID, cmd)
		check(err)
	}
	human := func(step string, out map[string]any) {
		t.Helper()
		cur, err := e.Get(ctx, tenant, i.ID)
		check(err)
		if cur.Step != step || cur.Status != "human" {
			t.Fatal(cur.Step, cur.Status)
		}
		_, err = e.Complete(ctx, tenant, i.ID, Command{Step: step, Revision: cur.Revision, Output: out})
		check(err)
	}
	code(1)
	human("Review", map[string]any{"ok": false})
	human("Fix", nil)
	code(2)
	human("Review", map[string]any{"ok": true})
	done, err := e.Get(ctx, tenant, i.ID)
	check(err)
	want := []string{"Start", "Check", "Code", "Review", "Decide", "Fix", "Code", "Review", "Decide", "Done"}
	if done.Status != "completed" || !slices.Equal(done.Path[len(done.Path)-len(want)+1:], want[1:]) {
		t.Fatal(done.Status, done.Path)
	}

	if _, err := e.Diagram(ctx, tenant, i.ID, false); err != nil {
		t.Fatal(err)
	}

	// The other incoming flow of Done.
	skip, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: uuid.NewString(), Variables: map[string]any{"skip": true}})
	check(err)
	if skip.Status != "completed" {
		t.Fatal(skip.Status, skip.Path)
	}
}

func TestLoopNeedsAWait(t *testing.T) {
	db := os.Getenv("ORVEX_TEST_DB")
	if db == "" {
		t.Skip("ORVEX_TEST_DB required")
	}
	ctx := context.Background()
	tenant := uuid.NewString()
	e, err := Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	spin := strings.Replace(rework, "Fix: {type: human, next: Code}", "Fix: {type: choice, next: Check}", 1)
	spin = strings.Replace(spin, `- {when: "skip", next: Done}`, `- {when: "skip", next: Fix}`, 1)
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: spin})
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: uuid.NewString(), Variables: map[string]any{"skip": true}})
	if err == nil || !strings.Contains(err.Error(), "without waiting") {
		t.Fatal(err)
	}

	// Branches of a parallel gateway meet at a task only through a join.
	fork := `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Twice}
spec:
  start: Fork
  steps:
    Fork: {type: parallel, next: [A, B]}
    A: {type: choice, next: Work}
    B: {type: choice, next: Work}
    Work: {type: human, next: Done}
    Done: {type: end}
`
	if _, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: fork}); err == nil || !strings.Contains(err.Error(), "parallel join") {
		t.Fatal(err)
	}
}

// review loops around a parallel block: both checks run again each round.
const parallelRework = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: ParallelRework}
spec:
  variables: {ok: bool}
  start: Code
  steps:
    Code: {type: human, next: Fork}
    Fork: {type: parallel, next: [Lint, Test]}
    Lint: {type: job, worker: lint, next: Join}
    Test: {type: job, worker: test, next: Join}
    Join: {type: parallel, next: Review}
    Review:
      type: human
      form: {ok: bool}
      next: Decide
    Decide:
      type: choice
      routes:
        - {when: "ok", next: Done}
        - {next: Code}
    Done: {type: end}
`

// raceLoop waits for a payment; each reminder goes back to the race.
const raceLoop = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: RaceLoop}
spec:
  variables: {orderId: string}
  start: Wait
  steps:
    Wait: {type: event, next: [Paid, Later]}
    Paid:
      type: message
      message: payment-received
      correlation: "= orderId"
      next: Done
    Later: {type: timer, seconds: 1, next: Remind}
    Remind: {type: human, next: Wait}
    Done: {type: end}
`

// inclusive notifies by every channel that applies and joins those taken.
const inclusive = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Notify}
spec:
  variables: {mail: bool, sms: bool}
  start: Pick
  steps:
    Pick:
      type: inclusive
      routes:
        - {when: "mail", next: Mail}
        - {when: "sms", next: Sms}
        - {next: Log}
    Mail: {type: job, worker: mail, next: Sent}
    Sms: {type: job, worker: sms, next: Sent}
    Log: {type: job, worker: log, next: Sent}
    Sent: {type: inclusive, next: Done}
    Done: {type: end}
`

func TestLoopsWithConcurrency(t *testing.T) {
	db := os.Getenv("ORVEX_TEST_DB")
	if db == "" {
		t.Skip("ORVEX_TEST_DB required")
	}
	ctx := context.Background()
	tenant := uuid.NewString()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	e, err := Open(ctx, db)
	check(err)
	defer e.Close()
	deploy := func(format, src string) Deployment {
		t.Helper()
		dep, err := e.Deploy(ctx, tenant, Definition{Format: format, Source: src})
		check(err)
		return dep
	}
	start := func(dep Deployment, vars map[string]any) Instance {
		t.Helper()
		i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: uuid.NewString(), Variables: vars})
		check(err)
		return i
	}
	human := func(id, step string, out map[string]any) Instance {
		t.Helper()
		cur, err := e.Get(ctx, tenant, id)
		check(err)
		var rev int64 = -1
		for _, w := range cur.Waits {
			if w.Step == step && w.Status == "human" {
				rev = w.Revision
			}
		}
		if rev < 0 {
			t.Fatal(step, "not waiting:", cur.Waits)
		}
		i, err := e.Complete(ctx, tenant, id, Command{Step: step, Revision: rev, Output: out})
		check(err)
		return i
	}
	job := func(worker string) Claim {
		t.Helper()
		j, err := e.Claim(ctx, tenant, worker)
		check(err)
		_, err = e.Complete(ctx, tenant, j.ID, Command{Step: j.Step, Revision: j.Revision, Lease: j.Lease})
		check(err)
		return j
	}
	replay := func(id string) {
		t.Helper()
		if _, err := e.Replay(ctx, tenant, id); err != nil {
			t.Fatal("replay:", err)
		}
	}

	// A parallel block inside a loop forks and joins again each round.
	i := start(deploy(".yaml", parallelRework), nil)
	for round := 1; round <= 2; round++ {
		human(i.ID, "Code", nil)
		if j := job("lint"); j.Visit() != round {
			t.Fatal("lint visit", j.Visit())
		}
		job("test")
		i = human(i.ID, "Review", map[string]any{"ok": round == 2})
	}
	if i.Status != "completed" || len(i.Arrivals) != 0 {
		t.Fatal(i.Status, i.Path, i.Arrivals)
	}
	replay(i.ID)

	// An event gateway in a loop races again after each reminder.
	i = start(deploy(".yaml", raceLoop), map[string]any{"orderId": "R-1"})
	time.Sleep(1100 * time.Millisecond)
	check(e.Tick(ctx))
	i = human(i.ID, "Remind", nil)
	steps := []string{}
	for _, w := range i.Waits {
		steps = append(steps, w.Step)
	}
	slices.Sort(steps)
	if !slices.Equal(steps, []string{"Later", "Paid"}) {
		t.Fatal(steps)
	}
	i, err = e.Correlate(ctx, tenant, Message{Name: "payment-received", CorrelationKey: "R-1"})
	check(err)
	if i.Status != "completed" {
		t.Fatal(i.Status, i.Waits)
	}
	replay(i.ID)

	// An inclusive gateway runs the routes whose condition holds and joins
	// only those; the default runs when none holds.
	notify := deploy(".yaml", inclusive)
	both := start(notify, map[string]any{"mail": true, "sms": true})
	job("mail")
	if cur, _ := e.Get(ctx, tenant, both.ID); cur.Status == "completed" {
		t.Fatal("joined before sms")
	}
	job("sms")
	one := start(notify, map[string]any{"mail": false, "sms": true})
	job("sms")
	none := start(notify, map[string]any{"mail": false, "sms": false})
	job("log")
	for _, id := range []string{both.ID, one.ID, none.ID} {
		cur, err := e.Get(ctx, tenant, id)
		check(err)
		if cur.Status != "completed" || len(cur.Arrivals) != 0 || count(cur.Path, "Sent") != 1 {
			t.Fatal(id, cur.Status, cur.Path)
		}
		replay(id)
	}
}

func TestLoopThroughASubprocess(t *testing.T) {
	db := os.Getenv("ORVEX_TEST_DB")
	if db == "" {
		t.Skip("ORVEX_TEST_DB required")
	}
	data, err := os.ReadFile("../internal/verify/testdata/scoped.bpmn")
	if err != nil {
		t.Fatal(err)
	}
	// Going back into the subprocess with its boundary timer and event
	// subprocess subscribes to their events again.
	src := strings.Replace(string(data), `<sequenceFlow id="f8" sourceRef="Merge" targetRef="Done"/>`,
		`<sequenceFlow id="f8" sourceRef="Merge" targetRef="Again"/>
    <exclusiveGateway id="Again" default="f8b"/>
    <sequenceFlow id="f8a" sourceRef="Again" targetRef="Review"><conditionExpression>= approved = false</conditionExpression></sequenceFlow>
    <sequenceFlow id="f8b" sourceRef="Again" targetRef="Done"/>`, 1)
	ctx := context.Background()
	tenant := uuid.NewString()
	e, err := Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".bpmn", Source: src})
	if err != nil {
		t.Fatal(err)
	}
	i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "O-9", Variables: map[string]any{"orderId": "O-9", "approved": false}})
	if err != nil {
		t.Fatal(err)
	}
	waiting := func(i Instance) []string {
		steps := []string{}
		for _, w := range i.Waits {
			steps = append(steps, w.Step)
		}
		slices.Sort(steps)
		return steps
	}
	want := []string{"Approve", "Cancel", "Late", "Withdrawn"}
	for _, approved := range []bool{false, true} {
		if got := waiting(i); !slices.Equal(got, want) {
			t.Fatal(got)
		}
		i, err = e.Complete(ctx, tenant, i.ID, Command{Step: "Approve", Revision: i.Revision, Output: map[string]any{"approved": approved}})
		if err != nil {
			t.Fatal(err)
		}
	}
	if i.Status != "completed" || count(i.Path, "Approve") != 2 {
		t.Fatal(i.Status, i.Path)
	}
	if _, err := e.Replay(ctx, tenant, i.ID); err != nil {
		t.Fatal(err)
	}
}

func count(path []string, id string) int {
	n := 0
	for _, s := range path {
		if s == id {
			n++
		}
	}
	return n
}
