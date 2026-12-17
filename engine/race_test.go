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

const race = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Race}
spec:
  variables: {orderId: string, paid: int}
  start: Wait
  steps:
    Wait: {type: event, next: [Paid, Expired]}
    Paid:
      type: message
      message: payment-received
      correlation: "= orderId"
      results: {amount: int}
      outputs: {paid: amount}
      next: Merge
    Expired: {type: timer, seconds: 1, next: Cancelled}
    Cancelled: {type: human, next: Merge}
    Merge: {type: choice, next: Done}
    Done: {type: end}
`

func TestEventGateway(t *testing.T) {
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
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: race})
	check(err)
	waits := func(id string) []string {
		t.Helper()
		rows, err := e.db.Query(ctx, "SELECT step FROM orvex_waits WHERE tenant=$1 AND id=$2 ORDER BY step", tenant, id)
		check(err)
		defer rows.Close()
		var steps []string
		for rows.Next() {
			var s string
			check(rows.Scan(&s))
			steps = append(steps, s)
		}
		return steps
	}
	start := func(key string) Instance {
		i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: key, Variables: map[string]any{"orderId": key}})
		check(err)
		return i
	}

	// Both events wait at once.
	paid := start("O-1")
	if got := waits(paid.ID); !slices.Equal(got, []string{"Expired", "Paid"}) || len(paid.Waits) != 2 || paid.Waits[0].Race != "Wait" {
		t.Fatal(got, paid.Waits)
	}
	// The message wins and the timer is dropped.
	i, err := e.Correlate(ctx, tenant, Message{Name: "payment-received", CorrelationKey: "O-1", Variables: map[string]any{"amount": int64(10)}})
	check(err)
	if i.Status != "completed" || i.Variables["paid"] != int64(10) || slices.Contains(i.Path, "Expired") || !slices.Contains(i.Decisions, "Wait.next[0]") {
		t.Fatal(i.Status, i.Variables, i.Path, i.Decisions)
	}
	if got := waits(paid.ID); len(got) != 0 {
		t.Fatal("losing timer kept", got)
	}

	// The timer wins; the message then finds nothing to resume.
	late := start("O-2")
	time.Sleep(1100 * time.Millisecond)
	check(e.Tick(ctx))
	i, err = e.Get(ctx, tenant, late.ID)
	check(err)
	if len(i.Waits) != 1 || i.Waits[0].Step != "Cancelled" || i.Waits[0].Race != "" || !slices.Contains(i.Decisions, "Wait.next[1]") {
		t.Fatal(i.Waits, i.Decisions)
	}
	if got := waits(late.ID); !slices.Equal(got, []string{"Cancelled"}) {
		t.Fatal("losing message kept", got)
	}
	if _, err := e.Correlate(ctx, tenant, Message{Name: "payment-received", CorrelationKey: "O-2", Variables: map[string]any{"amount": int64(1)}}); !errors.Is(err, ErrNoSubscription) {
		t.Fatal(err)
	}

	// A buffered message wins as soon as the race starts.
	_, err = e.PublishMessage(ctx, tenant, Message{Name: "payment-received", CorrelationKey: "O-3", Variables: map[string]any{"amount": int64(3)}, TimeToLive: 60})
	check(err)
	i = start("O-3")
	if i.Status != "completed" || i.Variables["paid"] != int64(3) {
		t.Fatal(i.Status, i.Waits)
	}
	for _, id := range []string{paid.ID, late.ID, i.ID} {
		if _, err := e.Replay(ctx, tenant, id); err != nil {
			t.Fatal("replay", id, err)
		}
	}
}
