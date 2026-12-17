package verify

import (
	"context"
	"strings"
	"testing"
)

func TestReleaseChecks(t *testing.T) {
	model := func(steps string) Source {
		return Source{Format: ".yaml", Source: "apiVersion: orvex/v1\nkind: Workflow\nmetadata: {id: Order}\nspec:\n  start: Start\n  steps:\n" + steps + "    Done: {type: end}\n"}
	}
	good := model(`    Start: {type: timer, seconds: 60, next: Manager}
    Manager: {type: human, next: Pay}
    Pay: {type: job, worker: pay, next: Done}
`)
	req := Request{Before: good, After: good, Suite: Suite{
		Types:    map[string]string{"approved": "bool"},
		Cases:    []Case{{ID: "order"}},
		Mocks:    map[string]Mock{"Manager": {Output: map[string]any{"approved": true}}, "pay": {}},
		Policies: []Policy{{Require: "Manager", Type: "human", Before: "Pay"}, {At: "Pay", Variables: map[string]any{"approved": true}}},
	}}
	check := func(want int) Report {
		t.Helper()
		r, err := Compare(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		if r.Violations != want {
			t.Fatalf("violations %d, reasons %v", r.Violations, r.Cases[0].After.Missing)
		}
		return r
	}
	check(0)
	req.After = model(`    Start: {type: timer, seconds: 60, next: Pay}
    Pay: {type: job, worker: pay, next: Manager}
    Manager: {type: human, next: Done}
`)
	if len(check(1).Cases[0].After.Missing) != 2 {
		t.Fatal("order and checkpoint must both fail")
	}
	req.After = good
	req.After.Source = strings.Replace(good.Source, "type: human", "type: job, worker: Manager", 1)
	check(1)
	req.After.Source = strings.Replace(good.Source, "60", "86400", 1)
	if r := check(0); r.Changed != 1 || len(r.Differences) == 0 {
		t.Fatal("missed timer regression")
	}
	limit := int64(70)
	req.Suite.Policies = append(req.Suite.Policies, Policy{MaxSeconds: &limit})
	check(1)
	req.After = good
	mock := Mock{Failures: []Failure{{"error", 1}, {"timeout", 2}}}
	req.Suite.Mocks["pay"] = mock
	secs := int64(66)
	req.Suite.Cases[0].Expect = &Expected{Path: []string{"__start", "Start", "Manager", "Pay", "Done"}, Seconds: &secs, Variables: map[string]any{"approved": true}}
	if check(0).Cases[0].After.Executions[3].Attempts != 3 {
		t.Fatal("attempts")
	}
	mock.Failures = append(mock.Failures, Failure{"error", 0})
	req.Suite.Mocks["pay"] = mock
	req.Suite.Cases[0].Expect = nil
	check(1)
	req.Suite.Cases[0].Expect = &Expected{Incident: "Pay"}
	check(0)
}
func TestCombinationCoverage(t *testing.T) {
	m := boundaryModel("cel", "amount > 10 && approved")
	req := Request{Before: m, After: m, Suite: Suite{Types: map[string]string{"amount": "int", "approved": "bool"}, Domains: map[string][]any{"approved": {true, false}}}}
	s, err := Generate(context.Background(), req)
	if err != nil || len(s.Cases) != 6 {
		t.Fatal(err, len(s.Cases))
	}
	req.Suite = s
	r, err := Compare(context.Background(), req)
	if err != nil || r.Coverage["after"].Nodes.Percent != 100 || r.Coverage["after"].Routes.Covered != 2 {
		t.Fatal(err, r.Coverage)
	}
	s, err = Generate(context.Background(), req)
	if err != nil || len(s.Cases) != 6 {
		t.Fatal(err, len(s.Cases))
	}
	req.Suite.Domains["approved"] = make([]any, 200)
	if _, err = Generate(context.Background(), req); err == nil {
		t.Fatal("unbounded product")
	}
}
