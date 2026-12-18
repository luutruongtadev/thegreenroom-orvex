package engine

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// rework loops back: Review sends the work to Fix, and Fix returns to Code
// for another round. Code has two incoming flows and so does Done.
const rework = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Rework}
spec:
  variables: {ok: bool, skip: bool}
  start: Check
  steps:
    Check:
      type: choice
      routes:
        - {when: "skip", next: Done}
        - {next: Code}
    Code:
      type: job
      worker: code
      actions:
        - {tool: deploy, decision: allow}
      next: Review
    Review:
      type: human
      form: {ok: bool}
      next: Decide
    Decide:
      type: choice
      routes:
        - {when: "ok", next: Done}
        - {next: Fix}
    Fix: {type: human, next: Code}
    Done: {type: end}
`

func TestLoopBack(t *testing.T) {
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
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: rework})
	check(err)
	i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: uuid.NewString(), Variables: map[string]any{"skip": false}})
	check(err)

	code := func(visit int) {
		t.Helper()
		job, err := e.Claim(ctx, tenant, "code")
		check(err)
		if job.Step != "Code" || job.Visit() != visit {
			t.Fatal(job.Step, job.Visit())
		}
		cmd := Command{Step: job.Step, Revision: job.Revision, Lease: job.Lease}
		// The same key on a later visit is a new action, not the old one.
		a, err := e.RequestAction(ctx, tenant, job.ID, cmd, ActionRequest{Key: "call-1", Tool: "deploy"})
		check(err)
		want := "call-1"
		if visit > 1 {
			want = "call-1@2"
		}
		if a.Key != want || !a.Permitted() {
			t.Fatal(a)
		}
		_, err = e.Complete(ctx, tenant, job.ID, cmd)
		check(err)
	}
	human := func(step string, out map[string]any) {
		t.Helper()
		cur, err := e.Get(ctx, tenant, i.ID)
		check(err)
		if cur.Step != step || cur.Status != "human" {
			t.Fatal(cur.Step, cur.Status)
		}
		_, err = e.Complete(ctx, tenant, i.ID, Command{Step: step, Revision: cur.Revision, Output: out})
		check(err)
	}
	code(1)
	human("Review", map[string]any{"ok": false})
	human("Fix", nil)
	code(2)
	human("Review", map[string]any{"ok": true})
	done, err := e.Get(ctx, tenant, i.ID)
	check(err)
	want := []string{"Start", "Check", "Code", "Review", "Decide", "Fix", "Code", "Review", "Decide", "Done"}
	if done.Status != "completed" || !slices.Equal(done.Path[len(done.Path)-len(want)+1:], want[1:]) {
		t.Fatal(done.Status, done.Path)
	}

	if _, err := e.Diagram(ctx, tenant, i.ID, false); err != nil {
		t.Fatal(err)
	}

	// The other incoming flow of Done.
	skip, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: uuid.NewString(), Variables: map[string]any{"skip": true}})
	check(err)
	if skip.Status != "completed" {
		t.Fatal(skip.Status, skip.Path)
	}
}

func TestLoopNeedsAWait(t *testing.T) {
	db := os.Getenv("ORVEX_TEST_DB")
	if db == "" {
		t.Skip("ORVEX_TEST_DB required")
	}
	ctx := context.Background()
	tenant := uuid.NewString()
	e, err := Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	spin := strings.Replace(rework, "Fix: {type: human, next: Code}", "Fix: {type: choice, next: Check}", 1)
	spin = strings.Replace(spin, `- {when: "skip", next: Done}`, `- {when: "skip", next: Fix}`, 1)
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: spin})
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: uuid.NewString(), Variables: map[string]any{"skip": true}})
	if err == nil || !strings.Contains(err.Error(), "without waiting") {
		t.Fatal(err)
	}

	// Branches of a parallel gateway meet at a task only through a join.
	fork := `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Twice}
spec:
  start: Fork
  steps:
    Fork: {type: parallel, next: [A, B]}
    A: {type: choice, next: Work}
    B: {type: choice, next: Work}
    Work: {type: human, next: Done}
    Done: {type: end}
`
	if _, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: fork}); err == nil || !strings.Contains(err.Error(), "parallel join") {
		t.Fatal(err)
	}
}
