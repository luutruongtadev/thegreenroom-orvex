package engine

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"os"
	"testing"
)

func TestParallelReview(t *testing.T) {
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
	defer func() { e.Close() }()
	src, err := os.ReadFile("../examples/review.yaml")
	check(err)
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: string(src)})
	check(err)
	req := StartRequest{dep, "A", map[string]any{"customer": map[string]any{"id": "c"}, "items": []any{"a"}, "reviewer": "alice"}}
	i, err := e.Start(ctx, tenant, req)
	check(err)
	if len(i.Tokens()) != 2 {
		t.Fatal(i)
	}
	page, err := e.Runs(ctx, tenant, dep.Version, "Loyalty", "job", "", 0)
	check(err)
	if page.Total != 1 || len(page.Items[0].Tokens) != 2 {
		t.Fatal(page)
	}
	a, err := e.Claim(ctx, tenant, "risk")
	check(err)
	b, err := e.Claim(ctx, tenant, "loyalty")
	check(err)
	if a.Variables["customerId"] != "c" || len(a.Variables) != 2 || a.Branches != nil || len(b.Variables) != 1 {
		t.Fatal(a, b)
	}
	complete := func(j Claim, out map[string]any) Command {
		return Command{Step: j.Step, Revision: j.Revision, Lease: j.Lease, Output: out}
	}
	c := complete(b, map[string]any{"tier": "Gold", "discard": true})
	mid, err := e.Complete(ctx, tenant, i.ID, c)
	check(err)
	if len(mid.Waits) != 1 || mid.Arrivals["Join"] != 1 || mid.Variables["discard"] != nil {
		t.Fatal(mid)
	}
	if _, err = e.Complete(ctx, tenant, i.ID, c); !errors.Is(err, ErrConflict) {
		t.Fatal("duplicate accepted", err)
	}
	e.Close()
	e, err = Open(ctx, db)
	check(err)
	cmd := complete(a, map[string]any{"rating": int64(96)})
	_, err = e.Heartbeat(ctx, tenant, i.ID, cmd)
	check(err)
	review, err := e.Complete(ctx, tenant, i.ID, cmd)
	check(err)
	if review.Step != "Review" || len(review.Branches) != 0 || review.Input["level"] != "Gold" || len(review.Input) != 2 {
		t.Fatal(review)
	}
	alice := WithActor(ctx, "alice")
	bob := WithActor(ctx, "bob")
	tasks, err := e.Pending(bob, tenant, "human", "")
	check(err)
	if len(tasks) != 0 {
		t.Fatal(tasks)
	}
	if _, err = e.Diagram(bob, tenant, i.ID, true, "Review"); !errors.Is(err, ErrConflict) {
		t.Fatal("unauthorized diagram", err)
	}
	form := Command{Step: "Review", Revision: review.Revision, Output: map[string]any{"accept": false}}
	if _, err = e.Complete(bob, tenant, i.ID, form); !errors.Is(err, ErrConflict) {
		t.Fatal("unauthorized form", err)
	}
	if _, err = e.Complete(alice, tenant, i.ID, Command{Revision: review.Revision}); err == nil {
		t.Fatal("missing form accepted")
	}
	done, err := e.Complete(alice, tenant, i.ID, form)
	check(err)
	if done.Status != "completed" || done.Variables["approved"] != false || done.Actor != "alice" {
		t.Fatal(done)
	}
	n, err := e.Replay(ctx, tenant, i.ID)
	check(err)
	if n != 4 {
		t.Fatal(n)
	}
	req.BusinessKey = "B"
	i, err = e.Start(ctx, tenant, req)
	check(err)
	a, err = e.Claim(ctx, tenant, "risk")
	check(err)
	b, err = e.Claim(ctx, tenant, "loyalty")
	check(err)
	ch := make(chan error, 2)
	for _, cmd := range []Command{complete(a, map[string]any{"rating": int64(70)}), complete(b, map[string]any{"tier": "Silver"})} {
		go func() { _, err := e.Complete(ctx, tenant, i.ID, cmd); ch <- err }()
	}
	check(<-ch)
	check(<-ch)
	tasks, err = e.Pending(alice, tenant, "human", "")
	check(err)
	if len(tasks) != 1 || tasks[0].Step != "Review" {
		t.Fatal(tasks)
	}
}

