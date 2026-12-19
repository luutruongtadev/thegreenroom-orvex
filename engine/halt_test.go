package engine

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// A timer whose transition cannot succeed halts as an incident of its
// instance; it no longer fails every tick. Resolving puts it back.
func TestTickHaltsATimerThatCannotMove(t *testing.T) {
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
	source := `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Halt}
spec:
  start: Later
  steps:
    Later: {type: timer, seconds: 1, next: Done}
    Done: {type: end}
`
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: source})
	check(err)
	i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "H"})
	check(err)
	// The stored definition no longer compiles, as after a bad manual edit.
	broken := Definition{Format: ".yaml", Source: "not: [a workflow"}
	_, err = e.db.Exec(ctx, "UPDATE orvex_definitions SET definition=$3 WHERE tenant=$1 AND process=$2", tenant, dep.Process, broken)
	check(err)
	time.Sleep(1100 * time.Millisecond)
	check(e.Tick(ctx))
	i, err = e.Get(ctx, tenant, i.ID)
	check(err)
	if i.Status != "incident" || i.Halted != "timer" || !strings.HasPrefix(i.Failure, "wake: ") {
		t.Fatal(i.Status, i.Halted, i.Failure)
	}
	// Halted waits stay out of the next ticks.
	check(e.Tick(ctx))
	if again, _ := e.Get(ctx, tenant, i.ID); again.Revision != i.Revision {
		t.Fatal("halted timer moved", again.Revision, i.Revision)
	}
	// Fixed and resolved, the timer fires.
	_, err = e.db.Exec(ctx, "UPDATE orvex_definitions SET definition=$3 WHERE tenant=$1 AND process=$2", tenant, dep.Process, Definition{Format: ".yaml", Source: source})
	check(err)
	i, err = e.Resolve(ctx, tenant, i.ID, Command{Revision: i.Revision})
	check(err)
	if i.Status != "timer" || i.Halted != "" || i.Failure != "" {
		t.Fatal(i.Status, i.Halted, i.Failure)
	}
	check(e.Tick(ctx))
	i, err = e.Get(ctx, tenant, i.ID)
	check(err)
	if i.Status != "completed" {
		t.Fatal(i.Status, i.Failure)
	}
}
