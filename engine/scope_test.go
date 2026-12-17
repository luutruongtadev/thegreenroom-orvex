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

func TestScopeEvents(t *testing.T) {
	db := os.Getenv("ORVEX_TEST_DB")
	if db == "" {
		t.Skip("ORVEX_TEST_DB required")
	}
	data, err := os.ReadFile("../internal/verify/testdata/scoped.bpmn")
	if err != nil {
		t.Fatal(err)
	}
	src := strings.Replace(string(data), "PT3600S", "PT1S", 1)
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
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".bpmn", Source: src})
	check(err)
	start := func(key string) Instance {
		t.Helper()
		i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: key, Variables: map[string]any{"orderId": key}})
		check(err)
		steps := []string{}
		for _, w := range i.Waits {
			steps = append(steps, w.Step)
		}
		slices.Sort(steps)
		// The task waits with the subscriptions of both scopes; work shows first.
		if !slices.Equal(steps, []string{"Approve", "Cancel", "Late", "Withdrawn"}) || i.Status != "human" || i.Step != "Approve" {
			t.Fatal(steps, i.Status, i.Step)
		}
		return i
	}
	done := func(id string, path ...string) Instance {
		t.Helper()
		i, err := e.Get(ctx, tenant, id)
		check(err)
		if i.Status != "completed" || !slices.Equal(i.Path, path) {
			t.Fatal(i.Status, i.Path, i.Waits)
		}
		var rows int
		check(e.db.QueryRow(ctx, "SELECT count(*) FROM orvex_waits WHERE tenant=$1 AND id=$2", tenant, id).Scan(&rows))
		if rows != 0 {
			t.Fatal("subscriptions left behind", rows)
		}
		if _, err := e.Replay(ctx, tenant, id); err != nil {
			t.Fatal(err)
		}
		return i
	}

	// In time: leaving Review ends its timer, and the end ends the process subscription.
	a := start("A")
	_, err = e.Complete(ctx, tenant, a.ID, Command{Step: "Approve", Revision: a.Waits[0].Revision, Output: map[string]any{"approved": true}})
	check(err)
	if i := done(a.ID, "Start", "ReviewStart", "Approve", "ReviewEnd", "Merge", "Done"); i.Variables["approved"] != true {
		t.Fatal(i.Variables)
	}

	// Late: the subprocess timer cuts the review.
	b := start("B")
	time.Sleep(1100 * time.Millisecond)
	check(e.Tick(ctx))
	done(b.ID, "Start", "ReviewStart", "Approve", "Late", "Escalate", "Merge", "Done")
	if _, err := e.Complete(ctx, tenant, b.ID, Command{Step: "Approve", Revision: b.Waits[0].Revision, Output: map[string]any{"approved": true}}); err == nil {
		t.Fatal("completed a cut task")
	}

	// Cancelled: the process-level event subprocess ends everything.
	c := start("C")
	pub, err := e.PublishMessage(ctx, tenant, Message{Name: "cancel-order", CorrelationKey: "C"})
	check(err)
	if pub.Instance.ID != c.ID {
		t.Fatal(pub)
	}
	done(c.ID, "Start", "ReviewStart", "Approve", "Cancel", "Cancelled")

	// Withdrawn: the event subprocess inside Review completes Review.
	d := start("D")
	_, err = e.PublishMessage(ctx, tenant, Message{Name: "withdraw", CorrelationKey: "D"})
	check(err)
	done(d.ID, "Start", "ReviewStart", "Approve", "Withdrawn", "WithdrawEnd", "ReviewEnd", "Merge", "Done")

	// Once an instance has left Review, its messages find no subscription.
	if _, err := e.PublishMessage(ctx, tenant, Message{Name: "withdraw", CorrelationKey: "A"}); err == nil {
		t.Fatal("withdraw reached a finished instance")
	}
}

