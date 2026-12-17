package engine

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

func testRuntime(t *testing.T) *Engine {
	t.Helper()
	url := os.Getenv("ORVEX_TEST_DB")
	if url == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	e, err := Open(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	return e
}

func TestSandboxAndConcurrentApproval(t *testing.T) {
	t.Setenv("ORVEX_CAPTURE_OUTPUT", "1")
	e := testRuntime(t)
	ctx := context.Background()
	tenant := uuid.NewString()
	d := Definition{Format: ".yaml", Source: reviewFixture, Types: map[string]string{"ok": "bool"}}
	dep, err := e.Deploy(ctx, tenant, d)
	if err != nil {
		t.Fatal(err)
	}
	i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "race"})
	if err != nil {
		t.Fatal(err)
	}
	fork := ForkRequest{Revision: 1, Step: "Check", Output: map[string]any{"ok": false}}
	if _, err = e.Fork(ctx, "foreign", i.ID, fork); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal(err)
	}
	preview, err := e.Fork(ctx, tenant, i.ID, fork)
	if err != nil || preview.Status != "completed" || preview.Variables["ok"] != false {
		t.Fatal(preview, err)
	}
	history, err := e.History(ctx, tenant, i.ID)
	if err != nil || len(history) != 1 {
		t.Fatal(history, err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := e.Complete(ctx, tenant, i.ID, Command{Revision: 1, Step: "Check", Output: map[string]any{"ok": true}})
			results <- err
		}()
	}
	a, b := <-results, <-results
	if a != nil {
		a, b = b, a
	}
	if a != nil || !errors.Is(b, ErrConflict) {
		t.Fatal(a, b)
	}
	f, err := e.Fixture(ctx, tenant, i.ID)
	if err != nil || len(f.Missing) != 0 || f.Suite.Mocks["Check"].Output["ok"] != true {
		t.Fatal(f, err)
	}
	source := verify.Source{Format: d.Format, Source: d.Source}
	report, err := verify.Compare(ctx, verify.Request{Before: source, After: source, Suite: f.Suite})
	if err != nil || report.Cases[0].After.Variables["ok"] != true {
		t.Fatal(report, err)
	}
	m, err := e.Metrics(ctx, tenant)
	if err != nil || m.Completed != 1 || m.Active != 0 || m.Pending != 2 {
		t.Fatal(m, err)
	}
	if _, err = e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "race"}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}

// Start in a separate process, kill it after the commit and re-open from a
// fresh pool. Only this test's own child and leased connection are interrupted.
func TestAbruptRestart(t *testing.T) {
	ctx := context.Background()
	if file := os.Getenv("ORVEX_TEST_CHILD_FILE"); file != "" {
		e := testRuntime(t)
		tenant := os.Getenv("ORVEX_TEST_CHILD_TENANT")
		dep, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: reviewFixture})
		if err != nil {
			t.Fatal(err)
		}
		i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "crash"})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(i.ID), 0600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		return
	}
	if os.Getenv("ORVEX_TEST_DB") == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	file := t.TempDir() + "/ack"
	tenant := uuid.NewString()
	timeout, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(timeout, os.Args[0], "-test.run=^TestAbruptRestart$")
	cmd.Env = append(os.Environ(), "ORVEX_TEST_CHILD_FILE="+file, "ORVEX_TEST_CHILD_TENANT="+tenant)
	cmd.Stderr = os.Stderr
	cmd.Stdout = os.Stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var id []byte
	for len(id) != 32 && timeout.Err() == nil {
		time.Sleep(20 * time.Millisecond)
		id, _ = os.ReadFile(file)
	}
	kill := cmd.Process.Kill()
	if err := cmd.Wait(); kill != nil || err == nil || timeout.Err() != nil {
		t.Fatal(kill, err, timeout.Err())
	}
	e := testRuntime(t)
	conn, err := e.db.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Conn().Close(ctx); err != nil {
		t.Fatal(err)
	}
	conn.Release()
	i, err := e.Get(ctx, tenant, string(id))
	if err != nil || i.Status != "human" {
		t.Fatal(i, err)
	}
	done, err := e.Complete(ctx, tenant, i.ID, Command{Revision: i.Revision})
	if err != nil || done.Status != "completed" {
		t.Fatal(done, err)
	}
	if n, err := e.Replay(ctx, tenant, i.ID); err != nil || n != 2 {
		t.Fatal(n, err)
	}
}

func TestReopenWithInboxReader(t *testing.T) {
	e := testRuntime(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	tx, err := e.db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(ctx, "LOCK TABLE orvex_waits IN ACCESS SHARE MODE"); err != nil {
		t.Fatal(err)
	}
	second, err := Open(ctx, os.Getenv("ORVEX_TEST_DB"))
	if err != nil {
		t.Fatal(err)
	}
	second.Close()
}

func TestWorkerFixtureOptIn(t *testing.T) {
	e := testRuntime(t)
	ctx := context.Background()
	tenant := uuid.NewString()
	const source = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: JobReview}
spec:
  variables: {score: int}
  start: Score
  steps:
    Score:
      type: job
      worker: risk
      results: {rating: int}
      outputs: {score: rating}
      next: Done
    Done: {type: end}`
	d := Definition{Format: ".yaml", Source: source}
	dep, err := e.Deploy(ctx, tenant, d)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"0", "1"} {
		t.Setenv("ORVEX_CAPTURE_OUTPUT", mode)
		i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: mode})
		if err != nil {
			t.Fatal(err)
		}
		j, err := e.Claim(ctx, tenant, "risk")
		if err != nil {
			t.Fatal(err)
		}
		result, err := e.Complete(ctx, tenant, i.ID, Command{Revision: j.Revision, Lease: j.Lease, Step: "Score", Output: map[string]any{"rating": int64(91)}})
		if err != nil || result.Variables["score"] != int64(91) || result.Variables["rating"] != nil {
			t.Fatal(result, err)
		}
		f, err := e.Fixture(ctx, tenant, i.ID)
		if err != nil {
			t.Fatal(err)
		}
		if mode == "0" {
			if len(f.Missing) != 1 || len(f.Suite.Mocks["risk"].Output) != 0 {
				t.Fatal(f)
			}
			continue
		}
		src := verify.Source{Format: d.Format, Source: d.Source}
		report, err := verify.Compare(ctx, verify.Request{Before: src, After: src, Suite: f.Suite})
		if err != nil || len(f.Missing) > 0 || report.Cases[0].After.Variables["score"] != int64(91) {
			t.Fatal(f, report, err)
		}
		preview, err := e.Fork(ctx, tenant, i.ID, ForkRequest{Revision: 1, Step: "Score", Output: map[string]any{"rating": 7}})
		if err != nil || preview.Variables["score"] != int64(7) {
			t.Fatal(preview, err)
		}
		live, err := e.Get(ctx, tenant, i.ID)
		if err != nil || live.Variables["score"] != int64(91) {
			t.Fatal(live, err)
		}
	}
}