func TestUpgradeLegacyLease(t *testing.T) {
	db := os.Getenv("ORVEX_TEST_DB")
	if db == "" {
		t.Skip("ORVEX_TEST_DB required")
	}
	ctx := context.Background()
	tenant := uuid.NewString()
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	e, err := Open(ctx, db)
	check(err)
	defer e.Close()
	source, err := os.ReadFile("../examples/payment.bpmn")
	check(err)
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".bpmn", Source: string(source)})
	check(err)
	// A 5.6 snapshot has no Waits key and carries its lease on the instance.
	_, err = e.db.Exec(ctx, `INSERT INTO orvex_instances(tenant,id,process,version,business_key,revision,status,worker,snapshot,lease,expires)
 VALUES($1,'old','Invoice',$2,'legacy',1,'job','check-invoice',
 jsonb_build_object('ID','old','Version',$2::bigint,'Process','Invoice','BusinessKey','legacy','Variables','{}'::jsonb,'Revision',1,'Step','Check','Worker','check-invoice','Status','job'),
 'held',now()+interval '1 hour')`, tenant, dep.Version)
	check(err)
	// Binaries before the schema digest never recorded one, so the next
	// start migrates. A second start with the same digest skips the DDL.
	_, err = e.db.Exec(ctx, "DELETE FROM orvex_schema_versions")
	check(err)
	for range 2 {
		upgraded, err := Open(ctx, db)
		check(err)
		upgraded.Close()
	}
	cmd := Command{Revision: 1, Lease: "held"}
	_, err = e.Heartbeat(ctx, tenant, "old", cmd)
	check(err)
	i, err := e.Complete(ctx, tenant, "old", cmd)
	check(err)
	if i.Step != "Approve" || len(i.Waits) != 1 || i.Status != "human" {
		t.Fatal(i)
	}
}

func TestTwoApprovers(t *testing.T) {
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
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: `apiVersion: orvex/v1
kind: Workflow
metadata: {id: DualReview}
spec:
  start: Fork
  variables: {legal: bool, finance: bool}
  steps:
    Fork: {type: parallel, next: [Legal, Finance]}
    Legal: {type: human, form: {legal: bool}, assignee: alice, next: Join}
    Finance: {type: human, form: {finance: bool}, assignee: bob, next: Join}
    Join: {type: parallel, next: Done}
    Done: {type: end}`})
	check(err)
	i, err := e.Start(ctx, tenant, StartRequest{dep, "review", nil})
	check(err)
	alice, bob := WithActor(ctx, "alice"), WithActor(ctx, "bob")
	for user, step := range map[context.Context]string{alice: "Legal", bob: "Finance"} {
		tasks, err := e.Pending(user, tenant, "human", "")
		check(err)
		if len(tasks) != 1 || tasks[0].Step != step {
			t.Fatal(tasks)
		}
	}
	if _, err = e.Complete(alice, tenant, i.ID, Command{Revision: 1}); !errors.Is(err, ErrConflict) {
		t.Fatal("ambiguous completion accepted")
	}
	_, err = e.Complete(alice, tenant, i.ID, Command{Revision: 1, Step: "Legal", Output: map[string]any{"legal": true}})
	check(err)
	done, err := e.Complete(bob, tenant, i.ID, Command{Revision: 1, Step: "Finance", Output: map[string]any{"finance": false}})
	check(err)
	if done.Status != "completed" || done.Variables["legal"] != true || done.Variables["finance"] != false {
		t.Fatal(done)
	}
}
