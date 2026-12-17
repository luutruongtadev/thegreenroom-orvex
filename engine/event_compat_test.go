package engine

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

func scopedSource(t *testing.T) string {
	data, err := os.ReadFile("../internal/verify/testdata/scoped.bpmn")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func checkTrace(t *testing.T, source string, mocks map[string]verify.Mock, expect []string) {
	t.Helper()
	src := verify.Source{Format: ".bpmn", Source: source}
	suite := verify.Suite{Mocks: mocks, Cases: []verify.Case{{ID: "case", Variables: map[string]any{"orderId": "A"}}}}
	report, err := verify.Compare(context.Background(), verify.Request{Before: src, After: src, Suite: suite})
	if err != nil {
		t.Fatal(err)
	}
	if got := report.Cases[0].After.Path; !slices.Equal(got, expect) {
		t.Fatal(got, expect)
	}
}

func startOrder(t *testing.T, e *Engine, tenant, source, key string) Instance {
	t.Helper()
	ctx := context.Background()
	d, err := e.Deploy(ctx, tenant, Definition{Format: ".bpmn", Source: source})
	if err != nil {
		t.Fatal(err)
	}
	i, err := e.Start(ctx, tenant, StartRequest{Deployment: d, BusinessKey: key, Variables: map[string]any{"orderId": key}})
	if err != nil {
		t.Fatal(err)
	}
	return i
}
func TestOuterBoundaryDuringHandler(t *testing.T) {
	source := strings.Replace(scopedSource(t), `<endEvent id="WithdrawEnd"/>`, `<userTask id="WithdrawEnd"/><sequenceFlow id="wf" sourceRef="WithdrawEnd" targetRef="HandlerDone"/><endEvent id="HandlerDone"/>`, 1)
	expected := []string{"Start", "ReviewStart", "Approve", "Withdrawn", "WithdrawEnd", "Late", "Escalate", "Merge", "Done"}
	checkTrace(t, source, map[string]verify.Mock{"Approve": {Seconds: 300}, "withdraw": {Seconds: 4}, "WithdrawEnd": {Seconds: 4000}}, expected)
	e := testRuntime(t)
	ctx := context.Background()
	tenant := uuid.NewString()
	i := startOrder(t, e, tenant, source, "A")
	pub, err := e.PublishMessage(ctx, tenant, Message{Name: "withdraw", CorrelationKey: "A"})
	if err != nil || pub.Instance.Step != "WithdrawEnd" {
		t.Fatal(pub, err)
	}
	// For the real wall clock test, use a message boundary instead.
	if !slices.ContainsFunc(pub.Instance.Waits, func(w Wait) bool { return w.Step == "Late" && w.Revision == 1 }) {
		t.Fatal(pub.Instance.Waits)
	}
	_, err = e.Cancel(ctx, tenant, i.ID, pub.Instance.Revision)
	if err != nil {
		t.Fatal(err)
	}
	source = strings.Replace(source, `<timerEventDefinition><timeDuration>PT3600S</timeDuration></timerEventDefinition>`, `<messageEventDefinition messageRef="Msg_late"/>`, 1)
	source = strings.Replace(source, `<process id="Scoped"`, `<message id="Msg_late" name="late"><extensionElements><zeebe:subscription correlationKey="= orderId"/></extensionElements></message><process id="Scoped"`, 1)
	checkTrace(t, source, map[string]verify.Mock{"Approve": {Seconds: 300}, "withdraw": {Seconds: 4}, "WithdrawEnd": {Seconds: 50}, "late": {Seconds: 20}}, expected)
	i = startOrder(t, e, tenant, source, "B")
	for _, name := range []string{"withdraw", "late"} {
		pub, err = e.PublishMessage(ctx, tenant, Message{Name: name, CorrelationKey: "B"})
		if err != nil {
			t.Fatal(err)
		}
	}
	if pub.Instance.Status != "completed" || !slices.Equal(pub.Instance.Path, expected) {
		t.Fatal(pub.Instance)
	}
	if _, err = e.Replay(ctx, tenant, i.ID); err != nil {
		t.Fatal(err)
	}
}

func TestTaskBoundaryMessage(t *testing.T) {
	for _, job := range []bool{false, true} {
		source := scopedSource(t)
		a, b := strings.Index(source, "    <boundaryEvent"), strings.Index(source, `    <exclusiveGateway id="Merge"`)
		source = source[:a] + `<sequenceFlow id="f6" sourceRef="Review" targetRef="Merge"/> ` + source[b:]
		source = strings.Replace(source, `<process id="Scoped"`, `<message id="Msg_late" name="late"><extensionElements><zeebe:subscription correlationKey="= orderId"/></extensionElements></message><process id="Scoped"`, 1)
		source = strings.Replace(source, `<endEvent id="ReviewEnd"/>`, `<boundaryEvent id="Late" attachedToRef="Approve"><messageEventDefinition messageRef="Msg_late"/></boundaryEvent><sequenceFlow id="lateFlow" sourceRef="Late" targetRef="ReviewEnd"/><endEvent id="ReviewEnd"/>`, 1)
		if job {
			a, b := strings.Index(source, "<userTask"), strings.Index(source, "</userTask>")+len("</userTask>")
			source = source[:a] + `<serviceTask id="Approve"><extensionElements><zeebe:taskDefinition type="Approve"/></extensionElements></serviceTask>` + source[b:]
		}
		expected := []string{"Start", "ReviewStart", "Approve", "Late", "ReviewEnd", "Merge", "Done"}
		checkTrace(t, source, map[string]verify.Mock{"Approve": {Seconds: 50}, "late": {Seconds: 20}}, expected)
		p, err := (Definition{Format: ".bpmn", Source: source}).program()
		if err != nil {
			t.Fatal(err)
		}
		if !job && (Policy{Approval: "Approve"}).check(p) == nil {
			t.Fatal("boundary bypassed required approval")
		}
		e := testRuntime(t)
		ctx := context.Background()
		tenant := uuid.NewString()
		i := startOrder(t, e, tenant, source, "A")
		cmd := Command{Revision: i.Revision, Step: "Approve"}
		if job {
			claim, err := e.Claim(ctx, tenant, "Approve")
			if err != nil {
				t.Fatal(err)
			}
			cmd.Lease = claim.Lease
		}
		pub, err := e.PublishMessage(ctx, tenant, Message{Name: "late", CorrelationKey: "A"})
		if err != nil || pub.Instance.Status != "completed" || !slices.Equal(pub.Instance.Path, expected) {
			t.Fatal(pub, err)
		}
		if _, err = e.Complete(ctx, tenant, i.ID, cmd); !errors.Is(err, ErrConflict) {
			t.Fatal(err)
		}
		if _, err = e.Replay(ctx, tenant, i.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRepeatedTaskBoundary(t *testing.T) {
	source := strings.Replace(audit, `<subProcess id="OnPing" triggeredByEvent="true"><startEvent id="Ping" isInterrupting="false"><messageEventDefinition messageRef="M"/></startEvent>`, `<boundaryEvent id="Ping" cancelActivity="false" attachedToRef="Work"><messageEventDefinition messageRef="M"/></boundaryEvent>`, 1)
	source = strings.Replace(source, "</subProcess>", "", 1)
	source = strings.ReplaceAll(source, "key", "orderId")
	checkTrace(t, source, map[string]verify.Mock{"Work": {Seconds: 10}, "ping": {Seconds: 1, RepeatAt: []int64{3, 12}}}, []string{"S", "Work", "E", "Ping", "Note", "PE", "Ping", "Note", "PE"})
	ctx := context.Background()
	e := testRuntime(t)
	tenant := uuid.NewString()
	i := startOrder(t, e, tenant, source, "A")
	for range 2 {
		pub, err := e.PublishMessage(ctx, tenant, Message{Name: "ping", CorrelationKey: "A"})
		if err != nil {
			t.Fatal(err)
		}
		note := pub.Instance.Waits[len(pub.Instance.Waits)-1]
		if base(note.Step) != "Note" {
			t.Fatal(note)
		}
		if _, err = e.Complete(ctx, tenant, i.ID, Command{Step: note.Step, Revision: note.Revision}); err != nil {
			t.Fatal(err)
		}
	}
	done, err := e.Complete(ctx, tenant, i.ID, Command{Step: "Work", Revision: 1})
	if err != nil || done.Status != "completed" {
		t.Fatal(done, err)
	}
	if _, err = e.PublishMessage(ctx, tenant, Message{Name: "ping", CorrelationKey: "A"}); err != ErrNoSubscription {
		t.Fatal(err)
	}
	if _, err = e.Replay(ctx, tenant, i.ID); err != nil {
		t.Fatal(err)
	}
}

func TestEmbeddedHandlerDelaysExit(t *testing.T) {
	source := strings.NewReplacer(`<startEvent id="Withdrawn">`, `<startEvent id="Withdrawn" isInterrupting="false">`, `<endEvent id="WithdrawEnd"/>`, `<userTask id="Hold"/><sequenceFlow id="wh" sourceRef="Hold" targetRef="WithdrawEnd"/><endEvent id="WithdrawEnd"/>`, `targetRef="WithdrawEnd"`, `targetRef="Hold"`).Replace(scopedSource(t))
	checkTrace(t, source, map[string]verify.Mock{"Approve": {Seconds: 10, Output: map[string]any{"approved": true}}, "withdraw": {Seconds: 1}, "Hold": {Seconds: 20}}, []string{"Start", "ReviewStart", "Approve", "Withdrawn", "Hold", "WithdrawEnd", "ReviewEnd", "Merge", "Done"})
	e := testRuntime(t)
	ctx := context.Background()
	tenant := uuid.NewString()
	i := startOrder(t, e, tenant, source, "A")
	send := func() Instance {
		pub, err := e.PublishMessage(ctx, tenant, Message{Name: "withdraw", CorrelationKey: "A"})
		if err != nil {
			t.Fatal(err)
		}
		return pub.Instance
	}
	i = send()
	i, err := e.Complete(ctx, tenant, i.ID, Command{Step: "Approve", Revision: i.Revision, Output: map[string]any{"approved": true}})
	if err != nil || slices.Contains(i.Path, "ReviewEnd") || len(i.Deferred) != 1 {
		t.Fatal(err, i.Path, i.Deferred)
	}
	i = send()
	for _, step := range []string{"Hold#1", "Hold"} {
		i, err = e.Complete(ctx, tenant, i.ID, Command{Step: step, Revision: i.Revision})
		if err != nil {
			t.Fatal(err)
		}
	}
	if i.Status != "completed" || !slices.Equal(i.Path, []string{"Start", "ReviewStart", "Approve", "Withdrawn", "Hold", "Withdrawn", "Hold", "WithdrawEnd", "WithdrawEnd", "ReviewEnd", "Merge", "Done"}) {
		t.Fatal(i.Path)
	}
	if _, err = e.Replay(ctx, tenant, i.ID); err != nil {
		t.Fatal(err)
	}
}
