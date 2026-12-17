package engine

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/google/uuid"
)

const pooled = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Expense}
spec:
  variables: {ok: bool}
  start: Approve
  steps:
    Approve:
      type: human
      candidateGroups: [finance]
      candidateUsers: [carol]
      form: {ok: bool}
      next: Done
    Done: {type: end}
`

func TestCandidateClaimAndReassign(t *testing.T) {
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
	conflict := func(err error) {
		t.Helper()
		if !errors.Is(err, ErrConflict) {
			t.Fatal("expected conflict, got", err)
		}
	}
	e, err := Open(ctx, db)
	check(err)
	defer e.Close()
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: pooled})
	check(err)
	i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "E1"})
	check(err)
	as := func(subject string, groups ...string) context.Context {
		return WithGroups(WithActor(ctx, subject), groups, false)
	}
	alice, bob, carol, dave := as("alice", "finance"), as("bob", "finance"), as("carol"), as("dave", "sales")
	visible := func(c context.Context) int {
		t.Helper()
		tasks, err := e.Pending(c, tenant, "human", "")
		check(err)
		return len(tasks)
	}
	if visible(alice) != 1 || visible(carol) != 1 || visible(dave) != 0 {
		t.Fatal("candidate filter")
	}
	_, err = e.Diagram(dave, tenant, i.ID, true)
	conflict(err)
	cmd := Command{Step: "Approve", Revision: i.Revision, Output: map[string]any{"ok": true}}
	_, err = e.Complete(dave, tenant, i.ID, cmd)
	conflict(err)
	_, err = e.ClaimTask(dave, tenant, i.ID, cmd)
	conflict(err)

	i, err = e.ClaimTask(alice, tenant, i.ID, cmd)
	check(err)
	if i.Assignee != "alice" || !i.Claimed || i.Actor != "alice" || i.Action != "claim" {
		t.Fatal(i)
	}
	// The stale revision and a second claim are both rejected.
	_, err = e.ClaimTask(bob, tenant, i.ID, Command{Step: "Approve", Revision: i.Revision})
	conflict(err)
	_, err = e.Complete(bob, tenant, i.ID, cmd)
	conflict(err)
	if visible(bob) != 0 || visible(alice) != 1 {
		t.Fatal("claimed task still offered to the pool")
	}
	cmd.Revision = i.Revision
	_, err = e.ReleaseTask(bob, tenant, i.ID, cmd)
	conflict(err)
	_, err = e.AssignTask(bob, tenant, i.ID, Command{Step: "Approve", Revision: i.Revision, Assignee: "bob"})
	conflict(err)

	// The owner delegates, then the new owner returns it to the pool.
	i, err = e.AssignTask(alice, tenant, i.ID, Command{Step: "Approve", Revision: i.Revision, Assignee: "erin"})
	check(err)
	if i.Assignee != "erin" || visible(alice) != 0 {
		t.Fatal(i)
	}
	i, err = e.ReleaseTask(as("erin"), tenant, i.ID, Command{Step: "Approve", Revision: i.Revision})
	check(err)
	if i.Assignee != "" || i.Claimed || visible(bob) != 1 {
		t.Fatal(i)
	}

	// A supervisor reassigns without being a candidate.
	i, err = e.AssignTask(WithSupervisor(dave), tenant, i.ID, Command{Step: "Approve", Revision: i.Revision, Assignee: "carol"})
	check(err)
	_, err = e.AssignTask(WithSupervisor(dave), tenant, i.ID, Command{Step: "Approve", Revision: i.Revision, Assignee: " "})
	if err == nil || errors.Is(err, ErrConflict) {
		t.Fatal("blank assignee accepted", err)
	}
	done, err := e.Complete(carol, tenant, i.ID, Command{Step: "Approve", Revision: i.Revision, Output: map[string]any{"ok": true}})
	check(err)
	if done.Status != "completed" || done.Assignee != "" || done.CandidateGroups != nil {
		t.Fatal(done)
	}
	history, err := e.History(ctx, tenant, i.ID)
	check(err)
	var actions []string
	for _, h := range history {
		actions = append(actions, h.Action+":"+h.Actor)
	}
	want := []string{"start:", "claim:alice", "assign:alice", "unclaim:erin", "assign:dave", "complete:carol"}
	if len(actions) != len(want) {
		t.Fatal(actions)
	}
	for k := range want {
		if actions[k] != want[k] {
			t.Fatal(actions)
		}
	}
}

func TestStaticAssigneeCannotBeReleased(t *testing.T) {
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
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Fixed}
spec:
  start: Sign
  steps:
    Sign: {type: human, assignee: alice, next: Done}
    Done: {type: end}
`})
	if err != nil {
		t.Fatal(err)
	}
	i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "F"})
	if err != nil {
		t.Fatal(err)
	}
	alice := WithActor(ctx, "alice")
	if _, err = e.ReleaseTask(alice, tenant, i.ID, Command{Step: "Sign", Revision: i.Revision}); !errors.Is(err, ErrConflict) {
		t.Fatal("released a fixed assignment", err)
	}
	if _, err = e.ClaimTask(WithActor(ctx, "bob"), tenant, i.ID, Command{Step: "Sign", Revision: i.Revision}); !errors.Is(err, ErrConflict) {
		t.Fatal("claimed another owner's task", err)
	}
	if _, err = e.AssignTask(alice, tenant, i.ID, Command{Step: "Sign", Revision: i.Revision, Assignee: "bob"}); err != nil {
		t.Fatal(err)
	}
}
