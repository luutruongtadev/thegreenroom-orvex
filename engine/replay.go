package engine

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

const (
	defaultReplayLimit = 100
	maxReplayLimit     = 500
)

// ReplayQuery selects the completed instances to turn into regression cases.
// Version 0 means the newest version that has a completed instance.
type ReplayQuery struct {
	Process string
	Version int64
	Since   time.Time
	Limit   int
}

// ProductionReplayResult is a Verify suite built from real runs. Each case carries its own
// mocks and expects the path, decisions, final variables and duration that
// production produced, so verifying a candidate as After reports every
// recorded run it would have handled differently.
type ProductionReplayResult struct {
	Version int64
	Suite   verify.Suite
	// Skipped lists instances left out and why, such as worker output that
	// was not captured.
	Skipped []string
}

// ProductionReplay builds the suite from history. It needs ORVEX_CAPTURE_OUTPUT to
// have been enabled when the instances ran, and exposes the same sensitive
// values as Fixture, so only operators may call it.
func (e *Engine) ProductionReplay(ctx context.Context, t string, q ReplayQuery) (ProductionReplayResult, error) {
	var out ProductionReplayResult
	if q.Process == "" {
		return out, fmt.Errorf("process required")
	}
	if q.Limit <= 0 {
		q.Limit = defaultReplayLimit
	}
	q.Limit = min(q.Limit, maxReplayLimit)
	version := q.Version
	if version == 0 {
		err := e.db.QueryRow(ctx, `SELECT coalesce(max(version),0) FROM orvex_instances
 WHERE tenant=$1 AND process=$2 AND status='completed' AND ($3::timestamptz IS NULL OR (snapshot->>'At')::timestamptz>=$3)`,
			t, q.Process, nullTime(q.Since)).Scan(&version)
		if err != nil {
			return out, err
		}
	}
	if version == 0 {
		return out, pgx.ErrNoRows
	}
	d, err := e.Definition(ctx, t, version)
	if err != nil {
		return out, err
	}
	rows, err := e.db.Query(ctx, `SELECT id FROM orvex_instances
 WHERE tenant=$1 AND process=$2 AND version=$3 AND status='completed' AND ($4::timestamptz IS NULL OR (snapshot->>'At')::timestamptz>=$4)
 ORDER BY id LIMIT $5`, t, q.Process, version, nullTime(q.Since), q.Limit)
	if err != nil {
		return out, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return out, err
	}
	out.Version = version
	out.Suite = verify.Suite{Types: d.Types, FailOnMappingChange: true}
	for _, id := range ids {
		c, reason, err := e.replayCase(ctx, t, id)
		if err != nil {
			return out, err
		}
		if reason != "" {
			out.Skipped = append(out.Skipped, id+": "+reason)
			continue
		}
		out.Suite.Cases = append(out.Suite.Cases, c)
	}
	if len(out.Suite.Cases) == 0 {
		return out, fmt.Errorf("%w: no replayable instances, %d skipped", ErrConflict, len(out.Skipped))
	}
	return out, nil
}

func (e *Engine) replayCase(ctx context.Context, t, id string) (verify.Case, string, error) {
	f, err := e.Fixture(ctx, t, id)
	if err != nil {
		return verify.Case{}, "", err
	}
	if len(f.Missing) > 0 {
		return verify.Case{}, fmt.Sprintf("worker output not captured for %v", f.Missing), nil
	}
	if len(f.Suite.Cases) != 1 {
		return verify.Case{}, "", fmt.Errorf("%s: unexpected fixture", id)
	}
	h, err := e.History(ctx, t, id)
	if err != nil {
		return verify.Case{}, "", err
	}
	first, last := h[0], h[len(h)-1]
	seconds := int64(last.At.Sub(first.At) / time.Second)
	c := f.Suite.Cases[0]
	c.Mocks = f.Suite.Mocks
	c.Reason = "recorded production run"
	c.Expect = &verify.Expected{Path: last.Path, Decisions: last.Decisions, Variables: last.Variables, Seconds: &seconds}
	return c, "", nil
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}
