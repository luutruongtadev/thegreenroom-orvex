package aiworker

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/aicall"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/llm"
)

// server fakes an OpenAI-compatible model: it answers from a script.
type server struct {
	mu     sync.Mutex
	script []string
	seen   []map[string]any
	hook   func(stage, text string) bool
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var body map[string]any
	json.NewDecoder(r.Body).Decode(&body)
	if r.URL.Path == "/hook" {
		ok := s.hook(body["stage"].(string), body["text"].(string))
		json.NewEncoder(w).Encode(map[string]any{"allowed": ok, "reason": "policy 7"})
		return
	}
	body["auth"] = r.Header.Get("Authorization")
	s.seen = append(s.seen, body)
	if len(s.script) == 0 {
		http.Error(w, "nothing scripted", 500)
		return
	}
	next := s.script[0]
	s.script = s.script[1:]
	if code := 0; next[0] == '!' {
		fmt.Sscanf(next, "!%d", &code)
		http.Error(w, "down", code)
		return
	}
	reply := map[string]any{"content": next}
	if next == "refuse" {
		reply = map[string]any{"content": nil, "refusal": "cannot help"}
	}
	json.NewEncoder(w).Encode(map[string]any{"model": "m-1", "choices": []any{map[string]any{"finish_reason": "stop", "message": reply}},
		"usage": map[string]any{"prompt_tokens": 100, "completion_tokens": 10}})
}

type rig struct {
	*testing.T
	*server
	ctx    context.Context
	e      *engine.Engine
	tenant string
}

func setup(t *testing.T, concurrency int) rig {
	t.Helper()
	db := os.Getenv("ORVEX_TEST_DB")
	if db == "" {
		t.Skip("ORVEX_TEST_DB required")
	}
	ctx, cancel := context.WithCancel(context.Background())
	e, err := engine.Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	s := &server{hook: func(string, string) bool { return true }}
	web := httptest.NewServer(s)
	t.Setenv("AI_TEST_KEY", "k")
	tenant := uuid.NewString()
	g, err := llm.New(llm.Config{Models: []llm.Model{
		{Alias: "main", URL: web.URL + "/v1", KeyEnv: "AI_TEST_KEY", InputCost: 2, OutputCost: 10, Fallback: []string{"backup"}, Tenants: []string{tenant}},
		{Alias: "backup", URL: web.URL + "/v1", Tenants: []string{tenant}},
	}, Guardrail: &llm.Hook{URL: web.URL + "/hook"}})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		Runner{Engine: e, Models: g, Concurrency: concurrency, Logf: t.Logf}.Run(ctx)
	}()
	t.Cleanup(func() { cancel(); <-done; web.Close(); e.Close() })
	return rig{t, s, ctx, e, tenant}
}

func (r rig) start(ai, extra string, script ...string) engine.Instance {
	r.Helper()
	r.mu.Lock()
	r.script, r.seen = script, nil
	r.mu.Unlock()
	d, err := r.e.Deploy(r.ctx, r.tenant, engine.Definition{Format: ".yaml", Source: `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Mail}
spec:
  start: Read
  variables: {mail: string, kind: string, amount: int, why: string}
  steps:
    Read:
      type: job
      retries: 1
      inputs: {mail: "= mail"}
      results: {kind: string, amount: int}
      ai: {prompt: "Classify: {{mail}}", fields: {kind: {enum: [invoice, other]}, amount: {min: 0}}` + ai + `}
      catch:
        - {error: AI_GUARDRAIL, next: Blocked, outputs: {why: errorMessage}}
        - {error: AI_REJECTED, next: Blocked, outputs: {why: errorMessage}}
        - {next: Bad, outputs: {why: errorCode}}
` + extra + `
      next: Done
    Blocked: {type: end}
    Bad: {type: end}
    Done: {type: end}
`})
	if err != nil {
		r.Fatal(err)
	}
	i, err := r.e.Start(r.ctx, r.tenant, engine.StartRequest{Deployment: d, BusinessKey: uuid.NewString(), Variables: map[string]any{"mail": "Pay ana@x.vn 500"}})
	if err != nil {
		r.Fatal(err)
	}
	return i
}

