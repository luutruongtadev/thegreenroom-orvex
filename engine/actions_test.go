package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

const gatedFlow = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Gated}
spec:
  variables: {limit: int}
  start: Agent
  steps:
    Agent:
      type: job
      worker: agent
      actions:
        - {tool: delete_*, decision: deny}
        - tool: transfer_money
          args: {amount: int}
          when: "args.amount > limit"
          decision: approve
          candidateGroups: [accounting]
        - {tool: "*", decision: allow}
      next: Done
    Done: {type: end}`

func TestActionGate(t *testing.T) {
	e := testRuntime(t)
	ctx := context.Background()
	tenant := uuid.NewString()
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: gatedFlow})
	if err != nil {
		t.Fatal(err)
	}
	i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "g", Variables: map[string]any{"limit": int64(20_000_000)}})
	if err != nil {
		t.Fatal(err)
	}
	claims, err := e.Activate(ctx, tenant, "agent", 1, 0, 30*time.Second)
	if err != nil || len(claims) != 1 {
		t.Fatal(claims, err)
	}
	j := claims[0]
	cmd := Command{Step: j.Step, Revision: j.Revision, Lease: j.Lease}
	ask := func(key, tool string, args map[string]any) Action {
		t.Helper()
		a, err := e.RequestAction(ctx, tenant, i.ID, cmd, ActionRequest{Key: key, Tool: tool, Args: args})
		if err != nil {
			t.Fatal(key, err)
		}
		return a
	}
	if a := ask("k1", "lookup_po", nil); a.Status != ActionAllowed || !a.Permitted() {
		t.Fatal(a)
	}
	if a := ask("k2", "delete_invoice", nil); a.Status != ActionDenied || a.Rule != 0 {
		t.Fatal(a)
	}
	pay := map[string]any{"amount": int64(25_000_000), "to": "Phuc An"}
	if a := ask("k3", "transfer_money", pay); a.Status != ActionPending || a.CandidateGroups[0] != "accounting" {
		t.Fatal(a)
	}
	if a, err := e.WaitAction(ctx, tenant, i.ID, cmd, "k3", 0); err != nil || a.Final() {
		t.Fatal("must still wait", a, err)
	}
	// Only the holder of the current lease may ask or wait.
	stale := cmd
	stale.Lease = "stale"
	if _, err := e.RequestAction(ctx, tenant, i.ID, stale, ActionRequest{Key: "k9", Tool: "lookup_po"}); !errors.Is(err, ErrConflict) {
		t.Fatal("stale lease accepted", err)
	}
	accountant := WithGroups(WithActor(ctx, "lan"), []string{"accounting"}, false)
	seller := WithGroups(WithActor(ctx, "minh"), []string{"sales"}, false)
	if list, err := e.PendingActions(seller, tenant); err != nil || len(list) != 0 {
		t.Fatal("sales must not see the approval", list, err)
	}
	if list, err := e.PendingActions(accountant, tenant); err != nil || len(list) != 1 || list[0].Args["amount"] != int64(25_000_000) || list[0].BusinessKey != "g" {
		t.Fatalf("%+v %v", list, err)
	}
	yes := true
	if _, err := e.DecideAction(seller, tenant, i.ID, "Agent", "k3", ActionDecision{Approve: &yes, Reason: "ok"}); !errors.Is(err, ErrConflict) {
		t.Fatal("non-candidate decided", err)
	}
	done := make(chan Action)
	go func() {
		a, _ := e.WaitAction(ctx, tenant, i.ID, cmd, "k3", 10*time.Second)
		done <- a
	}()
	a, err := e.DecideAction(accountant, tenant, i.ID, "Agent", "k3", ActionDecision{Approve: &yes, Reason: "matches PO-881"})
	if err != nil || a.Status != ActionApproved || a.Decider != "lan" {
		t.Fatal(a, err)
	}
	if got := <-done; got.Status != ActionApproved {
		t.Fatal("waiting agent did not see the approval", got)
	}
	if _, err := e.DecideAction(accountant, tenant, i.ID, "Agent", "k3", ActionDecision{Approve: &yes, Reason: "again"}); !errors.Is(err, ErrConflict) {
		t.Fatal("decided twice", err)
	}
	// Asking again with the same key returns the decision; other args conflict.
	if again := ask("k3", "transfer_money", pay); again.Status != ActionApproved {
		t.Fatal(again)
	}
	if _, err := e.RequestAction(ctx, tenant, i.ID, cmd, ActionRequest{Key: "k3", Tool: "transfer_money", Args: map[string]any{"amount": int64(1)}}); !errors.Is(err, ErrConflict) {
		t.Fatal("key reused for other arguments", err)
	}
	acts, err := e.Activities(ctx, tenant, i.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	gates := map[string]Activity{}
	for _, x := range acts {
		if x.Kind == "gate" {
			gates[x.ID] = x
		}
	}
	if len(gates) != 3 || gates["gate:k1"].Status != "ok" || gates["gate:k2"].Status != "error" || gates["gate:k3"].Status != "ok" || gates["gate:k3"].Attributes["decider"] != "lan" {
		t.Fatalf("%+v", gates)
	}
	all, err := e.InstanceActions(ctx, tenant, i.ID)
	if err != nil || len(all) != 3 {
		t.Fatal(all, err)
	}
}
