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
	if err == nil || !strings.Contains(err.Error(), "single token") {
		t.Fatal(err)
	}
}
