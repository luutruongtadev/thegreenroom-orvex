package verify

import (
	"context"
	"strings"
	"testing"
)

func TestMultiInstance(t *testing.T) {
	const loop = `<multiInstanceLoopCharacteristics isSequential="true" c:collection="${reviewers}" c:elementVariable="reviewer"/>`
	q := camundaModel(`<userTask id="T" c:assignee="${reviewer}">` + loop + `</userTask>`)
	q.Suite.Types = map[string]string{"reviewers": "array"}
	q.Suite.Cases = []Case{
		{ID: "three", Variables: map[string]any{"reviewers": []any{"Ana", "Bob", "Chi"}}, Mocks: map[string]Mock{"T": {Visits: []VisitMock{{Seconds: 2}, {Seconds: 3}, {Seconds: 4}}}}, Assert: []string{"nodeExecCount('T') == 3", "totalDuration() == duration('PT9S')", "endedAt('E')"}},
		{ID: "empty", Variables: map[string]any{"reviewers": []any{}}, Assert: []string{"nodeExecCount('T') == 0", "!isNodeExecuted('T')", "endedAt('E')"}},
	}
	r := compareV2(t, q)
	if got := r.Cases[0].After; len(got.TaskVisits) != 3 || got.TaskVisits[1].Input["reviewer"] != "Bob" || got.Variables["reviewer"] != nil || got.Executions[2].Assignee != "Bob" {
		t.Fatal(got)
	}
	q.After.Source = strings.Replace(q.After.Source, `isSequential="true"`, `isSequential="false"`, 1)
	q.Suite.Cases[0].Assert[1] = "totalDuration() == duration('PT4S')"
	if r = compareV2(t, q); r.Changed != 1 || len(r.Differences) == 0 {
		t.Fatal(r)
	}
	if _, err := Compile(q.After, q.Suite.Types); err != nil {
		t.Fatal("runtime refused multi-instance", err)
	}
}

func TestMultiInstanceUnsupported(t *testing.T) {
	q := camundaModel(`<userTask id="T"><multiInstanceLoopCharacteristics><loopCardinality>3</loopCardinality><completionCondition>true</completionCondition></multiInstanceLoopCharacteristics></userTask>`)
	if r, e := Compare(context.Background(), q); e == nil || r.Status != Unsupported {
		t.Fatal(r.Status, e)
	}
}