const audit = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" targetNamespace="x">
<message id="M" name="ping"><extensionElements><zeebe:subscription correlationKey="= key"/></extensionElements></message>
<process id="Audit"><extensionElements><zeebe:properties><zeebe:property name="orvex.variables" value='{"key":"string"}'/></zeebe:properties></extensionElements>
<startEvent id="S"/><sequenceFlow id="a" sourceRef="S" targetRef="Work"/><userTask id="Work"/><sequenceFlow id="b" sourceRef="Work" targetRef="E"/><endEvent id="E"/>
<subProcess id="OnPing" triggeredByEvent="true"><startEvent id="Ping" isInterrupting="false"><messageEventDefinition messageRef="M"/></startEvent>
<sequenceFlow id="c" sourceRef="Ping" targetRef="Note"/><userTask id="Note"/><sequenceFlow id="d" sourceRef="Note" targetRef="PE"/><endEvent id="PE"/></subProcess>
</process></definitions>`

func TestNonInterruptingMessageSubprocess(t *testing.T) {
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
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".bpmn", Source: audit})
	check(err)
	i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "k", Variables: map[string]any{"key": "k"}})
	check(err)
	work := i.Waits[0]
	// Every message starts another side path while the work goes on, as
	// in Camunda: the first keeps the step names, later ones get a token.
	for range 2 {
		_, err := e.PublishMessage(ctx, tenant, Message{Name: "ping", CorrelationKey: "k"})
		check(err)
	}
	i, err = e.Get(ctx, tenant, i.ID)
	check(err)
	waits := map[string]int64{}
	for _, w := range i.Waits {
		waits[w.Step] = w.Revision
	}
	if len(waits) != 4 || waits["Work"] == 0 || waits["Note"] == 0 || waits["Note#1"] == 0 || waits["Ping"] == 0 || i.Status != "human" {
		t.Fatal(i.Waits, i.Status)
	}
	// Operations shows both notes on the Note node.
	nodes := []string{}
	for _, tk := range i.Tokens() {
		nodes = append(nodes, tk.NodeID)
	}
	slices.Sort(nodes)
	if !slices.Equal(nodes, []string{"Note", "Note", "Ping", "Work"}) {
		t.Fatal(nodes)
	}
	_, err = e.Complete(ctx, tenant, i.ID, Command{Step: "Work", Revision: work.Revision})
	check(err)
	// The process stays active, and so does its event subprocess.
	_, err = e.PublishMessage(ctx, tenant, Message{Name: "ping", CorrelationKey: "k"})
	check(err)
	i, err = e.Get(ctx, tenant, i.ID)
	check(err)
	fresh, err := Open(ctx, db)
	check(err)
	defer fresh.Close()
	pending := slices.Clone(i.Waits)
	slices.Reverse(pending)
	for _, w := range pending {
		if base(w.Step) != "Note" {
			continue
		}
		if i, err = fresh.Complete(ctx, tenant, i.ID, Command{Step: w.Step, Revision: w.Revision}); err != nil {
			t.Fatal(w.Step, err)
		}
	}
	f, err := fresh.Fixture(ctx, tenant, i.ID)
	check(err)
	if len(f.Suite.Mocks["ping"].RepeatAt) != 2 {
		t.Fatal(f)
	}
	if i.Status != "completed" || len(i.Waits) != 0 || !slices.Equal(i.Path, []string{"S", "Work", "Ping", "Note", "Ping", "Note", "E", "Ping", "Note", "PE", "PE", "PE"}) {
		t.Fatal(i.Status, i.Path, i.Waits)
	}
	if _, err := e.Replay(ctx, tenant, i.ID); err != nil {
		t.Fatal(err)
	}
}

func TestCalledDecision(t *testing.T) {
	db := os.Getenv("ORVEX_TEST_DB")
	if db == "" {
		t.Skip("ORVEX_TEST_DB required")
	}
	table, err := os.ReadFile("../internal/verify/testdata/tiers.dmn")
	if err != nil {
		t.Fatal(err)
	}
	src := `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" targetNamespace="x">
<process id="Offer"><extensionElements><zeebe:properties><zeebe:property name="orvex.variables" value='{"amount":"int","customer":"object","customer.country":"string"}'/></zeebe:properties></extensionElements>
<startEvent id="S"/><sequenceFlow id="a" sourceRef="S" targetRef="Tier"/>
<businessRuleTask id="Tier"><extensionElements><zeebe:calledDecision decisionId="tier" resultVariable="offer"/></extensionElements></businessRuleTask>
<sequenceFlow id="b" sourceRef="Tier" targetRef="Wait"/><userTask id="Wait"/><sequenceFlow id="c" sourceRef="Wait" targetRef="E"/><endEvent id="E"/></process></definitions>`
	ctx := context.Background()
	tenant := uuid.NewString()
	e, err := Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if _, err := e.Deploy(ctx, tenant, Definition{Format: ".bpmn", Source: src}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatal("deployed without the DMN file", err)
	}
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".bpmn", Source: src, Decisions: []string{string(table)}})
	if err != nil {
		t.Fatal(err)
	}
	i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "o", Variables: map[string]any{"amount": int64(5000), "customer": map[string]any{"country": "SG"}}})
	if err != nil {
		t.Fatal(err)
	}
	offer, _ := i.Variables["offer"].(map[string]any)
	if offer["tier"] != "gold" || offer["limit"] != int64(50) || i.Decisions[0] != "Tier.rules[0]" {
		t.Fatal(i.Variables, i.Decisions)
	}
	// The table is bound to the version: a stored definition keeps it.
	d, err := e.Definition(ctx, tenant, dep.Version)
	if err != nil || len(d.Decisions) != 1 {
		t.Fatal(err, d.Decisions)
	}
	if _, err := e.Replay(ctx, tenant, i.ID); err != nil {
		t.Fatal(err)
	}
	// No rule matches small amounts: the start is refused.
	if _, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "p", Variables: map[string]any{"amount": int64(5), "customer": map[string]any{"country": "SG"}}}); err == nil {
		t.Fatal("started without a matching rule")
	}
}

func TestNonInterruptingScopeTimer(t *testing.T) {
	db := os.Getenv("ORVEX_TEST_DB")
	if db == "" {
		t.Skip("ORVEX_TEST_DB required")
	}
	src := `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" targetNamespace="x">