func (r rig) until(id string, ok func(engine.Instance) bool) engine.Instance {
	r.Helper()
	var i engine.Instance
	for range 300 {
		var err error
		if i, err = r.e.Get(r.ctx, r.tenant, id); err != nil {
			r.Fatal(err)
		}
		if ok(i) {
			return i
		}
		time.Sleep(10 * time.Millisecond)
	}
	r.Fatal("stuck", i.Status, i.Step, i.Failure)
	return i
}

func (r rig) ends(id, step string) engine.Instance {
	r.Helper()
	i := r.until(id, func(i engine.Instance) bool { return i.Status == "completed" || i.Status == "incident" })
	if i.Status != "completed" || i.Step != step {
		r.Fatal(i.Status, i.Step, i.Failure, i.Variables)
	}
	return i
}

const good = `{"kind":"invoice","amount":500}`

func TestAITask(t *testing.T) {
	r := setup(t, 2)
	i := r.ends(r.start("", "", good).ID, "Done")
	if i.Variables["kind"] != "invoice" || i.Variables["amount"] != int64(500) {
		t.Fatal(i.Variables)
	}
	q := r.seen[0]
	format := q["response_format"].(map[string]any)["json_schema"].(map[string]any)
	if q["model"] != "main" || q["auth"] != "Bearer k" || format["strict"] != true || !strings.Contains(fmt.Sprint(q["messages"]), "Classify: Pay ana@x.vn 500") {
		t.Fatal(q)
	}
	acts, err := r.e.Activities(r.ctx, r.tenant, i.ID, 0)
	if err != nil || len(acts) != 1 || acts[0].Kind != "model" || acts[0].InputTokens != 100 || acts[0].CostMicros != 300 || acts[0].Status != "ok" {
		t.Fatal(acts, err)
	}

	// A wrong answer is repaired once, then thrown.
	r.ends(r.start("", "", `{"kind":"spam","amount":1}`, "```json\n"+good+"\n```").ID, "Done")
	if m := fmt.Sprint(r.seen[1]["messages"]); !strings.Contains(m, `must be one of`) {
		t.Fatal(m)
	}
	if i = r.ends(r.start("", "", "no", "still no").ID, "Bad"); i.Variables["why"] != aicall.InvalidOutput {
		t.Fatal(i.Variables)
	}
	if i = r.ends(r.start("", "", "refuse").ID, "Bad"); i.Variables["why"] != aicall.Refused {
		t.Fatal(i.Variables)
	}
	// An overloaded model falls back; when both are down the job fails.
	r.ends(r.start("", "", "!503", good).ID, "Done")
	if r.seen[1]["model"] != "backup" || r.seen[1]["auth"] != "" {
		t.Fatal(r.seen[1])
	}
	i = r.until(r.start("", "", "!503", "!500").ID, func(i engine.Instance) bool { return i.Status == "incident" })
	if !strings.Contains(i.Failure, "main: HTTP 503") || !strings.Contains(i.Failure, "backup: HTTP 500") {
		t.Fatal(i.Failure)
	}
	// Over budget the attempt stops, without a retry.
	i = r.until(r.start("", "      budget: {tokens: 50}", good).ID, func(i engine.Instance) bool { return i.Status == "incident" })
	if !strings.Contains(i.Failure, "budget exceeded: tokens 110 of 50") {
		t.Fatal(i.Failure)
	}
}

func TestAIGuardrails(t *testing.T) {
	r := setup(t, 2)
	i := r.ends(r.start(", guard: {pii: redact}", "", good).ID, "Done")
	if m := fmt.Sprint(r.seen[0]["messages"]); !strings.Contains(m, "Pay [email] 500") || strings.Contains(m, "ana@x.vn") {
		t.Fatal(m)
	}
	i = r.ends(r.start(", guard: {pii: block}", "").ID, "Blocked")
	if len(r.seen) != 0 || i.Variables["why"] != "the input contains email" {
		t.Fatal(r.seen, i.Variables)
	}
	r.ends(r.start(", guard: {maxInputChars: 5}", "").ID, "Blocked")
	r.ends(r.start(`, guard: {deny: ["(?i)invoice"]}`, "", good).ID, "Blocked")
	r.ends(r.start(`, guard: {deny: ["invoice"], onDeny: retry}`, "", good, `{"kind":"other","amount":1}`).ID, "Done")
	r.mu.Lock()
	r.hook = func(stage, _ string) bool { return stage != "output" }
	r.mu.Unlock()
	i = r.ends(r.start(`, guard: {hook: true}`, "", good).ID, "Blocked")
	if i.Variables["why"] != "the guardrail service refused the answer: policy 7" {
		t.Fatal(i.Variables)
	}
}

