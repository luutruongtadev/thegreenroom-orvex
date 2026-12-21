package verify

import (
	"context"
	"math"
	"reflect"
	"slices"
	"testing"
)

func boundaryModel(language, condition string) Source {
	return Source{Format: ".yaml", Source: `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Order}
spec:
  expressionLanguage: ` + language + `
  start: Review
  steps:
    Review:
      type: choice
      routes:
        - {when: '` + condition + `', next: Manager}
        - {next: Done}
    Manager: {type: end}
    Done: {type: end}
`}
}

func TestGenerateBoundarySuite(t *testing.T) {
	ctx := context.Background()
	req := Request{Before: boundaryModel("feel", `=amount >= 10 and approved`), After: boundaryModel("cel", "(amount > 11 || 15 <= amount) && approved"),
		Suite: Suite{Types: map[string]string{"amount": "int", "approved": "bool"}, Policies: []Policy{{When: "amount > 20", Require: "Manager"}},
			Cases: []Case{{ID: "boundary-amount-9", Now: 3, Variables: map[string]any{"amount": 10, "approved": true}}}}}
	got, err := Generate(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(req.Suite.Cases[0], got.Cases[0]) || got.Cases[1].ID != "boundary-amount-9-2" {
		t.Fatal(got.Cases)
	}
	var values []int64
	for _, c := range got.Cases[1:] {
		if c.Now != 3 || c.Variables["approved"] != true {
			t.Fatal(c)
		}
		values = append(values, c.Variables["amount"].(int64))
	}
	if !slices.Equal(values, []int64{9, 11, 12, 14, 15, 16, 19, 20, 21}) {
		t.Fatal(values)
	}
	req.Suite = got
	again, err := Generate(ctx, req)
	if err != nil || !reflect.DeepEqual(got, again) {
		t.Fatal(again, err)
	}
	if _, err := Compare(ctx, req); err != nil {
		t.Fatal(err)
	}
}

func TestGenerateClockLimits(t *testing.T) {
	src := boundaryModel("cel", "now >= -9223372036854775808 && now <= 9223372036854775807")
	got, err := Generate(context.Background(), Request{Before: src, After: src})
	if err != nil {
		t.Fatal(err)
	}
	var times []int64
	for _, c := range got.Cases {
		if len(c.Variables) != 0 {
			t.Fatal(c)
		}
		times = append(times, c.Now)
	}
	if !slices.Equal(times, []int64{math.MinInt64, math.MinInt64 + 1, math.MaxInt64 - 1, math.MaxInt64}) {
		t.Fatal(times)
	}
}

func TestSkipIndirectComparisons(t *testing.T) {
	src := boundaryModel("cel", `amount + 1 > 10 || label == "amount = 20"`)
	_, err := Generate(context.Background(), Request{Before: src, After: src, Suite: Suite{Types: map[string]string{"amount": "int", "label": "string"}}})
	if err == nil {
		t.Fatal("unexpected generated cases")
	}
}