<process id="Nudge"><startEvent id="S"/><sequenceFlow id="a" sourceRef="S" targetRef="Sub"/>
<subProcess id="Sub"><startEvent id="In"/><sequenceFlow id="b" sourceRef="In" targetRef="Work"/><userTask id="Work"/><sequenceFlow id="c" sourceRef="Work" targetRef="Out"/><endEvent id="Out"/></subProcess>
<boundaryEvent id="Late" attachedToRef="Sub" cancelActivity="false"><timerEventDefinition><timeDuration>PT1S</timeDuration></timerEventDefinition></boundaryEvent>
<sequenceFlow id="d" sourceRef="Late" targetRef="Remind"/><userTask id="Remind"/><sequenceFlow id="e" sourceRef="Remind" targetRef="Reminded"/><endEvent id="Reminded"/>
<sequenceFlow id="f" sourceRef="Sub" targetRef="E"/><endEvent id="E"/></process></definitions>`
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
	i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "n"})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond)
	if err := e.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	i, err = e.Get(ctx, tenant, i.ID)
	if err != nil {
		t.Fatal(err)
	}
	steps := map[string]int64{}
	for _, w := range i.Waits {
		steps[w.Step] = w.Revision
	}
	if len(steps) != 2 || steps["Work"] == 0 || steps["Remind"] == 0 {
		t.Fatal("the timer must leave the work running", i.Waits)
	}
	for _, step := range []string{"Work", "Remind"} {
		if i, err = e.Complete(ctx, tenant, i.ID, Command{Step: step, Revision: steps[step]}); err != nil {
			t.Fatal(step, err)
		}
	}
	if i.Status != "completed" {
		t.Fatal(i.Status, i.Waits)
	}
	if _, err := e.Replay(ctx, tenant, i.ID); err != nil {
		t.Fatal(err)
	}
}

const guarded = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" targetNamespace="x">
<message id="M" name="cancel"><extensionElements><zeebe:subscription correlationKey="= orderId"/></extensionElements></message>
<process id="Guarded"><extensionElements><zeebe:properties><zeebe:property name="orvex.variables" value='{"orderId":"string"}'/></zeebe:properties></extensionElements>
<startEvent id="S"/><sequenceFlow id="a" sourceRef="S" targetRef="Approve"/><userTask id="Approve"/><sequenceFlow id="b" sourceRef="Approve" targetRef="E"/><endEvent id="E"/>
<boundaryEvent id="Late" attachedToRef="Approve"><timerEventDefinition><timeDuration>PT1H</timeDuration></timerEventDefinition></boundaryEvent>
<sequenceFlow id="c" sourceRef="Late" targetRef="Escalated"/><endEvent id="Escalated"/>
<boundaryEvent id="Cancel" attachedToRef="Approve"><messageEventDefinition messageRef="M"/></boundaryEvent>
<sequenceFlow id="d" sourceRef="Cancel" targetRef="Cancelled"/><endEvent id="Cancelled"/>
<boundaryEvent id="Remind" attachedToRef="Approve" cancelActivity="false"><timerEventDefinition><timeCycle>R2/PT1S</timeCycle></timerEventDefinition></boundaryEvent>
<sequenceFlow id="e" sourceRef="Remind" targetRef="Nudge"/><userTask id="Nudge"/><sequenceFlow id="f" sourceRef="Nudge" targetRef="Nudged"/><endEvent id="Nudged"/>
</process></definitions>`

