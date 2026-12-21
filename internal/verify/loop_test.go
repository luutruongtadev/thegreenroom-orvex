package verify

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
)

func readRework(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile("../../examples/verify/rework/review.bpmn")
	if err != nil {
		t.Fatal(err)
	}
	return string(src)
}

func TestReworkLoop(t *testing.T) {
	rework := readRework(t)
	src := Source{Format: ".bpmn", Source: rework}
	suite := Suite{
		Types: map[string]string{"status": "string", "approved": "bool"},
		Cases: []Case{{ID: "review", Now: 10, Variables: map[string]any{"status": "new", "approved": false}}},
		Mocks: map[string]Mock{
			"ReviewTask": {Visits: []VisitMock{
				{Seconds: 2, Output: map[string]any{"status": "rework"}},
				{Seconds: 5, Output: map[string]any{"status": "ready", "approved": true}},
			}},
			"Revise": {Seconds: 3},
		},
	}
	ctx := context.Background()
	before := Source{Format: ".bpmn", Source: strings.Replace(rework, `status = "rework"`, `status = "skip"`, 1)}
	report, err := Compare(ctx, Request{Before: before, After: src, Suite: suite})
	if err != nil || report.Changed != 1 {
		t.Fatal(report, err)
	}
	got := report.Cases[0].After
	if got.Now != 20 || got.Variables["approved"] != true || !slices.Equal(got.Path, []string{"Start", "Merge", "ReviewTask", "Decision", "Revise", "Merge", "ReviewTask", "Decision", "Done"}) ||
		!slices.Contains(got.Decisions, "return") || !slices.Contains(got.Decisions, "finish") {
		t.Fatal(got)
	}
	if len(got.TaskVisits) != 3 || got.TaskVisits[0].Output["status"] != "rework" || got.TaskVisits[2].Output["status"] != "ready" {
		t.Fatal(got.TaskVisits)
	}
	if _, err := Compile(src, suite.Types); err != nil {
		t.Fatal("deploy compiler rejected a single-token loop:", err)
	}
	suite.Mocks["ReviewTask"] = Mock{Output: map[string]any{"status": "rework"}}
	if _, err := Compare(ctx, Request{Before: src, After: src, Suite: suite}); err == nil || !strings.Contains(err.Error(), "exceeded 1000 step visits") {
		t.Fatal(err)
	}
}

func TestRejectParallelCyclesInVerify(t *testing.T) {
	src := Source{Format: ".bpmn", Source: strings.Replace(readRework(t), `exclusiveGateway id="Merge"`, `parallelGateway id="Merge"`, 1)}
	_, err := Compare(context.Background(), Request{Before: src, After: src, Suite: Suite{Cases: []Case{{ID: "case"}}}})
	if err == nil || !strings.Contains(err.Error(), "cannot return into a parallelGateway") {
		t.Fatal(err)
	}
}

const parallelLoop = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: ParallelLoop}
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

func TestParallelInsideALoop(t *testing.T) {
	src := Source{Format: ".yaml", Source: parallelLoop}
	if _, err := Compile(src, nil); err != nil {
		t.Fatal(err)
	}
	suite := Suite{
		Cases: []Case{{ID: "twice"}},
		Mocks: map[string]Mock{
			"lint": {Seconds: 2},
			"test": {Seconds: 5},
			"Review": {Visits: []VisitMock{
				{Seconds: 1, Output: map[string]any{"ok": false}},
				{Seconds: 1, Output: map[string]any{"ok": true}},
			}},
		},
	}
	report, err := Compare(context.Background(), Request{Before: src, After: src, Suite: suite})
	if err != nil {
		t.Fatal(err)
	}
	got := report.Cases[0].After
	round := []string{"Code", "Fork", "Lint", "Test", "Join", "Review", "Decide"}
	want := append(slices.Concat([]string{"__start"}, round, round), "Done")
	if !slices.Equal(got.Path, want) || got.Now != 12 || got.Variables["ok"] != true {
		t.Fatal(got.Path, got.Now, got.Variables)
	}
}

func TestRejectLoopsThatAreNotStructured(t *testing.T) {
	for name, c := range map[string]struct{ from, to, err string }{
		// Leaving a branch would fork again while the other branch runs.
		"leaves a branch": {"    Lint: {type: job, worker: lint, next: Join}", "    Lint: {type: job, worker: lint, next: Again}\n    Again: {type: choice, routes: [{when: \"ok\", next: Code}, {next: Join}]}", "inside one parallel branch"},
		// Returning into a join would wait for the flow back.
		"returns into a join": {"        - {next: Code}", "        - {next: Join}", "cannot return into a parallelGateway"},
		// Two ways into the loop: Done-side entry at Review and Code.
		"two ways in": {"  start: Code", "  start: Entry\n  steps:\n    Entry: {type: choice, routes: [{when: \"ok\", next: Review}, {next: Code}]}", "another way in"},
	} {
		src := strings.Replace(parallelLoop, c.from, c.to, 1)
		if name == "two ways in" {
			src = strings.Replace(src, "  steps:\n    Code:", "    Code:", 1)
		}
		if _, err := Compile(Source{Format: ".yaml", Source: src}, nil); err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestLoopThroughASubprocess(t *testing.T) {
	data, err := os.ReadFile("testdata/scoped.bpmn")
	if err != nil {
		t.Fatal(err)
	}
	src := Source{Format: ".bpmn", Source: strings.Replace(string(data), `<sequenceFlow id="f8" sourceRef="Merge" targetRef="Done"/>`,
		`<sequenceFlow id="f8" sourceRef="Merge" targetRef="Again"/>
    <exclusiveGateway id="Again" default="f8b"/>
    <sequenceFlow id="f8a" sourceRef="Again" targetRef="Review"><conditionExpression>= approved = false</conditionExpression></sequenceFlow>
    <sequenceFlow id="f8b" sourceRef="Again" targetRef="Done"/>`, 1)}
	// The first round runs past the boundary timer, the second does not:
	// entering the subprocess again arms the timer again.
	suite := Suite{
		Cases: []Case{{ID: "late then approved", Variables: map[string]any{"orderId": "O-1", "approved": false}}},
		Mocks: map[string]Mock{"Approve": {Visits: []VisitMock{
			{Seconds: 7200, Output: map[string]any{"approved": true}},
			{Seconds: 60, Output: map[string]any{"approved": true}},
		}}},
	}
	report, err := Compare(context.Background(), Request{Before: src, After: src, Suite: suite})
	if err != nil {
		t.Fatal(err)
	}
	got := report.Cases[0].After
	if !slices.Contains(got.Path, "Escalate") || got.Path[len(got.Path)-1] != "Done" || got.Variables["approved"] != true || got.Now != 3660 {
		t.Fatal(got.Path, got.Now, got.Variables)
	}
}