// decide answers the one pending action of an instance.
func (r rig) decide(id string, approve bool) engine.Action {
	r.Helper()
	r.until(id, func(i engine.Instance) bool { return i.Parked != "" })
	ctx := engine.WithGroups(engine.WithActor(r.ctx, "lan"), []string{"accounting"}, false)
	all, err := r.e.PendingActions(ctx, r.tenant)
	if err != nil || len(all) != 1 {
		r.Fatal(all, err)
	}
	a, err := r.e.DecideAction(ctx, r.tenant, id, all[0].Step, all[0].Key, engine.ActionDecision{Approve: &approve, Reason: "checked"})
	if err != nil {
		r.Fatal(err)
	}
	return a
}

func TestAIReviewsAndGate(t *testing.T) {
	r := setup(t, 2)
	const rules = `      actions:
        - {tool: ai.result, args: {amount: int}, when: "args.amount >= 500", decision: approve, candidateGroups: [accounting]}
        - {tool: ai.result, decision: allow}`
	i := r.start("", rules, good)
	a := r.decide(i.ID, true)
	if a.Tool != "ai.result" || !reflect.DeepEqual(a.Args, map[string]any{"kind": "invoice", "amount": int64(500)}) {
		t.Fatal(a)
	}
	// The approved answer is used. The model is not asked for another.
	i = r.ends(i.ID, "Done")
	if len(r.seen) != 1 || i.Variables["amount"] != int64(500) {
		t.Fatal(len(r.seen), i.Variables)
	}
	i = r.start("", rules, good)
	r.decide(i.ID, false)
	if i = r.ends(i.ID, "Blocked"); i.Variables["why"] != "rejected by lan: checked" {
		t.Fatal(i.Variables)
	}
	r.ends(r.start("", rules, `{"kind":"other","amount":1}`).ID, "Done")

	// People may let content through that a guardrail stopped.
	const review = ", reviewGroups: [accounting]}"
	i = r.start(", guard: {pii: review"+review, "", good)
	if a = r.decide(i.ID, true); a.Tool != "ai.guard" || a.Reason != "the input contains email" || len(r.seen) != 0 {
		t.Fatal(a, r.seen)
	}
	r.ends(i.ID, "Done")
	i = r.start(", guard: {deny: [invoice], onDeny: review"+review, "", good)
	r.decide(i.ID, true)
	if i = r.ends(i.ID, "Done"); len(r.seen) != 1 || i.Variables["kind"] != "invoice" {
		t.Fatal(len(r.seen), i.Variables)
	}
}

func TestAIPerItem(t *testing.T) {
	r := setup(t, 1)
	r.mu.Lock()
	r.script = []string{`{"n":1}`, `{"n":1}`, `{"n":1}`}
	r.mu.Unlock()
	d, err := r.e.Deploy(r.ctx, r.tenant, engine.Definition{Format: ".yaml", Source: `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Items}
spec:
  start: Each
  variables: {items: array, all: array}
  steps:
    Each:
      type: job
      results: {n: int}
      ai: {prompt: "Count {{item}}"}
      forEach: {in: items, as: item, collect: {into: all, from: n}}
      next: Done
    Done: {type: end}
`})
	if err != nil {
		t.Fatal(err)
	}
	i, err := r.e.Start(r.ctx, r.tenant, engine.StartRequest{Deployment: d, BusinessKey: "k", Variables: map[string]any{"items": []any{"a", "b", "c"}}})
	if err != nil {
		t.Fatal(err)
	}
	i = r.ends(i.ID, "Done")
	if !reflect.DeepEqual(i.Variables["all"], []any{int64(1), int64(1), int64(1)}) || !strings.Contains(fmt.Sprint(r.seen), "Count c") {
		t.Fatal(i.Variables)
	}
}