func TestTaskBoundaries(t *testing.T) {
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
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".bpmn", Source: guarded})
	check(err)
	i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "A", Variables: map[string]any{"orderId": "A"}})
	check(err)
	steps := func() []string {
		t.Helper()
		i, err = e.Get(ctx, tenant, i.ID)
		check(err)
		out := []string{}
		for _, w := range i.Waits {
			out = append(out, w.Step)
		}
		slices.Sort(out)
		return out
	}
	// Three boundaries on one task: the first timer on the task, the others
	// as subscriptions.
	if got := steps(); !slices.Equal(got, []string{"Approve", "Cancel", "Remind"}) || !slices.ContainsFunc(i.Waits, func(w Wait) bool { return w.Step == "Approve" && w.Deadline != nil }) {
		t.Fatal(got)
	}
	// The cycle fires twice, each run on its own token.
	for range 2 {
		time.Sleep(1050 * time.Millisecond)
		check(e.Tick(ctx))
	}
	if got := steps(); !slices.Equal(got, []string{"Approve", "Cancel", "Nudge", "Nudge#1"}) {
		t.Fatal(got)
	}
	// The message interrupts the task; the reminders already started go on.
	_, err = e.PublishMessage(ctx, tenant, Message{Name: "cancel", CorrelationKey: "A"})
	check(err)
	if got := steps(); !slices.Equal(got, []string{"Nudge", "Nudge#1"}) {
		t.Fatal(got)
	}
	var rows int
	check(e.db.QueryRow(ctx, "SELECT count(*) FROM orvex_waits WHERE tenant=$1 AND id=$2 AND deadline IS NOT NULL", tenant, i.ID).Scan(&rows))
	if rows != 0 {
		t.Fatal("the task timer outlived the task")
	}
	for _, w := range i.Waits {
		i, err = e.Complete(ctx, tenant, i.ID, Command{Step: w.Step, Revision: w.Revision})
		check(err)
	}
	if i.Status != "completed" || !slices.Contains(i.Path, "Cancelled") || slices.Contains(i.Path, "E") {
		t.Fatal(i.Status, i.Path)
	}
	if _, err := e.Replay(ctx, tenant, i.ID); err != nil {
		t.Fatal(err)
	}

	// Completing the task ends its subscriptions.
	b, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "B", Variables: map[string]any{"orderId": "B"}})
	check(err)
	b, err = e.Complete(ctx, tenant, b.ID, Command{Step: "Approve", Revision: b.Waits[0].Revision})
	check(err)
	if b.Status != "completed" || len(b.Waits) != 0 {
		t.Fatal(b.Status, b.Waits)
	}
	if _, err := e.PublishMessage(ctx, tenant, Message{Name: "cancel", CorrelationKey: "B"}); err == nil {
		t.Fatal("cancel reached a completed task")
	}
}

func TestEventSubprocessKeepsBoundary(t *testing.T) {
	db := os.Getenv("ORVEX_TEST_DB")
	if db == "" {
		t.Skip("ORVEX_TEST_DB required")
	}
	data, err := os.ReadFile("../internal/verify/testdata/scoped.bpmn")
	if err != nil {
		t.Fatal(err)
	}
	// Withdrawing asks for a confirmation that can itself run late.
	src := strings.Replace(string(data), "PT3600S", "PT1S", 1)
	src = strings.Replace(src, `<sequenceFlow id="f4" sourceRef="Withdrawn" targetRef="WithdrawEnd"/>`,
		`<sequenceFlow id="f4" sourceRef="Withdrawn" targetRef="Confirm"/><userTask id="Confirm"/><sequenceFlow id="f4b" sourceRef="Confirm" targetRef="WithdrawEnd"/>`, 1)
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
	i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "W", Variables: map[string]any{"orderId": "W"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.PublishMessage(ctx, tenant, Message{Name: "withdraw", CorrelationKey: "W"}); err != nil {
		t.Fatal(err)
	}
	// The subprocess timer still runs and cuts the confirmation.
	time.Sleep(1100 * time.Millisecond)
	if err := e.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	i, err = e.Get(ctx, tenant, i.ID)
	if err != nil {
		t.Fatal(err)
	}
	if i.Status != "completed" || !slices.Equal(i.Path, []string{"Start", "ReviewStart", "Approve", "Withdrawn", "Confirm", "Late", "Escalate", "Merge", "Done"}) {
		t.Fatal(i.Status, i.Path, i.Waits)
	}
	if _, err := e.Replay(ctx, tenant, i.ID); err != nil {
		t.Fatal(err)
	}
}
