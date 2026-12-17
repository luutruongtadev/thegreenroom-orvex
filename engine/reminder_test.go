package engine

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

const reminder = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Reminder}
spec:
  variables: {ok: bool, amount: int, receipt: string}
  start: Fork
  steps:
    Fork: {type: parallel, next: [Approve, Charge]}
    Approve:
      type: human
      form: {ok: bool}
      timeout: {seconds: 1, next: Remind, interrupting: false}
      next: Join
    Remind: {type: job, worker: notify, inputs: {amount: amount}, next: Reminded}
    Reminded: {type: end}
    Charge:
      type: job
      worker: charge
      results: {receipt: string}
      timeout: {seconds: 1, next: Nudge, interrupting: false}
      next: Join
    Nudge: {type: task, next: Nudged}
    Nudged: {type: end}
    Join: {type: parallel, next: Done}
    Done: {type: end}
`

func TestNonInterruptingTimer(t *testing.T) {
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
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: reminder})
	check(err)
	i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "R", Variables: map[string]any{"amount": int64(5)}})
	check(err)
	// The charge worker holds a lease across the timer.
	job, err := e.Claim(ctx, tenant, "charge")
	check(err)
	approve := i.Waits[0]
	if approve.Step != "Approve" || approve.Deadline == nil {
		t.Fatal(i.Waits)
	}
	time.Sleep(1100 * time.Millisecond)
	check(e.Tick(ctx))
	i, err = e.Get(ctx, tenant, i.ID)
	check(err)
	steps := []string{}
	for _, w := range i.Waits {
		steps = append(steps, w.Step)
		if w.Deadline != nil {
			t.Fatal("deadline kept on", w.Step)
		}
	}
	slices.Sort(steps)
	// Both tasks still wait; the reminder job is new. Nudge ran straight to its end.
	if !slices.Equal(steps, []string{"Approve", "Charge", "Remind"}) || !slices.Contains(i.Path, "Nudged") || i.Status == "completed" {
		t.Fatal(steps, i.Path, i.Status)
	}
	var deadlines int
	check(e.db.QueryRow(ctx, "SELECT count(*) FROM orvex_waits WHERE tenant=$1 AND id=$2 AND deadline IS NOT NULL", tenant, i.ID).Scan(&deadlines))
	if deadlines != 0 {
		t.Fatal("timer fires twice")
	}
	remind, err := e.Claim(ctx, tenant, "notify")
	check(err)
	if remind.Variables["amount"] != int64(5) {
		t.Fatal(remind.Variables)
	}
	// The original lease and revisions still work.
	_, err = e.Heartbeat(ctx, tenant, i.ID, Command{Step: "Charge", Revision: job.Revision, Lease: job.Lease})
	check(err)
	_, err = e.Complete(ctx, tenant, i.ID, Command{Step: "Charge", Revision: job.Revision, Lease: job.Lease, Output: map[string]any{"receipt": "r"}})
	check(err)
	_, err = e.Complete(ctx, tenant, i.ID, Command{Step: "Approve", Revision: approve.Revision, Output: map[string]any{"ok": true}})
	check(err)
	i, err = e.Get(ctx, tenant, i.ID)
	check(err)
	if i.Status == "completed" || len(i.Waits) != 1 {
		t.Fatal("finished before the reminder", i.Status, i.Waits)
	}
	i, err = e.Complete(ctx, tenant, i.ID, Command{Step: "Remind", Revision: remind.Revision, Lease: remind.Lease})
	check(err)
	if i.Status != "completed" || i.Variables["receipt"] != "r" || i.Variables["ok"] != true {
		t.Fatal(i.Status, i.Variables)
	}
	if _, err := e.Replay(ctx, tenant, i.ID); err != nil {
		t.Fatal(err)
	}
}
