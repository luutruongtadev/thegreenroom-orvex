package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

// A job waiting for an approval can be released so that no worker is held,
// and comes back, with the decision, once a person decides.
func TestParkJobUntilDecided(t *testing.T) {
	e := testRuntime(t)
	ctx := context.Background()
	tenant := uuid.NewString()
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: gatedFlow})
	if err != nil {
		t.Fatal(err)
	}
	i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "p", Variables: map[string]any{"limit": int64(20_000_000)}})
	if err != nil {
		t.Fatal(err)
	}
	claim := func() Command {
		t.Helper()
		claims, err := e.Activate(ctx, tenant, "agent", 1, 0, 30*time.Second)
		if err != nil || len(claims) != 1 {
			t.Fatal("no job to claim", claims, err)
		}
		return Command{Step: claims[0].Step, Revision: claims[0].Revision, Lease: claims[0].Lease}
	}
	cmd := claim()
	big := map[string]any{"amount": int64(25_000_000)}
	ask := func(c Command, key string, args map[string]any) Action {
		t.Helper()
		a, err := e.RequestAction(ctx, tenant, i.ID, c, ActionRequest{Key: key, Tool: "transfer_money", Args: args})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	if a := ask(cmd, "k1", big); a.Status != ActionPending {
		t.Fatal(a)
	}
	if err := e.ParkJob(ctx, tenant, i.ID, Command{Step: cmd.Step, Revision: cmd.Revision, Lease: "stale"}, "k1"); !errors.Is(err, ErrConflict) {
		t.Fatal("stale lease parked the job", err)
	}
	if err := e.ParkJob(ctx, tenant, i.ID, cmd, "k1"); err != nil {
		t.Fatal(err)
	}
	got, _ := e.Get(ctx, tenant, i.ID)
	if got.Status != "retry" || got.Parked != "k1" || got.Failures != 0 || got.Failure != "" {
		t.Fatalf("%+v", got)
	}
	// Released: nothing to claim, and the old lease is worth nothing.
	if claims, _ := e.Activate(ctx, tenant, "agent", 1, 0, 30*time.Second); len(claims) != 0 {
		t.Fatal("a parked job was claimed", claims)
	}
	if _, err := e.Heartbeat(ctx, tenant, i.ID, cmd); !errors.Is(err, ErrConflict) {
		t.Fatal("old lease still works", err)
	}
	// The decision releases it again, with the same key and the decision.
	yes := true
	accountant := WithGroups(WithActor(ctx, "lan"), []string{"accounting"}, false)
	if _, err := e.DecideAction(accountant, tenant, i.ID, cmd.Step, "k1", ActionDecision{Approve: &yes, Reason: "ok"}); err != nil {
		t.Fatal(err)
	}
	got, _ = e.Get(ctx, tenant, i.ID)
	if got.Status != "job" || got.Parked != "" || got.Failures != 0 {
		t.Fatalf("%+v", got)
	}
	cmd = claim()
	if a := ask(cmd, "k1", big); a.Status != ActionApproved || !a.Permitted() || a.Decider != "lan" {
		t.Fatalf("the resumed agent must find its decision: %+v", a)
	}

	// Parking on an action decided meanwhile is refused: ask again.
	a := ask(cmd, "k2", map[string]any{"amount": int64(30_000_000)})
	if _, err := e.db.Exec(ctx, "UPDATE orvex_actions SET status='rejected',decider='lan',note='no' WHERE tenant=$1 AND id=$2 AND key='k2'", tenant, i.ID); err != nil || a.Status != ActionPending {
		t.Fatal(err, a)
	}
	if err := e.ParkJob(ctx, tenant, i.ID, cmd, "k2"); !errors.Is(err, ErrConflict) {
		t.Fatal("parked on a decided action", err)
	}
	if got, _ := e.Get(ctx, tenant, i.ID); got.Status != "job" {
		t.Fatalf("%+v", got)
	}

	// A decision that never reached unpark is picked up by the next tick.
	ask(cmd, "k3", map[string]any{"amount": int64(40_000_000)})
	if err := e.ParkJob(ctx, tenant, i.ID, cmd, "k3"); err != nil {
		t.Fatal(err)
	}
	if err := e.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.Get(ctx, tenant, i.ID); got.Status != "retry" {
		t.Fatalf("released before any decision: %+v", got)
	}
	if _, err := e.db.Exec(ctx, "UPDATE orvex_actions SET status='approved',decider='lan',note='ok' WHERE tenant=$1 AND id=$2 AND key='k3'", tenant, i.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.Get(ctx, tenant, i.ID); got.Status != "job" || got.Parked != "" {
		t.Fatalf("%+v", got)
	}
	claim()
}
