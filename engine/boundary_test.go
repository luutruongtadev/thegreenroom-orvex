package engine

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

const deadline = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Deadline}
spec:
  variables: {ok: bool}
  start: Fork
  steps:
    Fork: {type: parallel, next: [Review, Charge]}
    Review:
      type: human
      form: {ok: bool}
      timeout: {seconds: 1, next: Escalate}
      next: ReviewDone
    Escalate: {type: human, next: ReviewDone}
    ReviewDone: {type: choice, next: Join}
    Charge:
      type: job
      worker: charge
      timeout: {seconds: 1, next: ChargeDone}
      next: ChargeDone
    ChargeDone: {type: choice, next: Join}
    Join: {type: parallel, next: Done}
    Done: {type: end}
`

func TestBoundaryTimers(t *testing.T) {
	db := os.Getenv("ORVEX_TEST_DB")
	if db == "" {
		t.Skip("ORVEX_TEST_DB required")
	}
	ctx := context.Background()
	tenant := uuid.NewString()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	e, err := Open(ctx, db)
	check(err)
	defer e.Close()
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: deadline})
	check(err)
	i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "D"})
	check(err)
	if len(i.Waits) != 2 || i.Waits[0].Deadline == nil || i.Waits[1].Deadline == nil {
		t.Fatal(i.Waits)
	}
	job, err := e.Claim(ctx, tenant, "charge")
	check(err)
	// Nothing is due yet.
	check(e.Tick(ctx))
	if now, _ := e.Get(ctx, tenant, i.ID); now.Revision != i.Revision {
		t.Fatal("timer fired early", now.Revision)
	}
	time.Sleep(1100 * time.Millisecond)
	check(e.Tick(ctx))
	got, err := e.Get(ctx, tenant, i.ID)
	check(err)
	if len(got.Waits) != 1 || got.Waits[0].Step != "Escalate" || !slices.Contains(got.Path, "Review.timeout") || !slices.Contains(got.Path, "Charge.timeout") || got.Arrivals["Join"] != 1 {
		t.Fatal(got.Waits, got.Path, got.Arrivals)
	}
	// The interrupted job and task can no longer finish.
	_, err = e.Complete(ctx, tenant, i.ID, Command{Step: "Charge", Revision: job.Revision, Lease: job.Lease})
	if !errors.Is(err, ErrConflict) {
		t.Fatal("late job accepted", err)
	}
	_, err = e.Complete(ctx, tenant, i.ID, Command{Step: "Review", Revision: i.Revision, Output: map[string]any{"ok": true}})
	if !errors.Is(err, ErrConflict) {
		t.Fatal("late review accepted", err)
	}
	done, err := e.Complete(ctx, tenant, i.ID, Command{Step: "Escalate", Revision: got.Waits[0].Revision})
	check(err)
	if done.Status != "completed" || done.Variables["ok"] != nil {
		t.Fatal(done)
	}
	if n, err := e.Replay(ctx, tenant, i.ID); err != nil || n != 4 {
		t.Fatal("replay", n, err)
	}
}
