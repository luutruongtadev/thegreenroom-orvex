package engine

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
)

const charge = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Charge}
spec:
  variables: {amount: int, receipt: string}
  start: Pay
  steps:
    Pay:
      type: job
      worker: pay
      retries: 2
      inputs: {amount: amount}
      results: {receipt: string}
      next: Done
    Done: {type: end}
`

func TestActivate(t *testing.T) {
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
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: charge})
	check(err)
	for _, bad := range []struct {
		worker      string
		max         int
		wait, lease time.Duration
	}{{"", 1, 0, 0}, {"pay", 0, 0, 0}, {"pay", MaxActivate + 1, 0, 0}, {"pay", 1, MaxWait + time.Second, 0},
		{"pay", 1, 0, time.Second}, {"pay", 1, 0, MaxLease + time.Second}, {"pay", 1, 0, 1500 * time.Millisecond}} {
		if _, err := e.Activate(ctx, tenant, bad.worker, bad.max, bad.wait, bad.lease); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	jobs, err := e.Activate(ctx, tenant, "pay", 5, 0, 0)
	check(err)
	if len(jobs) != 0 {
		t.Fatal("jobs before start", jobs)
	}
	for _, key := range []string{"A", "B", "C"} {
		_, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: key, Variables: map[string]any{"amount": int64(7)}})
		check(err)
	}
	jobs, err = e.Activate(ctx, tenant, "pay", 2, 0, 0)
	check(err)
	if len(jobs) != 2 || jobs[0].Lease == jobs[1].Lease || jobs[0].Variables["amount"] != int64(7) {
		t.Fatal(jobs)
	}
	if d := time.Until(jobs[0].Expires); d < 25*time.Second || d > 31*time.Second {
		t.Fatal("default lease", d)
	}
	more, err := e.Activate(ctx, tenant, "pay", 5, time.Second, 10*time.Minute)
	check(err)
	if len(more) != 1 {
		t.Fatal("expected the last job", more)
	}
	// A longer lease applies to the claim and to its heartbeats.
	if d := time.Until(more[0].Expires); d < 9*time.Minute {
		t.Fatal("custom lease", d)
	}
	renewed, err := e.Heartbeat(ctx, tenant, more[0].ID, Command{Step: more[0].Step, Revision: more[0].Revision, Lease: more[0].Lease})
	check(err)
	if time.Until(renewed) < 9*time.Minute {
		t.Fatal("heartbeat used the default lease", time.Until(renewed))
	}
	// An empty long poll waits the full duration, then returns nothing.
	began := time.Now()
	none, err := e.Activate(ctx, tenant, "pay", 1, 1500*time.Millisecond, 0)
	check(err)
	if len(none) != 0 || time.Since(began) < 1400*time.Millisecond {
		t.Fatal("long poll returned early", none, time.Since(began))
	}
	// A start in this process wakes the waiting poll before the 1s fallback.
	got := make(chan []Claim, 1)
	go func() {
		j, err := e.Activate(ctx, tenant, "pay", 1, 20*time.Second, 0)
		if err != nil {
			t.Error(err)
		}
		got <- j
	}()
	time.Sleep(300 * time.Millisecond)
	began = time.Now()
	_, err = e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "D", Variables: map[string]any{"amount": int64(9)}})
	check(err)
	select {
	case j := <-got:
		if len(j) != 1 || j[0].BusinessKey != "D" {
			t.Fatal(j)
		}
		if time.Since(began) > 900*time.Millisecond {
			t.Fatal("woken by polling, not by the transition", time.Since(began))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("long poll did not wake")
	}
	// A cancelled caller gets an empty result.
	cancelled, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	none, err = e.Activate(cancelled, tenant, "pay", 1, 10*time.Second, 0)
	if err != nil || len(none) != 0 {
		t.Fatal(none, err)
	}
	// Leases from a batch complete independently.
	_, err = e.Complete(ctx, tenant, jobs[0].ID, Command{Step: jobs[0].Step, Revision: jobs[0].Revision, Lease: jobs[0].Lease, Output: map[string]any{"receipt": "r-1"}})
	check(err)
	_, err = e.Complete(ctx, tenant, jobs[1].ID, Command{Step: jobs[1].Step, Revision: jobs[1].Revision, Lease: jobs[0].Lease, Output: map[string]any{"receipt": "r-2"}})
	if err == nil {
		t.Fatal("completed with another job's lease")
	}
}
