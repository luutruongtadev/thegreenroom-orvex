package engine

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestMessageBuffer(t *testing.T) {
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
	pay := func(key string, amount any, ttl int64, id string) (Publication, error) {
		return e.PublishMessage(ctx, tenant, Message{Name: "payment-received", CorrelationKey: key, Variables: map[string]any{"amount": amount}, TimeToLive: ttl, MessageID: id})
	}

	// Without a time to live nothing is buffered, as before.
	if _, err := pay("O-1", int64(5), 0, ""); !errors.Is(err, ErrNoSubscription) {
		t.Fatal(err)
	}
	for _, bad := range []int64{-1, MaxTimeToLive + 1} {
		if _, err := pay("O-1", int64(5), bad, ""); err == nil {
			t.Fatal("accepted ttl", bad)
		}
	}
	// The payment arrives before the order starts.
	p, err := pay("O-1", int64(120), 60, "pay-1")
	check(err)
	if !p.Buffered || p.Expires == nil || p.Expires.Before(time.Now().Add(50*time.Second)) {
		t.Fatal(p)
	}
	if _, err := pay("O-1", int64(120), 60, "pay-1"); !errors.Is(err, ErrDuplicateMessage) {
		t.Fatal("duplicate id", err)
	}
	list, err := e.Messages(ctx, tenant)
	check(err)
	if len(list) != 1 || list[0].MessageID != "pay-1" || list[0].CorrelationKey != "O-1" {
		t.Fatal(list)
	}
	i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "B1", Variables: map[string]any{"orderId": "O-1"}})
	check(err)
	// Start returns after the buffered message resumed the instance.
	if len(i.Waits) != 1 || i.Waits[0].Step != "Ship" || i.Variables["paid"] != int64(120) {
		t.Fatal(i.Waits, i.Variables)
	}
	if list, _ = e.Messages(ctx, tenant); len(list) != 0 {
		t.Fatal("message not consumed", list)
	}
	// The ID is free again once the message is consumed.
	if _, err := pay("O-9", int64(1), 60, "pay-1"); err != nil {
		t.Fatal(err)
	}
	history, err := e.History(ctx, tenant, i.ID)
	check(err)
	if history[len(history)-1].Action != "correlate" {
		t.Fatal(history[len(history)-1].Action)
	}
	n, err := e.Replay(ctx, tenant, i.ID)
	check(err)
	if n == 0 {
		t.Fatal("replay verified nothing")
	}

	// A payload with the wrong type is set aside, and the wait stays open.
	_, err = pay("O-2", "lots", 60, "")
	check(err)
	i, err = e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "B2", Variables: map[string]any{"orderId": "O-2"}})
	check(err)
	if len(i.Waits) != 2 {
		t.Fatal("bad payload consumed", i.Waits)
	}
	list, err = e.Messages(ctx, tenant)
	check(err)
	failed := false
	for _, m := range list {
		failed = failed || m.CorrelationKey == "O-2" && m.Failure != ""
	}
	if !failed {
		t.Fatal("failure not recorded", list)
	}
	// A correct message published later still resumes it.
	p, err = pay("O-2", int64(7), 60, "")
	check(err)
	if p.Buffered || p.Instance.Variables["paid"] != int64(7) {
		t.Fatal(p)
	}

	// Tick delivers a message buffered for a wait that already exists,
	// for example one committed while the publisher looked it up.
	i, err = e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "B3", Variables: map[string]any{"orderId": "O-3"}})
	check(err)
	_, err = e.db.Exec(ctx, `INSERT INTO orvex_messages(tenant,name,correlation,variables,expires) VALUES($1,'payment-received','O-3','{"amount":9}',now()+interval '1 minute')`, tenant)
	check(err)
	check(e.Tick(ctx))
	i, err = e.Get(ctx, tenant, i.ID)
	check(err)
	if i.Variables["paid"] != int64(9) {
		t.Fatal("tick did not deliver", i.Variables)
	}

	// Expired messages are never delivered and Tick removes them.
	_, err = e.db.Exec(ctx, `INSERT INTO orvex_messages(tenant,name,correlation,variables,expires) VALUES($1,'payment-received','O-4','{"amount":1}',now()-interval '1 second')`, tenant)
	check(err)
	check(e.Tick(ctx))
	i, err = e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "B4", Variables: map[string]any{"orderId": "O-4"}})
	check(err)
	if len(i.Waits) != 2 {
		t.Fatal("expired message delivered")
	}
	var left int
	check(e.db.QueryRow(ctx, "SELECT count(*) FROM orvex_messages WHERE tenant=$1 AND correlation='O-4'", tenant).Scan(&left))
	if left != 0 {
		t.Fatal("expired message kept")
	}
}
