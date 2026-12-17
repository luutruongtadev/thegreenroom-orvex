package verify

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/workflow"
	"os"
	"strings"
	"testing"
)

func TestMappingReview(t *testing.T) {
	b, err := os.ReadFile("../../examples/review.yaml")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../examples/review-suite.json")
	if err != nil {
		t.Fatal(err)
	}
	var suite Suite
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err = d.Decode(&suite); err != nil {
		t.Fatal(err)
	}
	src := Source{".yaml", string(b)}
	for _, change := range [][2]string{{"= customer.id", "= missing"}, {"rating: int", "rating: bool"}, {"customer.level: tier", "customer.id: tier, customer.level: tier"}, {"tier: string", "tier: bool"}} {
		s := strings.Replace(src.Source, change[0], change[1], 1)
		if change[0] == "customer.level: tier" {
			s = strings.Replace(s, "score: rating", "customer.id: rating", 1)
			s = strings.Replace(s, "rating: int", "rating: string", 1)
		}
		if _, err = Compile(Source{".yaml", s}, nil); err == nil {
			t.Fatal("accepted", change)
		}
	}
	after := Source{".yaml", strings.Replace(src.Source, "customerId:", "unexpected:", 1)}
	suite.FailOnMappingChange = true
	r, err := Compare(context.Background(), Request{src, after, suite})
	if err != nil {
		t.Fatal(err)
	}
	if r.MappingChanges != 1 || r.Violations != 1 || r.Cases[0].Before.Now != 4 || r.Cases[0].Before.Inputs["Review"]["risk"] != int64(92) || r.Cases[0].After.Variables["approved"] != true {
		t.Fatal(r)
	}
}

func TestBPMNMappingRoundTrip(t *testing.T) {
	xml := `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:zeebe="http://camunda.org/schema/zeebe/1.0">
 <process id="P">
 <extensionElements><zeebe:properties><zeebe:property name="orvex.variables" value='{"customer":"object","customer.id":"string","approved":"bool"}'/></zeebe:properties></extensionElements>
 <startEvent id="S"/>
 <userTask id="Review"><extensionElements>
 <zeebe:assignmentDefinition assignee="alice"/>
 <zeebe:ioMapping><zeebe:input target="id" source="= customer.id"/><zeebe:output source="accept" target="approved"/></zeebe:ioMapping>
 <zeebe:properties><zeebe:property name="orvex.form" value='{"accept":"bool"}'/></zeebe:properties>
 </extensionElements></userTask>
 <endEvent id="E"/>
 <sequenceFlow id="a" sourceRef="S" targetRef="Review"/><sequenceFlow id="b" sourceRef="Review" targetRef="E"/>
 </process></definitions>`
	g, err := workflow.Parse(strings.NewReader(xml), ".bpmn")
	if err != nil {
		t.Fatal(err)
	}
	native, err := workflow.Native(g)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(native)
	if err != nil {
		t.Fatal(err)
	}
	suite := Suite{Mocks: map[string]Mock{"Review": {Output: map[string]any{"accept": true}}}, Cases: []Case{{ID: "case", Variables: map[string]any{"customer": map[string]any{"id": "C"}}}}}
	report, err := Compare(context.Background(), Request{Source{".bpmn", xml}, Source{".json", string(raw)}, suite})
	if err != nil {
		t.Fatal(err)
	}
	if report.Changed != 0 || report.Cases[0].After.Inputs["Review"]["id"] != "C" || report.Cases[0].After.Variables["approved"] != true || !strings.Contains(string(raw), `"assignee":"alice"`) {
		t.Fatal(report)
	}
}
func TestSiblingIsolation(t *testing.T) {
	src := Source{".yaml", `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Isolation}
spec:
  variables: {balance: int}
  start: Fork
  steps:
    Fork: {type: parallel, next: [Update, Pause]}
    Update: {type: job, worker: update, results: {balance: int}, next: Join}
    Pause: {type: timer, seconds: 1, next: Read}
    Read: {type: job, worker: read, inputs: {amount: balance}, next: Join}
    Join: {type: parallel, next: Done}
    Done: {type: end}`}
	suite := Suite{Mocks: map[string]Mock{"update": {Output: map[string]any{"balance": int64(8)}}, "read": {}}, Cases: []Case{{ID: "read", Variables: map[string]any{"balance": int64(4)}}}}
	r, err := Compare(context.Background(), Request{src, src, suite})
	if err != nil {
		t.Fatal(err)
	}
	trace := r.Cases[0].After
	if trace.Inputs["Read"]["amount"] != int64(4) || trace.Variables["balance"] != int64(8) {
		t.Fatal(trace)
	}
}

