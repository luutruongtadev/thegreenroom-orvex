package engine

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

const replayBefore = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Order}
spec:
  start: Review
  steps:
    Review:
      type: choice
      routes:
        - {when: "amount > 10000000", next: Manager}
        - {next: Auto}
    Manager: {type: human, next: Done}
    Auto: {type: end}
    Done: {type: end}`

func TestProductionReplay(t *testing.T) {
	t.Setenv("ORVEX_CAPTURE_OUTPUT", "1")
	e := testRuntime(t)
	ctx := context.Background()
	tenant := uuid.NewString()
	types := map[string]string{"amount": "int"}
	d := Definition{Format: ".yaml", Source: replayBefore, Types: types}
	dep, err := e.Deploy(ctx, tenant, d)
	if err != nil {
		t.Fatal(err)
	}
	for _, amount := range []int64{5_000_000, 20_000_000, 60_000_000} {
		i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: uuid.NewString(), Variables: map[string]any{"amount": amount}})
		if err != nil {
			t.Fatal(err)
		}
		if i.Status != "completed" {
			if _, err = e.Complete(ctx, tenant, i.ID, Command{Revision: i.Revision, Step: "Manager", Output: map[string]any{}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	r, err := e.ProductionReplay(ctx, tenant, ReplayQuery{Process: dep.Process})
	if err != nil || len(r.Suite.Cases) != 3 || len(r.Skipped) != 0 {
		t.Fatal(r, err)
	}
	run := func(after string) verify.Report {
		t.Helper()
		rep, _ := verify.Compare(ctx, verify.Request{
			Before: verify.Source{Format: d.Format, Source: d.Source},
			After:  verify.Source{Format: d.Format, Source: after},
			Suite:  r.Suite,
		})
		return rep
	}
	if rep := run(replayBefore); rep.Status != verify.Pass || rep.Changed != 0 {
		t.Fatalf("unchanged workflow must reproduce production: %+v", rep)
	}
	// Raising the approval threshold sends the 20M run past the manager.
	changed := run(`apiVersion: orvex/v1
kind: Workflow
metadata: {id: Order}
spec:
  start: Review
  steps:
    Review:
      type: choice
      routes:
        - {when: "amount > 50000000", next: Manager}
        - {next: Auto}
    Manager: {type: human, next: Done}
    Auto: {type: end}
    Done: {type: end}`)
	failed := 0
	for _, c := range changed.Cases {
		if len(c.After.Missing) > 0 {
			failed++
		}
	}
	if changed.Status != verify.Fail || failed != 1 {
		t.Fatalf("expected exactly the 20M run to deviate: %+v", changed)
	}
}

func TestProductionNeedsApprovedVerify(t *testing.T) {
	t.Setenv("ORVEX_REQUIRE_VERIFY", "1")
	e := testRuntime(t)
	tenant := uuid.NewString()
	author := WithActor(context.Background(), "author")
	reviewer := WithActor(context.Background(), "reviewer")
	types := map[string]string{"amount": "int"}
	v2src := `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Order}
spec:
  start: Review
  steps:
    Review:
      type: choice
      routes:
        - {when: "amount > 50000000", next: Manager}
        - {next: Auto}
    Manager: {type: human, next: Done}
    Auto: {type: end}
    Done: {type: end}`
	deploy := func(src string) int64 {
		d, err := e.Deploy(author, tenant, Definition{Format: ".yaml", Source: src, Types: types})
		if err != nil {
			t.Fatal(err)
		}
		return d.Version
	}
	v1, v2 := deploy(replayBefore), deploy(v2src)
	pub := func(env string, v int64, rollback bool) error {
		rev := int64(0)
		rs, err := e.Releases(author, tenant, "Order")
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rs {
			if r.Environment == env {
				rev = max(rev, r.Revision)
			}
		}
		_, err = e.Publish(author, tenant, env, ReleaseRequest{Process: "Order", Version: v, ExpectedRevision: rev, Rollback: rollback, Reason: "test"})
		return err
	}
	approve := func(before, after string) {
		t.Helper()
		req := verify.Request{
			Before: verify.Source{Format: ".yaml", Source: before},
			After:  verify.Source{Format: ".yaml", Source: after},
			Suite:  verify.Suite{Types: types, Cases: []verify.Case{{ID: "c", Variables: map[string]any{"amount": 1}}}},
		}
		id, err := e.SaveVerification(author, tenant, "", VerificationInput{Name: "gate", Request: req})
		if err != nil {
			t.Fatal(err)
		}
		yes := true
		if _, err = e.ReviewVerification(reviewer, tenant, id, VerificationReview{Approved: &yes, Reason: "ok"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, env := range []string{"dev", "staging"} {
		if err := pub(env, v1, false); err != nil {
			t.Fatal(env, err)
		}
	}
	if err := pub("production", v1, false); !errors.Is(err, ErrConflict) {
		t.Fatal("first production release needs an approved run", err)
	}
	approve(replayBefore, replayBefore)
	if err := pub("production", v1, false); err != nil {
		t.Fatal(err)
	}
	for _, env := range []string{"dev", "staging"} {
		if err := pub(env, v2, false); err != nil {
			t.Fatal(env, err)
		}
	}
	approve(v2src, v2src) // compares v2 with itself, not with production
	if err := pub("production", v2, false); !errors.Is(err, ErrConflict) {
		t.Fatal("a run against the wrong baseline must not count", err)
	}
	approve(replayBefore, v2src)
	if err := pub("production", v2, false); err != nil {
		t.Fatal(err)
	}
	if err := pub("production", v1, true); err != nil {
		t.Fatal("rollback is exempt", err)
	}
}
