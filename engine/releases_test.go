package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"
)

const reviewFixture = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Review}
spec:
  start: Check
  steps:
    Check: {type: human, next: Done}
    Done: {type: end}`

func TestReleaseLifecycle(t *testing.T) {
	db := os.Getenv("ORVEX_TEST_DB")
	if db == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	ctx := WithActor(context.Background(), "publisher")
	tenant := fmt.Sprint(time.Now().UnixNano())
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	e, err := Open(ctx, db)
	must(err)
	defer e.Close()
	must(e.Ready(ctx))
	deploy := func() int64 {
		d, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: reviewFixture})
		must(err)
		return d.Version
	}
	a, b := deploy(), deploy()
	pub := func(env string, v, rev int64, rollback bool) (Release, error) {
		return e.Publish(ctx, tenant, env, ReleaseRequest{Process: "Review", Version: v, ExpectedRevision: rev, Rollback: rollback, Reason: "pilot"})
	}
	if _, err := pub("production", a, 0, false); !errors.Is(err, ErrConflict) {
		t.Fatal("skipped staging", err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { _, err := pub("dev", a, 0, false); results <- err }()
	}
	x, y := <-results, <-results
	if x != nil {
		x, y = y, x
	}
	if x != nil || !errors.Is(y, ErrConflict) {
		t.Fatal(x, y)
	}
	rows, err := e.Releases(ctx, tenant, "Review")
	must(err)
	if len(rows) != 1 || rows[0].Actor != "publisher" {
		t.Fatal(rows)
	}
	stage, err := pub("staging", a, 0, false)
	must(err)
	prod, err := pub("production", a, 0, false)
	must(err)
	_, err = pub("dev", b, rows[0].Revision, false)
	must(err)
	_, err = pub("staging", b, stage.Revision, false)
	must(err)
	latest, err := pub("production", b, prod.Revision, false)
	must(err)
	start := func(key string) Instance {
		i, err := e.StartReleased(ctx, tenant, "production", ReleaseStart{Process: "Review", BusinessKey: key})
		must(err)
		return i
	}
	old := start("old")
	if _, err := pub("production", a, prod.Revision, true); !errors.Is(err, ErrConflict) {
		t.Fatal("stale rollback", err)
	}
	_, err = pub("production", a, latest.Revision, true)
	must(err)
	pinned, err := e.Get(ctx, tenant, old.ID)
	must(err)
	if pinned.Version != b || start("new").Version != a {
		t.Fatal("wrong version after rollback")
	}
	other, err := e.Releases(ctx, tenant+"other", "Review")
	must(err)
	if len(other) != 0 {
		t.Fatal("tenant leak")
	}
}

func BenchmarkReviewCompile(b *testing.B) {
	d := Definition{Format: ".yaml", Source: reviewFixture}
	b.ReportAllocs()
	for range b.N {
		if _, err := d.Check(); err != nil {
			b.Fatal(err)
		}
	}
}
