package aieval

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/llm"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

func model(prompt string) verify.Source {
	return verify.Source{Format: ".yaml", Source: `apiVersion: orvex/v1
kind: Workflow
metadata: {id: M}
spec:
  start: Read
  variables: {mail: string, kind: string, note: string}
  steps:
    Read:
      type: job
      results: {kind: string, note: string}
      ai: {prompt: "` + prompt + ` {{mail}}", repairs: 0, fields: {kind: {enum: [invoice, other]}}}
      next: Done
    Done: {type: end}
`}
}

// The fake classifies well under the old prompt and badly under the new.
func fake(calls *int) Model {
	return func(_ context.Context, r llm.Request) (llm.Response, error) {
		*calls++
		q := r.Messages[1].Content
		switch {
		case strings.HasPrefix(q, "Criterion:"):
			if r.Model != "judge" || !strings.Contains(q, `"note"`) {
				return llm.Response{}, fmt.Errorf("unexpected judge request %v", r)
			}
			return llm.Response{Text: `{"score":8,"reason":"short"}`}, nil
		case strings.HasPrefix(q, "Guess"):
			return llm.Response{Text: `{"kind":"other","note":"?"}`}, nil
		case strings.Contains(q, "junk"):
			return llm.Response{Text: `not json`}, nil
		}
		return llm.Response{Text: `{"kind":"invoice","note":"500"}`}, nil
	}
}

func TestEvals(t *testing.T) {
	ctx := context.Background()
	req := verify.Request{Before: model("Classify"), After: model("Guess"), Suite: verify.Suite{Evals: []verify.Eval{{
		ID: "kind", Step: "Read", Judge: "judge", Cases: []verify.EvalCase{
			{ID: "a", Input: map[string]any{"mail": "pay 500"}, Expect: map[string]any{"kind": "invoice"}, Checks: []string{"output.note.contains('500')"}},
			{ID: "b", Input: map[string]any{"mail": "pay 5"}, Criteria: []string{"names the amount"}, Weight: 2},
		}}}}}
	r, err := verify.Compare(ctx, req)
	if err != nil || r.Status != verify.Fail || r.Evals[0].Failure != "not scored" {
		t.Fatal("an eval nobody scored must not pass", r.Status, err)
	}
	if err := Complete(ctx, &req, &r, nil); !errors.Is(err, ErrNotRecorded) || verify.Blocked(err) != verify.Inconclusive {
		t.Fatal(err)
	}
	calls := 0
	if err := Complete(ctx, &req, &r, fake(&calls)); err != nil {
		t.Fatal(err)
	}
	// Before: (1*1 + 2*0.8)/3. After: (0 + 2*0.8)/3.
	e := r.Evals[0]
	if calls != 6 || r.Status != verify.Fail || r.Violations != 1 || fmt.Sprintf("%.3f %.3f", *e.Before, e.After) != "0.867 0.533" || !strings.Contains(e.Failure, "score fell") {
		t.Fatal(calls, r.Violations, *e.Before, e)
	}
	if notes := e.Cases[0].After.Notes; len(notes) != 2 || notes[0] != `kind is "other", expected "invoice"` {
		t.Fatal(notes)
	}
	// The recorded answers are enough the second time.
	if err := Complete(ctx, &req, &r, nil); err != nil || r.Violations != 1 {
		t.Fatal(err, r.Violations)
	}
	// A wider tolerance lets it pass, and a minimum holds on its own.
	wide := 0.5
	req.Suite.Evals[0].MaxDrop = &wide
	if err := Complete(ctx, &req, &r, nil); err != nil || r.Status != verify.Pass {
		t.Fatal(err, r.Evals)
	}
	req.Suite.Evals[0].Min = 0.9
	if err := Complete(ctx, &req, &r, nil); err != nil || r.Status != verify.Fail {
		t.Fatal(err, r.Evals)
	}
	// An answer the task would refuse scores nothing.
	req.After = req.Before
	req.Suite.Evals[0].Cases = []verify.EvalCase{{ID: "j", Input: map[string]any{"mail": "junk"}, Expect: map[string]any{"kind": "other"}}}
	if err := Complete(ctx, &req, &r, fake(&calls)); err != nil || r.Evals[0].After != 0 || !strings.Contains(r.Evals[0].Cases[0].After.Notes[0], "AI_INVALID_OUTPUT") {
		t.Fatal(err, r.Evals)
	}
	for want, change := range map[string]func(*verify.Eval){
		"need a judge":       func(e *verify.Eval) { e.Judge, e.Cases[0].Criteria = "", []string{"x"} },
		"not an AI task":     func(e *verify.Eval) { e.Step = "Done" },
		"checks or criteria": func(e *verify.Eval) { e.Cases[0].Expect = nil },
		"unique id":          func(e *verify.Eval) { e.ID = "" },
	} {
		q := req
		e := req.Suite.Evals[0]
		e.Cases = append([]verify.EvalCase(nil), e.Cases...)
		change(&e)
		q.Suite.Evals = []verify.Eval{e}
		r, err := verify.Compare(ctx, q)
		if err == nil {
			err = Complete(ctx, &q, &r, fake(&calls))
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}