func TestCandidateValidation(t *testing.T) {
	for _, step := range []string{
		"{type: job, worker: w, candidateGroups: [a], next: E}",
		"{type: human, candidateGroups: [a, a], next: E}",
		`{type: human, candidateUsers: ["=x"], next: E}`,
	} {
		y := "apiVersion: orvex/v1\nkind: Workflow\nmetadata: {id: P}\nspec:\n  start: T\n  steps:\n    T: " + step + "\n    E: {type: end}\n"
		if _, err := Compile(Source{".yaml", y}, nil); err == nil {
			t.Fatal("accepted", step)
		}
	}
}

func TestMessageVerify(t *testing.T) {
	y := `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Order}
spec:
  variables: {orderId: string, paid: int}
  start: Paid
  steps:
    Paid: {type: message, message: payment-received, correlation: orderId, results: {amount: int}, outputs: {paid: amount}, next: Done}
    Done: {type: end}
`
	src := Source{".yaml", y}
	suite := Suite{Mocks: map[string]Mock{"payment-received": {Seconds: 5, Output: map[string]any{"amount": int64(7)}}}, Cases: []Case{{ID: "a", Variables: map[string]any{"orderId": "O"}}}}
	r, err := Compare(context.Background(), Request{src, src, suite})
	if err != nil {
		t.Fatal(err)
	}
	if c := r.Cases[0].After; c.Now != 5 || c.Variables["paid"] != int64(7) {
		t.Fatal(c)
	}
	suite.Mocks = nil
	if _, err = Compare(context.Background(), Request{src, src, suite}); err == nil || !strings.Contains(err.Error(), "missing mock for message") {
		t.Fatal(err)
	}
	for _, bad := range []string{"correlation: missing", "correlation: paid, results: {amount: int}"} {
		s := strings.Replace(y, "correlation: orderId, results: {amount: int}", bad, 1)
		if _, err := Compile(Source{".yaml", s}, map[string]string{"paid": "bool"}); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

const escalation = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Escalate}
spec:
  variables: {approved: bool}
  start: Review
  steps:
    Review:
      type: human
      form: {approved: bool}
      timeout: {seconds: 3600, next: Escalate}
      next: Merge
    Escalate: {type: human, next: Merge}
    Merge: {type: choice, next: Done}
    Done: {type: end}
`

func TestBoundaryTimerVerify(t *testing.T) {
	src := Source{".yaml", escalation}
	run := func(seconds int64) Trace {
		t.Helper()
		suite := Suite{Mocks: map[string]Mock{"Review": {Seconds: seconds, Output: map[string]any{"approved": true}}, "Escalate": {Seconds: 60}}, Cases: []Case{{ID: "a"}}}
		r, err := Compare(context.Background(), Request{src, src, suite})
		if err != nil {
			t.Fatal(err)
		}
		return r.Cases[0].After
	}
	fast := run(3600)
	if strings.Join(fast.Path, ",") != "__start,Review,Merge,Done" || fast.Variables["approved"] != true || fast.Now != 3600 {
		t.Fatal(fast)
	}
	slow := run(7200)
	if strings.Join(slow.Path, ",") != "__start,Review,Review.timeout,Escalate,Merge,Done" || slow.Variables["approved"] != nil || slow.Now != 3660 {
		t.Fatal(slow)
	}
	scope, err := Scope(src, nil, "Escalate")
	if err != nil {
		t.Fatal(err)
	}
	if scope[0].Path != "approved" || scope[0].Status != "elsewhere" {
		t.Fatal(scope)
	}
	for _, bad := range []string{"timeout: {seconds: 0, next: Escalate}", "timeout: {next: Escalate}", "timeout: {seconds: 5}"} {
		if _, err := Compile(Source{".yaml", strings.Replace(escalation, "timeout: {seconds: 3600, next: Escalate}", bad, 1)}, nil); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	if _, err := Compile(Source{".yaml", strings.Replace(escalation, "Escalate: {type: human", "Escalate: {type: human, timeout: {seconds: 1, next: Review}", 1)}, nil); err == nil {
		t.Fatal("accepted a cycle through a timer")
	}
}
