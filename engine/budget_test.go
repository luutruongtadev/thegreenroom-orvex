package engine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

const budgetFlow = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Capped}
spec:
  start: Work
  steps:
    Work:
      type: job
      worker: agent
      budget: {cost: 0.5, tokens: 100000, toolCalls: 2}
      actions:
        - {tool: "*", decision: allow}
      next: Done
    Done: {type: end}`

// An agent that overspends is stopped with an incident and no retry.
func TestAgentBudget(t *testing.T) {
	e := testRuntime(t)
	ctx := context.Background()
	tenant := uuid.NewString()
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: budgetFlow})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	done := now.Add(time.Second)
	// start returns the leased job of a new instance.
	start := func(key string) (Instance, Command) {
		t.Helper()
		i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: key})
		if err != nil {
			t.Fatal(err)
		}
		claims, err := e.Activate(ctx, tenant, "agent", 1, 0, 30*time.Second)
		if err != nil || len(claims) != 1 {
			t.Fatal(claims, err)
		}
		return i, Command{Step: claims[0].Step, Revision: claims[0].Revision, Lease: claims[0].Lease}
	}
	tool := func(n string, cost int64) Activity {
		return Activity{ID: n, Kind: "tool", Name: "t", Status: "ok", Started: now, Finished: &done, CostMicros: cost}
	}

	// Too many tool calls.
	i, cmd := start("calls")
	for _, id := range []string{"a1", "a2"} {
		if _, err := e.ReportActivity(ctx, tenant, i.ID, cmd, []Activity{tool(id, 0)}); err != nil {
			t.Fatal(id, err)
		}
	}
	if b, err := e.Budgets(ctx, tenant, i.ID); err != nil || len(b) != 1 || b[0].Used.ToolCalls != 2 || b[0].Exceeded != "" || b[0].Limit.CostMicros != 500000 {
		t.Fatalf("%+v %v", b, err)
	}
	_, err = e.ReportActivity(ctx, tenant, i.ID, cmd, []Activity{tool("a3", 0)})
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "tool calls 3 of 2") {
		t.Fatal("overspend not stopped", err)
	}
	got, err := e.Get(ctx, tenant, i.ID)
	if err != nil || got.Status != "incident" || !strings.Contains(got.Failure, "budget exceeded: tool calls 3 of 2") {
		t.Fatalf("%+v %v", got, err)
	}
	// The lease went with it: the worker's next calls are aborted, and the
	// activity that overspent stays visible.
	if _, err := e.ReportActivity(ctx, tenant, i.ID, cmd, []Activity{tool("a4", 0)}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if all, _ := e.Activities(ctx, tenant, i.ID, 0); len(all) != 3 {
		t.Fatal(len(all))
	}
	if b, _ := e.Budgets(ctx, tenant, i.ID); b[0].Exceeded == "" {
		t.Fatalf("%+v", b)
	}

	// Too much cost, found when the agent next asks the gate.
	i, cmd = start("cost")
	if _, err := e.ReportActivity(ctx, tenant, i.ID, cmd, []Activity{{ID: "m", Kind: "model", Name: "plan", Status: "ok", Started: now, Finished: &done, CostMicros: 600000}}); !errors.Is(err, ErrConflict) {
		t.Fatal("cost over budget accepted", err)
	}
	if got, _ := e.Get(ctx, tenant, i.ID); got.Status != "incident" || !strings.Contains(got.Failure, "cost 0.6 of 0.5") {
		t.Fatalf("%+v", got)
	}

	// The gate stops an agent whose spending was reported in earlier batches
	// when the limit is checked there. Here the report stays within budget.
	i, cmd = start("gate")
	if _, err := e.ReportActivity(ctx, tenant, i.ID, cmd, []Activity{{ID: "m", Kind: "model", Name: "plan", Status: "ok", Started: now, Finished: &done, CostMicros: 400000}}); err != nil {
		t.Fatal(err)
	}
	if a, err := e.RequestAction(ctx, tenant, i.ID, cmd, ActionRequest{Key: "k", Tool: "x"}); err != nil || a.Status != ActionAllowed {
		t.Fatal(a, err)
	}
	// Spending grows without the agent reporting through ReportActivity,
	// for instance with attempts of a slow worker: the gate still checks.
	if _, err := e.db.Exec(ctx, "UPDATE orvex_activities SET cost_micros=900000 WHERE tenant=$1 AND id=$2", tenant, i.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RequestAction(ctx, tenant, i.ID, cmd, ActionRequest{Key: "k2", Tool: "y"}); !errors.Is(err, ErrConflict) {
		t.Fatal("gate granted an action over budget", err)
	}
	if got, _ := e.Get(ctx, tenant, i.ID); got.Status != "incident" {
		t.Fatalf("%+v", got)
	}
	// An operator resolves the incident; the next attempt has a fresh budget.
	incident, _ := e.Get(ctx, tenant, i.ID)
	if _, err := e.Resolve(WithActor(ctx, "op"), tenant, i.ID, Command{Revision: incident.Revision}); err != nil {
		t.Fatal(err)
	}
	claims, err := e.Activate(ctx, tenant, "agent", 1, 0, 30*time.Second)
	if err != nil || len(claims) != 1 {
		t.Fatal(claims, err)
	}
	next := Command{Step: claims[0].Step, Revision: claims[0].Revision, Lease: claims[0].Lease}
	if _, err := e.ReportActivity(ctx, tenant, i.ID, next, []Activity{tool("n1", 0)}); err != nil {
		t.Fatal("a resolved job must get a fresh budget", err)
	}
}
