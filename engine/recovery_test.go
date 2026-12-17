package engine

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestRecovery(t *testing.T) {
	url := os.Getenv("ORVEX_TEST_DB")
	if url == "" {
		t.Skip("set ORVEX_TEST_DB")
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	e, err := Open(ctx, url)
	check(err)
	defer e.Close()
	tenant := uuid.NewString()
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: `apiVersion: orvex/v1
kind: Workflow
metadata: {id: test}
spec:
  start: Pay
  steps:
    Pay: {type: job, worker: pay, retries: 2, next: Done}
    Done: {type: end}`})
	check(err)
	i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "1"})
	check(err)
	j, err := e.Claim(ctx, tenant, "pay")
	check(err)
	if _, err = e.Claim(ctx, tenant, "pay"); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal(err)
	}
	// The payment succeeds before the first worker dies without acknowledging.
	ledger := map[string]bool{}
	charge := func(job Instance) { ledger[tenant+"/"+job.ID+"/"+job.Step] = true }
	charge(j.Instance)
	old := Command{Revision: i.Revision, Lease: j.Lease}
	_, err = e.Heartbeat(ctx, tenant, i.ID, old)
	check(err)
	_, err = e.db.Exec(ctx, "UPDATE orvex_instances SET expires=now()-interval '1 second' WHERE tenant=$1", tenant)
	check(err)
	if _, err = e.Complete(ctx, tenant, i.ID, old); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	check(e.Tick(ctx))
	retry, err := e.Get(ctx, tenant, i.ID)
	check(err)
	if retry.Status != "retry" || retry.Due.Sub(retry.At) != time.Second {
		t.Fatal(retry)
	}
	time.Sleep(time.Until(*retry.Due) + 50*time.Millisecond)
	check(e.Tick(ctx))
	second, err := e.Claim(ctx, tenant, "pay")
	check(err)
	if second.Lease == old.Lease {
		t.Fatal("reused lease")
	}
	old.Revision = second.Revision
	if _, err = e.Complete(ctx, tenant, i.ID, old); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	incident, err := e.Fail(ctx, tenant, i.ID, Command{Revision: second.Revision, Lease: second.Lease, Reason: "offline"})
	check(err)
	if incident.Status != "incident" {
		t.Fatal(incident)
	}
	_, err = e.Resolve(ctx, tenant, i.ID, Command{Revision: incident.Revision})
	check(err)
	worked, err := e.WorkOne(ctx, tenant, "pay", func(_ context.Context, job Instance) (map[string]any, error) { charge(job); return nil, nil })
	check(err)
	if len(ledger) != 1 {
		t.Fatal(ledger)
	}
	if !worked {
		t.Fatal("no redelivery")
	}
	n, err := e.Replay(ctx, tenant, i.ID)
	check(err)
	if n != 2 {
		t.Fatal(n)
	}
	events, err := e.Events(ctx, tenant)
	check(err)
	if len(events) != 6 || events[5].Status != "completed" {
		t.Fatal(events)
	}
	for range 2 {
		_, err = e.Ack(ctx, tenant, events[0].EventID)
		check(err)
	}
	events, err = e.Events(ctx, tenant)
	check(err)
	if len(events) != 5 {
		t.Fatal(events)
	}
}
