package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

func TestDurable(t *testing.T) {
	db := os.Getenv("ORVEX_TEST_DB")
	if db == "" {
		t.Skip("set ORVEX_TEST_DB to a disposable PostgreSQL database")
	}
	ctx := context.Background()
	tenant := fmt.Sprint(time.Now().UnixNano())
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	e, err := Open(ctx, db)
	check(err)
	defer func() {
		if e != nil {
			e.Close()
		}
	}()
	b, err := os.ReadFile("../examples/verify/before.yaml")
	check(err)
	d := Definition{Format: ".yaml", Source: string(b), Types: map[string]string{"amount": "int"}}
	dep, err := e.Deploy(ctx, tenant, d)
	check(err)
	req := StartRequest{dep, "order", map[string]any{"amount": int64(25000000)}}
	i, err := e.Start(ctx, tenant, req)
	check(err)
	if i.Status != "human" {
		t.Fatal(i)
	}
	if _, err = e.Start(ctx, tenant, req); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, err = e.Get(ctx, tenant+"x", i.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal(err)
	}
	timer := d
	timer.Source = strings.Replace(d.Source, "type: human, next: Merge", "type: timer, seconds: 1, next: Merge", 1)
	v2, err := e.Deploy(ctx, tenant, timer)
	check(err)
	e.Close()
	e, err = Open(ctx, db)
	check(err)
	ch := make(chan error, 2)
	for range 2 {
		go func() { _, err := e.Complete(ctx, tenant, i.ID, Command{Revision: i.Revision}); ch <- err }()
	}
	first, second := <-ch, <-ch
	if first == nil {
		first, second = second, first
	}
	if !errors.Is(first, ErrConflict) || second != nil {
		t.Fatal(first, second)
	}
	ok, err := e.WorkOne(ctx, tenant, "pay", func(context.Context, Instance) (map[string]any, error) { return nil, nil })
	check(err)
	if !ok {
		t.Fatal("job missing")
	}
	h, err := e.History(ctx, tenant, i.ID)
	check(err)
	if len(h) != 3 || h[2].Status != "completed" || h[2].Version != dep.Version {
		t.Fatal(h)
	}
	src := verify.Source{Format: d.Format, Source: d.Source}
	r, err := verify.Compare(ctx, verify.Request{Before: src, After: src, Suite: verify.Suite{Types: d.Types, Mocks: map[string]verify.Mock{"pay": {}}, Cases: []verify.Case{{ID: "order", Variables: req.Variables}}}})
	check(err)
	if !slices.Equal(r.Cases[0].After.Path, h[2].Path) {
		t.Fatal(h)
	}
	req.Deployment = v2
	req.BusinessKey = "timer"
	wait, err := e.Start(ctx, tenant, req)
	check(err)
	if wait.Status != "timer" {
		t.Fatal(wait)
	}
	if _, err = e.Complete(ctx, tenant, wait.ID, Command{Revision: 1}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	e.Close()
	time.Sleep(time.Until(*wait.Due) + 50*time.Millisecond)
	e, err = Open(ctx, db)
	check(err)
	check(e.Tick(ctx))
	resumed, err := e.Get(ctx, tenant, wait.ID)
	check(err)
	if resumed.Status != "job" || resumed.Revision != 2 {
		t.Fatal(resumed)
	}
	cancelled, err := e.Cancel(ctx, tenant, wait.ID, 2)
	check(err)
	if cancelled.Status != "cancelled" {
		t.Fatal(cancelled)
	}
}
