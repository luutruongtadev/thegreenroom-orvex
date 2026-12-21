package verify

import (
	"fmt"
	"math"
)

// Eval scores the answers of an AI task over a set of examples, under the
// Before model and the After model. Package aieval runs it.
type Eval struct {
	ID   string
	Step string
	// Min is the lowest score After may have, 0 to 1.
	Min float64 `json:",omitempty"`
	// MaxDrop is how far After may score below Before, 0.05 by default.
	MaxDrop *float64 `json:",omitempty"`
	// Judge is the model alias that grades criteria.
	Judge string `json:",omitempty"`
	Cases []EvalCase
}

// EvalCase is one example. Its score is the mean of every expected field,
// check and criterion; an answer the task would refuse scores 0.
type EvalCase struct {
	ID    string
	Input map[string]any
	// Expect lists fields whose value is known.
	Expect map[string]any `json:",omitempty"`
	// Checks are CEL conditions over input and output.
	Checks []string `json:",omitempty"`
	// Criteria are graded by the judge.
	Criteria []string `json:",omitempty"`
	// Weight counts the example more or less than the others, 1 by default.
	Weight float64 `json:",omitempty"`
}

// EvalResult reports one Eval. Before is nil when the step is new.
type EvalResult struct {
	ID, Step string
	Before   *float64 `json:",omitempty"`
	After    float64
	// Failure is why the evaluation is a violation, empty when it passed.
	Failure string           `json:",omitempty"`
	Cases   []EvalCaseResult `json:",omitempty"`
	pending bool
}

type EvalCaseResult struct {
	ID            string
	Before, After *EvalAnswer `json:",omitempty"`
}

type EvalAnswer struct {
	Score  float64
	Output map[string]any `json:",omitempty"`
	// Notes say what lost points.
	Notes []string `json:",omitempty"`
}

func (s Suite) checkEvals() error {
	seen := map[string]bool{}
	for _, e := range s.Evals {
		if e.ID == "" || seen[e.ID] || e.Step == "" || len(e.Cases) == 0 {
			return fmt.Errorf("eval %q: a unique id, a step and cases are required", e.ID)
		}
		seen[e.ID] = true
		if !(e.Min >= 0 && e.Min <= 1) || e.MaxDrop != nil && !(*e.MaxDrop >= 0 && *e.MaxDrop <= 1) {
			return fmt.Errorf("eval %s: min and maxDrop are between 0 and 1", e.ID)
		}
		cases := map[string]bool{}
		for _, c := range e.Cases {
			if c.ID == "" || cases[c.ID] {
				return fmt.Errorf("eval %s: missing or duplicate case id %q", e.ID, c.ID)
			}
			cases[c.ID] = true
			if len(c.Expect)+len(c.Checks)+len(c.Criteria) == 0 {
				return fmt.Errorf("eval %s/%s: expect, checks or criteria required", e.ID, c.ID)
			}
			if len(c.Criteria) > 0 && e.Judge == "" {
				return fmt.Errorf("eval %s/%s: criteria need a judge model", e.ID, c.ID)
			}
			if c.Weight < 0 || math.IsNaN(c.Weight) || math.IsInf(c.Weight, 0) {
				return fmt.Errorf("eval %s/%s: invalid weight", e.ID, c.ID)
			}
		}
	}
	return nil
}

// pendingEvals counts every eval as a violation until its answers have
// been scored: a report that skipped them must not pass.
func (r *Report) pendingEvals(s Suite) {
	for _, e := range s.Evals {
		r.Evals = append(r.Evals, EvalResult{ID: e.ID, Step: e.Step, Failure: "not scored", pending: true})
		r.Violations++
	}
}

// SetEvals replaces the pending evaluations with their scores.
func (r *Report) SetEvals(results []EvalResult) {
	for _, e := range r.Evals {
		if e.Failure != "" {
			r.Violations--
		}
	}
	r.Evals = results
	for _, e := range results {
		if e.Failure != "" {
			r.Violations++
		}
	}
	r.Status = Pass
	if r.Violations > 0 {
		r.Status = Fail
	}
}
