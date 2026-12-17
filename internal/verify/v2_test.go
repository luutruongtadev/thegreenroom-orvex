package verify

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func fixture(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
func orderV2(t *testing.T) Request {
	src := Source{Format: ".yaml", Source: fixture(t, "../../examples/verify/before.yaml")}
	var s Suite
	d := json.NewDecoder(strings.NewReader(fixture(t, "../../examples/verify/v2.json")))
	d.UseNumber()
	if err := d.Decode(&s); err != nil {
		t.Fatal(err)
	}
	return Request{Before: src, After: src, Suite: s}
}
func compareV2(t *testing.T, req Request) Report {
	t.Helper()
	r, err := Compare(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range r.Cases {
		if len(c.After.Missing) > 0 {
			t.Fatal(c.ID, c.After.Missing)
		}
	}
	return r
}
func TestV2Branch(t *testing.T) {
	q := orderV2(t)
	q.After.Source = strings.Replace(q.After.Source, "        - {when:", "        - {when: \"amount < 0\", next: Reject}\n        - {when:", 1) + "    Reject: {type: end}\n"
	q.Before = q.After
	q.Suite.Cases[1] = Case{ID: "large", Variables: map[string]any{"amount": 20000000}, Assert: []string{"isFlowTaken('Review.routes[1]')", "pathContains(['Review','Manager','Done'])", "executedBefore('Manager','Pay')", "output('Pay').paid", "varAt('Pay','paid')", "nodeExecCount('Manager') == 1", "isCompleted()"}}
	r := compareV2(t, q)
	b := r.Metrics.Branch
	if b.Covered != 2 || b.Total != 3 || b.Percent != 66.7 || len(b.Uncovered) != 1 || b.Uncovered[0].ID != "Review.routes[0]" || !strings.Contains(r.Summary, "Branch 2/3 (66.7%)") {
		t.Fatal(r.Summary)
	}
	if !slices.Equal(r.Metrics.Node.CoveredBy["Manager"], []string{"large"}) {
		t.Fatal(r.Metrics)
	}
}
func TestV2Segments(t *testing.T) {
	q := orderV2(t)
	q.Suite.Cases = q.Suite.Cases[1:]
	r := compareV2(t, q)
	if r.Metrics.Node.Covered != 2 || r.Metrics.Flow.Covered != 2 || r.Metrics.Branch.Covered != 0 || r.Cases[0].After.States["Done"] != "notReached" {
		t.Fatal(r.Summary)
	}
	c := q.Suite.Cases[0]
	c.Assert = nil
	c.Stop = nil
	c.Now = 400
	full := c
	full.Start = nil
	full.ID = "full"
	q.Suite.Cases = []Case{full, c}
	r = compareV2(t, q)
	if !slices.Equal(r.Cases[0].After.Path[2:], r.Cases[1].After.Path) || r.Cases[1].After.Now != 522 {
		t.Fatal(r.Cases)
	}
	q.Suite.Cases = []Case{{ID: "no", Stop: Nodes{"Manager"}}}
	r, err := Compare(context.Background(), q)
	if err != nil || r.Violations != 1 || !slices.Contains(r.Cases[0].After.Missing, "stop not reached") {
		t.Fatal(err, r)
	}
	q.Suite.Cases = []Case{{ID: "absent", Start: Nodes{"Manager"}}}
	q.Before.Source = strings.ReplaceAll(q.Before.Source, "Manager", "Lead")
	if _, err := Compare(context.Background(), q); err == nil || !strings.Contains(err.Error(), "before: unknown start") {
		t.Fatal(err)
	}
	q.Suite.Cases[0].StartOnly = "after"
	r = compareV2(t, q)
	if !r.Cases[0].BeforeSkipped || r.Metrics.Before.Node.Covered != 0 {
		t.Fatal(r.Summary)
	}
}
func TestV2DefaultsAndAssertions(t *testing.T) {
	q := orderV2(t)
	q.Suite.Cases = append(q.Suite.Cases, Case{ID: "override", Variables: map[string]any{"amount": 20000000, "customer": map[string]any{"tier": nil}}, Assert: []string{"global.customer.id == 'C001' && !has(global.customer.tier)"}})
	r := compareV2(t, q)
	if r.Cases[0].VariablesUsed["amount"] != int64(10000000) || r.Cases[2].VariablesUsed["amount"] != int64(20000000) || r.Cases[0].Origins["paid"] != "mock:Pay" {
		t.Fatal(r.CaseDetails)
	}
	q.Suite.Cases[0].Assert = []string{"global.amount == 3"}
	r, err := Compare(context.Background(), q)
	if err != nil || r.Violations != 1 || r.Changed != 0 || !strings.Contains(r.Cases[0].Asserts[0].Actual, "10000000") {
		t.Fatal(err, r.CaseDetails)
	}
	q.Suite.Cases[0].Assert = []string{"true || isNodeExecuted('ghost')"}
	if _, err := Compare(context.Background(), q); err == nil || !strings.Contains(err.Error(), "ghost") {
		t.Fatal(err)
	}
	q.Suite.Cases[0].Assert = nil
	q.Suite.Variables["amount"] = Declaration{"int", "bad"}
	if _, err := Compare(context.Background(), q); err == nil {
		t.Fatal("bad default accepted")
	}
	q.Suite.Variables["amount"] = Declaration{Type: "int"}
	if _, err := Compare(context.Background(), q); err == nil || !strings.Contains(err.Error(), "amount") || !strings.Contains(err.Error(), "Review") {
		t.Fatal(err)
	}
}
func TestV2Scope(t *testing.T) {
	src := Source{Format: ".bpmn", Source: fixture(t, "testdata/scoped.bpmn")}
	c := Case{ID: "late", Start: Nodes{"Approve"}, Variables: map[string]any{"orderId": "X"}, Mocks: map[string]Mock{"Approve": {Seconds: 7200}}, Assert: []string{"timerFired('Late')", "elapsed('Approve','Done') == duration('PT1H')"}}
	q := Request{Before: src, After: src, Suite: Suite{Cases: []Case{c}}}
	r := compareV2(t, q)
	if r.Metrics.Event.Covered != 1 || !slices.ContainsFunc(r.Metrics.Node.Uncovered, func(e Element) bool { return e.Path == "Review/ReviewStart" }) {
		t.Fatal(r.Summary)
	}
	c.Mocks["cancel-order"] = Mock{Seconds: 5}
	q.Suite.Cases[0].Assert = []string{"messageCorrelated('Cancel')"}
	compareV2(t, q)
}
func TestV2Parallel(t *testing.T) {
	src := Source{Format: ".yaml", Source: fixture(t, "../../examples/review.yaml")}
	var s Suite
	d := json.NewDecoder(strings.NewReader(fixture(t, "../../examples/review-suite.json")))
	d.UseNumber()
	if err := d.Decode(&s); err != nil {
		t.Fatal(err)
	}
	s.Cases[0].Start = Nodes{"Risk", "Loyalty"}
	s.Cases[0].Assert = []string{"!executedBefore('Risk','Loyalty')", "endedAt('Done')"}
	q := Request{Before: src, After: src, Suite: s}
	if len(compareV2(t, q).Cases[0].After.Warnings) != 0 {
		t.Fatal("unexpected warning")
	}
	s.Cases[0].Start = Nodes{"Risk"}
	s.Cases[0].Variables["customer"].(map[string]any)["level"] = "Gold"
	if len(compareV2(t, q).Cases[0].After.Warnings) == 0 {
		t.Fatal("no join warning")
	}
}
func TestV2DMN(t *testing.T) {
	src := Source{Format: ".bpmn", Source: calledTier, Decisions: []string{fixture(t, "testdata/tiers.dmn")}}
	c := Case{ID: "gold", Variables: map[string]any{"amount": 5000, "customer": map[string]any{"country": "VN"}}, Assert: []string{"decisionResult('tier').tier == 'gold'", "decisionRule('Tier') == 'gold'"}}
	q := Request{Before: src, After: src, Suite: Suite{Cases: []Case{c}}}
	q.After.Decisions = []string{strings.Replace(src.Decisions[0], ">50<", ">51<", 1)}
	r := compareV2(t, q)
	if r.Metrics.Rule.Covered != 1 || r.Metrics.Rule.Total != 3 || r.ChangedCoverage.Percent != 100 {
		t.Fatal(r.Summary)
	}
}
func TestV2Suggestions(t *testing.T) {
	q := orderV2(t)
	q.Suite.Cases = q.Suite.Cases[:1]
	q.Before.Source = strings.Replace(q.Before.Source, "10000000", "50000000", 1)
	q.After.Source = strings.Replace(q.After.Source, "10000000", "20000000", 1)
	g, err := Suggest(context.Background(), q)
	if err != nil || len(g.Cases) < 3 || len(g.Unreachable) != 0 {
		t.Fatal(err, g)
	}
	if g.Cases[0].Variables["amount"] != int64(20000001) || !slices.Equal(g.Cases[0].Start, Nodes{"Review"}) || !slices.Equal(g.Cases[0].Stop, Nodes{"Merge"}) || !slices.ContainsFunc(g.Cases, func(c Case) bool { return c.Variables["amount"] == int64(20000000) }) {
		t.Fatal(g)
	}
	q.Suite.Cases = append(q.Suite.Cases, g.Cases...)
	r := compareV2(t, q)
	if r.ChangedCoverage.Percent != 100 || r.Generated != len(g.Cases) {
		t.Fatal(r.Summary)
	}
	q.Before = q.After
	g, err = Suggest(context.Background(), q)
	if err != nil || len(g.Cases) != 0 {
		t.Fatal(g, err)
	}
	q.Suite.Cases = q.Suite.Cases[:1]
	g, err = Suggest(context.Background(), q)
	if err != nil || len(g.Cases) != 1 || !strings.Contains(g.Cases[0].Reason, "uncovered branch") {
		t.Fatal(g, err)
	}
}
func TestV2Legacy(t *testing.T) {
	q := orderV2(t)
	q.Suite = Suite{}
	d := json.NewDecoder(strings.NewReader(fixture(t, "../../examples/verify/suite.json")))
	d.UseNumber()
	if err := d.Decode(&q.Suite); err != nil {
		t.Fatal(err)
	}
	q.After.Source = fixture(t, "../../examples/verify/after.yaml")
	r, err := Compare(context.Background(), q)
	if err != nil || r.Violations != 2 || r.Changed != 4 || len(r.Cases) != 6 || r.Cases[0].After.Now != 2 {
		t.Fatal(err, r.Summary)
	}
}

func TestV2Inclusive(t *testing.T) {
	src := Source{Format: ".bpmn", Source: `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" targetNamespace="urn:x">
 <process id="P"><startEvent id="S"/><sequenceFlow id="init" sourceRef="S" targetRef="G"/>
 <inclusiveGateway id="G" default="other"/>
 <sequenceFlow id="one" sourceRef="G" targetRef="A"><conditionExpression language="cel">amount > 0</conditionExpression></sequenceFlow>
 <sequenceFlow id="two" sourceRef="G" targetRef="B"><conditionExpression language="cel">amount > 1</conditionExpression></sequenceFlow>
 <sequenceFlow id="other" sourceRef="G" targetRef="C"/>
 <endEvent id="A"/><endEvent id="B"/><endEvent id="C"/></process></definitions>`}
	q := Request{Before: src, After: src, Suite: Suite{Types: map[string]string{"amount": "int"}, Cases: []Case{{ID: "both", Variables: map[string]any{"amount": 3}, Assert: []string{"isFlowTaken('one') && isFlowTaken('two') && isNodeSkipped('C')"}}}}}
	r := compareV2(t, q)
	if r.Metrics.Branch.Covered != 2 || r.Metrics.Branch.Total != 3 || r.Metrics.Flow.Covered != 3 {
		t.Fatal(r.Summary)
	}
	if _, err := Compile(src, q.Suite.Types); err == nil {
		t.Fatal("preview-only gateway passed engine validation")
	}
}
func TestV2Unreachable(t *testing.T) {
	m := boundaryModel("cel", "amount + 1 > 10")
	q := Request{Before: m, After: m, Suite: Suite{Variables: map[string]Declaration{"amount": {Type: "int", Default: 0}}}}
	g, err := Suggest(context.Background(), q)
	if err != nil || len(g.Unreachable) != 1 || g.Unreachable[0].ID != "Review.routes[0]" || g.Unreachable[0].Reason == "" {
		t.Fatal(g, err)
	}
}
