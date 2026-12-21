package verify

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestVerdictAndImpact(t *testing.T) {
	q := orderV2(t)
	q.Before.Source = strings.Replace(q.Before.Source, "10000000", "50000000", 1)
	q.After.Source = strings.Replace(q.After.Source, "10000000", "20000000", 1)
	q.Suite.Cases = []Case{{ID: "affected", Variables: map[string]any{"amount": 25000000}, Assert: []string{"isNodeSkipped('Manager')"}}}
	r, e := Compare(context.Background(), q)
	if e != nil || r.Status != Fail || !slices.Contains(r.Cases[0].FailedElements, "Manager") || !slices.ContainsFunc(r.Impacts, func(i Impact) bool {
		return strings.Contains(i.Explanation, "20000001 through 50000000") && slices.Contains(i.Cases, "affected")
	}) {
		t.Fatal(e, r.Status, r.Impacts, r.Cases)
	}
	q.Suite.Mocks = nil
	if r, e = Compare(context.Background(), q); e == nil || r.Status != Inconclusive {
		t.Fatal(r.Status, e)
	}
	q.Before = Source{Format: ".bpmn", Source: `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="X"><callActivity id="Other"/></process></definitions>`}
	if r, e = Compare(context.Background(), q); e == nil || r.Status != Unsupported {
		t.Fatal(r.Status, e)
	}
}
func TestInterruptedTimerDoesNotFire(t *testing.T) {
	s := fixture(t, "testdata/scoped.bpmn")
	s = s[:strings.Index(s, "<userTask")] + `<intermediateCatchEvent id="Approve"><timerEventDefinition><timeDuration>PT2H</timeDuration></timerEventDefinition></intermediateCatchEvent>` + s[strings.Index(s, "</userTask>")+len("</userTask>"):]
	src := Source{Format: ".bpmn", Source: s}
	compareV2(t, Request{Before: src, After: src, Suite: Suite{Cases: []Case{{ID: "cancel", Variables: map[string]any{"orderId": "X"}, Assert: []string{"!timerFired('Approve')", "timerFired('Late')"}}}}})
}
func TestGeneratedBoundaryReplay(t *testing.T) {
	for n := 11; n <= 22; n++ {
		q := orderV2(t)
		q.Suite.Cases = q.Suite.Cases[:1]
		q.Before.Source = strings.Replace(q.Before.Source, "10000000", "50000000", 1)
		q.After.Source = strings.Replace(q.After.Source, "10000000", strconv.Itoa(n*1000000), 1)
		g, err := Suggest(context.Background(), q)
		if err != nil || len(g.Cases) < 3 {
			t.Fatal(n, err, g)
		}
		q.Suite.Cases = g.Cases
		if r := compareV2(t, q); r.Status != Pass || r.Changed == 0 {
			t.Fatal(n, r.Status)
		}
		q.After = q.Before
		if r, e := Compare(context.Background(), q); e != nil || r.Status != Fail {
			t.Fatal("missed routing mutation", n, r.Status, e)
		}
	}
}
