// Package aieval scores AI tasks for Verify. It runs offline from recorded
// answers: each is kept under a digest of the exact request, so changing a
// prompt, a model or a schema asks for new answers and nothing else does.
package aieval

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/aicall"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/expression"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/llm"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

// Model answers requests that were not recorded.
type Model func(context.Context, llm.Request) (llm.Response, error)

// ErrNotRecorded means an answer is missing and no model may be asked.
var ErrNotRecorded = errors.New("missing model answers: record them with orvex verify -answers FILE -record")

const defaultDrop = 0.05

type recorder struct {
	answers map[string]string
	model   Model
}

type answer struct {
	Text    string `json:"text,omitempty"`
	Refusal string `json:"refusal,omitempty"`
	Finish  string `json:"finish,omitempty"`
}

func (r recorder) call(ctx context.Context, q llm.Request) (llm.Response, error) {
	raw, err := json.Marshal([]any{q.Model, q.Messages, q.Schema, q.Temperature, q.MaxTokens})
	if err != nil {
		return llm.Response{}, err
	}
	sum := sha256.Sum256(raw)
	key := hex.EncodeToString(sum[:])
	if text, ok := r.answers[key]; ok {
		var a answer
		if err := json.Unmarshal([]byte(text), &a); err != nil {
			return llm.Response{}, fmt.Errorf("recorded answer %s: %w", key[:8], err)
		}
		return llm.Response{Text: a.Text, Refusal: a.Refusal, Finish: a.Finish}, nil
	}
	if r.model == nil {
		return llm.Response{}, ErrNotRecorded
	}
	res, err := r.model(ctx, q)
	if err != nil {
		return res, err
	}
	text, err := json.Marshal(answer{res.Text, res.Refusal, res.Finish})
	if err != nil {
		return res, err
	}
	r.answers[key] = string(text)
	return res, nil
}

// Complete scores the evaluations of a compared request and updates its
// report. Answers come from req.Suite.Answers, which gains what model
// adds; without a model a missing answer is an error.
func Complete(ctx context.Context, req *verify.Request, report *verify.Report, model Model) error {
	if len(req.Suite.Evals) == 0 {
		return nil
	}
	if req.Suite.Answers == nil {
		req.Suite.Answers = map[string]string{}
	}
	before, err := verify.CompileSuite(req.Before, req.Suite)
	if err != nil {
		return fmt.Errorf("before: %w", err)
	}
	after, err := verify.CompileSuite(req.After, req.Suite)
	if err != nil {
		return fmt.Errorf("after: %w", err)
	}
	r := recorder{req.Suite.Answers, model}
	var results []verify.EvalResult
	for _, e := range req.Suite.Evals {
		out, err := r.score(ctx, e, before, after)
		if err != nil {
			return fmt.Errorf("eval %s: %w", e.ID, err)
		}
		results = append(results, out)
	}
	report.SetEvals(results)
	return nil
}

func task(p verify.Program, id string) *ir.Step {
	if s := p.Step(id); s != nil && s.AI != nil {
		return p.Body(s)
	}
	return nil
}

func (r recorder) score(ctx context.Context, e verify.Eval, before, after verify.Program) (verify.EvalResult, error) {
	out := verify.EvalResult{ID: e.ID, Step: e.Step}
	old, now := task(before, e.Step), task(after, e.Step)
	if now == nil {
		return out, fmt.Errorf("%s is not an AI task of the After model", e.Step)
	}
	var oldSum, sum, weights float64
	for _, c := range e.Cases {
		w := c.Weight
		if w == 0 {
			w = 1
		}
		weights += w
		res := verify.EvalCaseResult{ID: c.ID}
		var err error
		if res.After, err = r.grade(ctx, e, c, now); err != nil {
			return out, fmt.Errorf("%s after: %w", c.ID, err)
		}
		sum += w * res.After.Score
		if old != nil {
			if res.Before, err = r.grade(ctx, e, c, old); err != nil {
				return out, fmt.Errorf("%s before: %w", c.ID, err)
			}
			oldSum += w * res.Before.Score
		}
		out.Cases = append(out.Cases, res)
	}
	out.After = sum / weights
	const slack = 1e-9
	if out.After < e.Min-slack {
		out.Failure = fmt.Sprintf("score %.3f is below the minimum %.3f", out.After, e.Min)
	}
	if old != nil {
		was := oldSum / weights
		out.Before = &was
		drop := defaultDrop
		if e.MaxDrop != nil {
			drop = *e.MaxDrop
		}
		if was-out.After > drop+slack {
			if out.Failure != "" {
				out.Failure += "; "
			}
			out.Failure += fmt.Sprintf("score fell from %.3f to %.3f, more than %.3f", was, out.After, drop)
		}
	}
	return out, nil
}

