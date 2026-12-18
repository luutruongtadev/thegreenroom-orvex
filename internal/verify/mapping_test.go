package verify

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/workflow"
	"os"
	"slices"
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
	src := Source{Format: ".yaml", Source: string(b)}
	for _, change := range [][2]string{{"= customer.id", "= missing"}, {"rating: int", "rating: bool"}, {"customer.level: tier", "customer.id: tier, customer.level: tier"}, {"tier: string", "tier: bool"}} {
		s := strings.Replace(src.Source, change[0], change[1], 1)
		if change[0] == "customer.level: tier" {
			s = strings.Replace(s, "score: rating", "customer.id: rating", 1)
			s = strings.Replace(s, "rating: int", "rating: string", 1)
		}
		if _, err = Compile(Source{Format: ".yaml", Source: s}, nil); err == nil {
			t.Fatal("accepted", change)
		}
	}
	after := Source{Format: ".yaml", Source: strings.Replace(src.Source, "customerId:", "unexpected:", 1)}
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
	report, err := Compare(context.Background(), Request{Source{Format: ".bpmn", Source: xml}, Source{Format: ".json", Source: string(raw)}, suite})
	if err != nil {
		t.Fatal(err)
	}
	if report.Changed != 0 || report.Cases[0].After.Inputs["Review"]["id"] != "C" || report.Cases[0].After.Variables["approved"] != true || !strings.Contains(string(raw), `"assignee":"alice"`) {
		t.Fatal(report)
	}
}
func TestSiblingIsolation(t *testing.T) {
	src := Source{Format: ".yaml", Source: `apiVersion: orvex/v1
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
		if _, err := Compile(Source{Format: ".yaml", Source: y}, nil); err == nil {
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
	src := Source{Format: ".yaml", Source: y}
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
		if _, err := Compile(Source{Format: ".yaml", Source: s}, map[string]string{"paid": "bool"}); err == nil {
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
	src := Source{Format: ".yaml", Source: escalation}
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
		if _, err := Compile(Source{Format: ".yaml", Source: strings.Replace(escalation, "timeout: {seconds: 3600, next: Escalate}", bad, 1)}, nil); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	if _, err := Compile(Source{Format: ".yaml", Source: strings.Replace(escalation, "Escalate: {type: human", "Escalate: {type: human, timeout: {seconds: 1, next: Review}", 1)}, nil); err != nil {
		t.Fatal("rejected escalating again through a timer:", err)
	}
}

const eventRace = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Race}
spec:
  variables: {orderId: string, paid: int}
  start: Wait
  steps:
    Wait: {type: event, next: [Paid, Expired]}
    Paid: {type: message, message: payment-received, correlation: orderId, results: {amount: int}, outputs: {paid: amount}, next: Merge}
    Expired: {type: timer, seconds: 3600, next: Merge}
    Merge: {type: choice, next: Done}
    Done: {type: end}
`

func TestEventGatewayVerify(t *testing.T) {
	src := Source{Format: ".yaml", Source: eventRace}
	run := func(mocks map[string]Mock) (Trace, Report, error) {
		suite := Suite{Mocks: mocks, Cases: []Case{{ID: "a", Variables: map[string]any{"orderId": "O"}}}}
		r, err := Compare(context.Background(), Request{src, src, suite})
		if err != nil {
			return Trace{}, r, err
		}
		return r.Cases[0].After, r, nil
	}
	// The message arrives before the timer.
	c, r, err := run(map[string]Mock{"payment-received": {Seconds: 60, Output: map[string]any{"amount": int64(7)}}})
	if err != nil {
		t.Fatal(err)
	}
	if c.Now != 60 || c.Variables["paid"] != int64(7) || !slices.Equal(c.Path, []string{"__start", "Wait", "Paid", "Merge", "Done"}) || !slices.Equal(c.Decisions, []string{"Wait.next[0]"}) {
		t.Fatal(c)
	}
	if !slices.Contains(r.Untested["after"], "Wait.next[1]") {
		t.Fatal("timer branch not reported untested", r.Untested)
	}
	// The timer fires first, and without a mock the message never arrives.
	for _, mocks := range []map[string]Mock{{"payment-received": {Seconds: 7200}}, nil} {
		c, _, err = run(mocks)
		if err != nil {
			t.Fatal(err)
		}
		if c.Now != 3600 || c.Variables["paid"] != nil || !slices.Equal(c.Path, []string{"__start", "Wait", "Expired", "Merge", "Done"}) {
			t.Fatal(c)
		}
	}
	// A tie goes to the first outgoing flow.
	if c, _, _ = run(map[string]Mock{"payment-received": {Seconds: 3600, Output: map[string]any{"amount": int64(1)}}}); c.Variables["paid"] != int64(1) {
		t.Fatal(c)
	}
	// Targets must be catch events that only the gateway reaches.
	for _, bad := range []string{
		"Wait: {type: event, next: [Paid]}",
		"Wait: {type: event, next: [Paid, Merge]}",
	} {
		s := strings.Replace(eventRace, "Wait: {type: event, next: [Paid, Expired]}", bad, 1)
		if _, err := Compile(Source{Format: ".yaml", Source: s}, nil); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

const remind = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Remind}
spec:
  variables: {approved: bool, level: int}
  start: Review
  steps:
    Review:
      type: human
      form: {approved: bool}
      timeout: {seconds: 3600, next: Remind, interrupting: false}
      next: Done
    Remind: {type: job, worker: notify, inputs: {level: level}, next: Reminded}
    Reminded: {type: end}
    Done: {type: end}
`

func TestNonInterruptingVerify(t *testing.T) {
	src := Source{Format: ".yaml", Source: remind}
	run := func(seconds int64) Trace {
		t.Helper()
		suite := Suite{
			Mocks: map[string]Mock{"Review": {Seconds: seconds, Output: map[string]any{"approved": true}}, "notify": {Seconds: 10}},
			Cases: []Case{{ID: "a", Variables: map[string]any{"level": int64(2)}}},
		}
		r, err := Compare(context.Background(), Request{src, src, suite})
		if err != nil {
			t.Fatal(err)
		}
		return r.Cases[0].After
	}
	// A slow review triggers the reminder and still completes.
	c := run(7200)
	if !slices.Equal(c.Path, []string{"__start", "Review", "Done", "Review.timeout", "Remind", "Reminded"}) || c.Variables["approved"] != true || c.Now != 7200 || c.Inputs["Remind"]["level"] != int64(2) {
		t.Fatal(c)
	}
	// A quick review never reminds.
	if c = run(60); slices.Contains(c.Path, "Remind") || c.Now != 60 {
		t.Fatal(c)
	}
	for _, bad := range []struct{ from, to string }{
		// The side path may not merge into the main flow.
		{"Remind: {type: job, worker: notify, inputs: {level: level}, next: Reminded}", "Remind: {type: job, worker: notify, next: Merge}\n    Merge: {type: choice, next: Done}\n    Reminded: {type: end}"},
		// It may not write variables.
		{"inputs: {level: level}", "results: {level: int}"},
	} {
		s := strings.Replace(remind, bad.from, bad.to, 1)
		if bad.from == "Remind: {type: job, worker: notify, inputs: {level: level}, next: Reminded}" {
			s = strings.Replace(s, "next: Done\n", "next: Merge\n", 1)
		}
		if _, err := Compile(Source{Format: ".yaml", Source: s}, nil); err == nil {
			t.Fatal("accepted", s)
		}
	}
}

const tiers = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Tiers}
spec:
  variables: {amount: int, vip: bool, tier: string, limit: int}
  start: Tier
  steps:
    Tier:
      type: decision
      results: {tier: string, limit: int}
      rules:
        - {when: "vip", then: {tier: gold, limit: 50}}
        - {when: "amount > 1000", then: {tier: silver, limit: 10}}
        - {then: {tier: basic, limit: 1}}
      next: Done
    Done: {type: end}
`

func TestDecisionVerify(t *testing.T) {
	src := Source{Format: ".yaml", Source: tiers}
	suite := Suite{Cases: []Case{
		{ID: "vip", Variables: map[string]any{"amount": int64(1), "vip": true}},
		{ID: "small", Variables: map[string]any{"amount": int64(1), "vip": false}},
	}}
	r, err := Compare(context.Background(), Request{src, src, suite})
	if err != nil {
		t.Fatal(err)
	}
	vip, small := r.Cases[0].After, r.Cases[1].After
	if vip.Variables["tier"] != "gold" || vip.Variables["limit"] != int64(50) || !slices.Equal(vip.Decisions, []string{"Tier.rules[0]"}) {
		t.Fatal(vip)
	}
	if small.Variables["tier"] != "basic" || !slices.Equal(small.Decisions, []string{"Tier.rules[2]"}) {
		t.Fatal(small)
	}
	if !slices.Contains(r.Untested["after"], "Tier.rules[1]") || slices.Contains(r.Untested["after"], "Tier.rules[0]") {
		t.Fatal(r.Untested)
	}
}

func TestScopeEventsVerify(t *testing.T) {
	data, err := os.ReadFile("testdata/scoped.bpmn")
	if err != nil {
		t.Fatal(err)
	}
	src := Source{Format: ".bpmn", Source: string(data)}
	run := func(mocks map[string]Mock) Trace {
		t.Helper()
		suite := Suite{Mocks: mocks, Cases: []Case{{ID: "a", Variables: map[string]any{"orderId": "A"}}}}
		r, err := Compare(context.Background(), Request{Before: src, After: src, Suite: suite})
		if err != nil {
			t.Fatal(err)
		}
		return r.Cases[0].After
	}
	approve := func(seconds int64) Mock { return Mock{Seconds: seconds, Output: map[string]any{"approved": true}} }
	for name, c := range map[string]struct {
		mocks    map[string]Mock
		path     []string
		approved any
		now      int64
	}{
		"in time": {map[string]Mock{"Approve": approve(60)}, []string{"Start", "ReviewStart", "Approve", "ReviewEnd", "Merge", "Done"}, true, 60},
		// The subprocess outlives its boundary timer: the review is cut.
		"late": {map[string]Mock{"Approve": approve(7200)}, []string{"Start", "ReviewStart", "Approve", "Late", "Escalate", "Merge", "Done"}, nil, 3600},
		// The process-level event subprocess fires first and ends the process.
		"cancelled": {map[string]Mock{"Approve": approve(7200), "cancel-order": {Seconds: 100}}, []string{"Start", "ReviewStart", "Approve", "Cancel", "Cancelled"}, nil, 100},
		// A message after the process ended never fires.
		"cancel too late": {map[string]Mock{"Approve": approve(60), "cancel-order": {Seconds: 100}}, []string{"Start", "ReviewStart", "Approve", "ReviewEnd", "Merge", "Done"}, true, 60},
		// The event subprocess inside Review completes Review, then the flow goes on.
		"withdrawn": {map[string]Mock{"Approve": approve(60), "withdraw": {Seconds: 30}}, []string{"Start", "ReviewStart", "Approve", "Withdrawn", "WithdrawEnd", "ReviewEnd", "Merge", "Done"}, nil, 30},
	} {
		tr := run(c.mocks)
		if !slices.Equal(tr.Path, c.path) || tr.Variables["approved"] != c.approved || tr.Now != c.now {
			t.Fatal(name, tr.Path, tr.Variables, tr.Now)
		}
	}
}

const remindScope = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" targetNamespace="x">
<process id="P"><startEvent id="S"/><sequenceFlow id="a" sourceRef="S" targetRef="Sub"/>
<subProcess id="Sub"><startEvent id="In"/><sequenceFlow id="b" sourceRef="In" targetRef="Work"/>
<serviceTask id="Work"><extensionElements><zeebe:taskDefinition xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" type="work"/></extensionElements></serviceTask>
<sequenceFlow id="c" sourceRef="Work" targetRef="Out"/><endEvent id="Out"/></subProcess>
<boundaryEvent id="Nudge" attachedToRef="Sub" cancelActivity="false"><timerEventDefinition><timeDuration>PT60S</timeDuration></timerEventDefinition></boundaryEvent>
<sequenceFlow id="d" sourceRef="Nudge" targetRef="Nudged"/><endEvent id="Nudged"/>
<sequenceFlow id="e" sourceRef="Sub" targetRef="E"/><endEvent id="E"/></process></definitions>`

func TestNonInterruptingScopeVerify(t *testing.T) {
	src := Source{Format: ".bpmn", Source: remindScope}
	for seconds, path := range map[int64][]string{
		30:  {"S", "In", "Work", "Out", "E"},
		120: {"S", "In", "Work", "Out", "Nudge", "E", "Nudged"},
	} {
		suite := Suite{Mocks: map[string]Mock{"work": {Seconds: seconds}}, Cases: []Case{{ID: "a"}}}
		r, err := Compare(context.Background(), Request{Before: src, After: src, Suite: suite})
		if err != nil {
			t.Fatal(err)
		}
		if got := r.Cases[0].After.Path; !slices.Equal(got, path) {
			t.Fatal(seconds, got)
		}
	}
	// A non-interrupting path must end on its own.
	bad := strings.Replace(remindScope, `targetRef="Nudged"/><endEvent id="Nudged"/>`, `targetRef="E"/>`, 1)
	if _, err := Compile(Source{Format: ".bpmn", Source: bad}, nil); err == nil {
		t.Fatal("accepted a side path that merges")
	}
}

const calledTier = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" targetNamespace="x">
<process id="P"><extensionElements><zeebe:properties><zeebe:property name="orvex.variables" value='{"amount":"int","customer":"object","customer.country":"string"}'/></zeebe:properties></extensionElements>
<startEvent id="S"/><sequenceFlow id="a" sourceRef="S" targetRef="Tier"/>
<businessRuleTask id="Tier"><extensionElements><zeebe:calledDecision decisionId="tier" resultVariable="offer"/></extensionElements></businessRuleTask>
<sequenceFlow id="b" sourceRef="Tier" targetRef="E"/><endEvent id="E"/></process></definitions>`

func TestCalledDecisionVerify(t *testing.T) {
	data, err := os.ReadFile("testdata/tiers.dmn")
	if err != nil {
		t.Fatal(err)
	}
	src := Source{Format: ".bpmn", Source: calledTier, Decisions: []string{string(data)}}
	run := func(amount int64, country string) (Trace, error) {
		suite := Suite{Cases: []Case{{ID: "a", Variables: map[string]any{"amount": amount, "customer": map[string]any{"country": country}}}}}
		r, err := Compare(context.Background(), Request{Before: src, After: src, Suite: suite})
		if err != nil {
			return Trace{}, err
		}
		return r.Cases[0].After, nil
	}
	for _, c := range []struct {
		amount  int64
		country string
		tier    string
		limit   int64
		rule    string
	}{
		{5000, "VN", "gold", 50, "Tier.rules[0]"},
		{100, "US", "silver", 10, "Tier.rules[1]"},
		{999, "VN", "silver", 10, "Tier.rules[1]"},
		{1000, "US", "export", 20, "Tier.rules[2]"},
	} {
		tr, err := run(c.amount, c.country)
		if err != nil {
			t.Fatal(c, err)
		}
		offer, _ := tr.Variables["offer"].(map[string]any)
		if offer["tier"] != c.tier || offer["limit"] != c.limit || !slices.Equal(tr.Decisions, []string{c.rule}) {
			t.Fatal(c, tr.Variables, tr.Decisions)
		}
	}
	// No rule covers small amounts.
	if _, err := run(5, "VN"); err == nil || !strings.Contains(err.Error(), "no rule matched") {
		t.Fatal(err)
	}
	// Overlapping rules break hit policy UNIQUE but are fine with FIRST.
	overlap := strings.Replace(string(data), "[100..1000)", "[100..1000]", 1)
	src.Decisions = []string{overlap}
	if _, err := run(1000, "VN"); err == nil || !strings.Contains(err.Error(), "both match") {
		t.Fatal(err)
	}
	src.Decisions = []string{strings.Replace(overlap, `hitPolicy="UNIQUE"`, `hitPolicy="FIRST"`, 1)}
	if tr, err := run(1000, "VN"); err != nil || tr.Decisions[0] != "Tier.rules[0]" {
		t.Fatal(err, tr.Decisions)
	}
	// A missing decision, unsupported entries and type errors fail to compile.
	for name, decisions := range map[string][]string{
		"missing":  nil,
		"function": {strings.Replace(string(data), "&gt;= 1000", "date(\"2020-01-01\")", 1)},
		"type":     {strings.Replace(string(data), `"VN","SG"`, "12", 1)},
		"collect":  {strings.Replace(string(data), `hitPolicy="UNIQUE"`, `hitPolicy="COLLECT"`, 1)},
	} {
		if _, err := Compile(Source{Format: ".bpmn", Source: calledTier, Decisions: decisions}, nil); err == nil {
			t.Fatal("accepted", name)
		}
	}
}

func TestEventSubprocessKeepsBoundaryVerify(t *testing.T) {
	data, err := os.ReadFile("testdata/scoped.bpmn")
	if err != nil {
		t.Fatal(err)
	}
	src := strings.Replace(string(data), `<sequenceFlow id="f4" sourceRef="Withdrawn" targetRef="WithdrawEnd"/>`,
		`<sequenceFlow id="f4" sourceRef="Withdrawn" targetRef="Confirm"/><userTask id="Confirm"/><sequenceFlow id="f4b" sourceRef="Confirm" targetRef="WithdrawEnd"/>`, 1)
	s := Source{Format: ".bpmn", Source: src}
	for confirm, path := range map[int64][]string{
		// The confirmation ends before the subprocess timer.
		100: {"Start", "ReviewStart", "Approve", "Withdrawn", "Confirm", "WithdrawEnd", "ReviewEnd", "Merge", "Done"},
		// The subprocess timer cuts the event subprocess too.
		7200: {"Start", "ReviewStart", "Approve", "Withdrawn", "Confirm", "Late", "Escalate", "Merge", "Done"},
	} {
		suite := Suite{Mocks: map[string]Mock{"Approve": {Seconds: 7200}, "withdraw": {Seconds: 30}, "Confirm": {Seconds: confirm}}, Cases: []Case{{ID: "a", Variables: map[string]any{"orderId": "A"}}}}
		r, err := Compare(context.Background(), Request{Before: s, After: s, Suite: suite})
		if err != nil {
			t.Fatal(err)
		}
		if got := r.Cases[0].After.Path; !slices.Equal(got, path) {
			t.Fatal(confirm, got)
		}
	}
}

func TestTaskBoundariesVerify(t *testing.T) {
	src := `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" targetNamespace="x">
<message id="M" name="cancel"><extensionElements><zeebe:subscription correlationKey="= orderId"/></extensionElements></message>
<process id="P"><extensionElements><zeebe:properties><zeebe:property name="orvex.variables" value='{"orderId":"string"}'/></zeebe:properties></extensionElements>
<startEvent id="S"/><sequenceFlow id="a" sourceRef="S" targetRef="Approve"/><userTask id="Approve"/><sequenceFlow id="b" sourceRef="Approve" targetRef="E"/><endEvent id="E"/>
<boundaryEvent id="Late" attachedToRef="Approve"><timerEventDefinition><timeDuration>PT1H</timeDuration></timerEventDefinition></boundaryEvent>
<sequenceFlow id="c" sourceRef="Late" targetRef="Escalated"/><endEvent id="Escalated"/>
<boundaryEvent id="Cancel" attachedToRef="Approve"><messageEventDefinition messageRef="M"/></boundaryEvent>
<sequenceFlow id="d" sourceRef="Cancel" targetRef="Cancelled"/><endEvent id="Cancelled"/>
<boundaryEvent id="Remind" attachedToRef="Approve" cancelActivity="false"><timerEventDefinition><timeDuration>PT10M</timeDuration></timerEventDefinition></boundaryEvent>
<sequenceFlow id="e" sourceRef="Remind" targetRef="Nudged"/><endEvent id="Nudged"/>
</process></definitions>`
	s := Source{Format: ".bpmn", Source: src}
	for name, c := range map[string]struct {
		mocks map[string]Mock
		end   string
		nudge bool
	}{
		"in time":   {map[string]Mock{"Approve": {Seconds: 60}}, "E", false},
		"reminded":  {map[string]Mock{"Approve": {Seconds: 1200}}, "E", true},
		"late":      {map[string]Mock{"Approve": {Seconds: 7200}}, "Escalated", true},
		"cancelled": {map[string]Mock{"Approve": {Seconds: 7200}, "cancel": {Seconds: 300}}, "Cancelled", false},
		// The reminder fires before the cancellation.
		"both": {map[string]Mock{"Approve": {Seconds: 7200}, "cancel": {Seconds: 900}}, "Cancelled", true},
	} {
		suite := Suite{Mocks: c.mocks, Cases: []Case{{ID: "a", Variables: map[string]any{"orderId": "A"}}}}
		r, err := Compare(context.Background(), Request{Before: s, After: s, Suite: suite})
		if err != nil {
			t.Fatal(name, err)
		}
		path := r.Cases[0].After.Path
		ends := 0
		for _, id := range []string{"E", "Escalated", "Cancelled"} {
			if slices.Contains(path, id) {
				ends++
			}
		}
		if ends != 1 || !slices.Contains(path, c.end) || slices.Contains(path, "Nudged") != c.nudge {
			t.Fatal(name, path)
		}
	}
}
