package engine

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/google/uuid"
)

const payment = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Order}
spec:
  variables: {orderId: string, paid: int}
  start: Fork
  steps:
    Fork: {type: parallel, next: [Paid, Ship]}
    Paid:
      type: message
      message: payment-received
      correlation: "= orderId"
      results: {amount: int}
      outputs: {paid: amount}
      next: Join
    Ship: {type: human, next: Join}
    Join: {type: parallel, next: Done}
    Done: {type: end}
`

func TestMessageCorrelation(t *testing.T) {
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
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: payment})
	check(err)
	a, err := e.Start(ctx, tenant, StartRequest{dep, "A", map[string]any{"orderId": "O-1"}})
	check(err)
	b, err := e.Start(ctx, tenant, StartRequest{dep, "B", map[string]any{"orderId": "O-2"}})
	check(err)
	if _, err = e.Start(ctx, tenant, StartRequest{dep, "C", nil}); err == nil {
		t.Fatal("started without a correlation key")
	}
	if _, err = e.Correlate(ctx, tenant, Message{Name: "payment-received", CorrelationKey: "O-9"}); !errors.Is(err, ErrNoSubscription) {
		t.Fatal(err)
	}
	if _, err = e.Correlate(ctx, tenant, Message{Name: "payment-received", CorrelationKey: "O-2", Variables: map[string]any{"amount": "x"}}); err == nil || errors.Is(err, ErrNoSubscription) {
		t.Fatal("accepted wrong payload type", err)
	}
	got, err := e.Correlate(ctx, tenant, Message{Name: "payment-received", CorrelationKey: "O-2", Variables: map[string]any{"amount": 120}})
	check(err)
	if got.ID != b.ID || got.Action != "correlate" || len(got.Waits) != 1 || got.Waits[0].Step != "Ship" {
		t.Fatal(got)
	}
	// The wait is consumed: a duplicate finds nothing.
	if _, err = e.Correlate(ctx, tenant, Message{Name: "payment-received", CorrelationKey: "O-2"}); !errors.Is(err, ErrNoSubscription) {
		t.Fatal("duplicate correlated", err)
	}
	// A message step cannot be completed as a task.
	if _, err = e.Complete(ctx, tenant, a.ID, Command{Step: "Paid", Revision: a.Revision}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	done, err := e.Complete(ctx, tenant, b.ID, Command{Step: "Ship", Revision: got.Revision})
	check(err)
	if done.Status != "completed" || done.Variables["paid"] != int64(120) {
		t.Fatal(done)
	}
	if n, err := e.Replay(ctx, tenant, b.ID); err != nil || n != 3 {
		t.Fatal("replay", n, err)
	}
}