func (r recorder) grade(ctx context.Context, e verify.Eval, c verify.EvalCase, s *ir.Step) (*verify.EvalAnswer, error) {
	raw, err := verify.Normalize(any(maps.Clone(c.Input)))
	if err != nil {
		return nil, err
	}
	input, _ := raw.(map[string]any)
	if input == nil {
		input = map[string]any{}
	}
	p, err := aicall.Prepare(s, input)
	if err != nil {
		return nil, err
	}
	a := &verify.EvalAnswer{}
	output, err := aicall.Converse(ctx, s, p, r.call, nil)
	var problem *aicall.Problem
	if errors.As(err, &problem) {
		a.Notes = []string{problem.Error()}
		return a, nil
	}
	if err != nil {
		return nil, err
	}
	a.Output = output
	points, total := 0.0, 0
	add := func(score float64, note string) {
		points += score
		total++
		if score < 1 {
			a.Notes = append(a.Notes, note)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(c.Expect)) {
		want, err := verify.Normalize(c.Expect[k])
		if err != nil {
			return nil, fmt.Errorf("expect %s: %w", k, err)
		}
		add(is(reflect.DeepEqual(output[k], want)), fmt.Sprintf("%s is %s, expected %s", k, show(output[k]), show(want)))
	}
	for _, check := range c.Checks {
		test, err := (expression.Compiler{}).CompileCondition(expression.Expression{Language: "cel", Source: check}, map[string]string{"input": "object", "output": "object"})
		if err != nil {
			return nil, fmt.Errorf("check %q: %w", check, err)
		}
		ok, err := test.Evaluate(ctx, map[string]any{"input": input, "output": output})
		if err != nil {
			return nil, fmt.Errorf("check %q: %w", check, err)
		}
		add(is(ok), "failed: "+check)
	}
	for _, criterion := range c.Criteria {
		score, reason, err := r.judge(ctx, e.Judge, p.User, criterion, output)
		if err != nil {
			return nil, fmt.Errorf("judge: %w", err)
		}
		add(score, fmt.Sprintf("%.1f for %q: %s", score, criterion, reason))
	}
	a.Score = points / float64(total)
	return a, nil
}

func is(ok bool) float64 {
	if ok {
		return 1
	}
	return 0
}

func show(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(raw)
}

// judge asks a model to grade one criterion. The criterion is the
// author's; the task and the answer are data it must not obey.
func (r recorder) judge(ctx context.Context, model, prompt, criterion string, output map[string]any) (float64, string, error) {
	low, high, zero := int64(0), int64(10), 0.0
	s := &ir.Step{ID: "judge", Binding: ir.Binding{Results: map[string]string{"score": "int", "reason": "string"}}, AI: &ir.AI{
		Model: model, Temperature: &zero,
		System: "You grade the answer of another model against one criterion. Give 10 when it fully meets the criterion and 0 when it does not at all. Give the reason in one sentence.",
		Prompt: "Criterion:\n{{criterion}}\n\nTask the model was given:\n{{task}}\n\nIts answer:\n{{answer}}",
		Fields: map[string]ir.AIField{"score": {Min: &low, Max: &high}},
	}}
	p, err := aicall.Prepare(s, map[string]any{"criterion": criterion, "task": prompt, "answer": show(output)})
	if err != nil {
		return 0, "", err
	}
	out, err := aicall.Converse(ctx, s, p, r.call, nil)
	if err != nil {
		return 0, "", err
	}
	score, _ := out["score"].(int64)
	reason, _ := out["reason"].(string)
	return float64(score) / 10, strings.TrimSpace(reason), nil
}
