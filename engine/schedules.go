package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/schedule"
)

// Schedule is when a process with a timer start event starts next. One
// version is scheduled at a time: the one released to production, or the
// newest while the process has no production release.
type Schedule struct {
	Process string
	Version int64
	// Spec is a cron expression, a cycle or a date, as in the model.
	Spec string
	// Next is empty once a schedule has nothing left to fire. Remaining
	// counts the firings left, -1 without an end.
	Next      *time.Time `json:",omitempty"`
	Remaining int
	// Last is when it last started an instance, Failure why the latest
	// firing did not.
	Last    *time.Time `json:",omitempty"`
	Failure string     `json:",omitempty"`
}

const activeVersion = `SELECT version FROM (
 (SELECT version,0 AS rank FROM orvex_releases WHERE tenant=$1 AND process=$2 AND environment='production' ORDER BY revision DESC LIMIT 1)
 UNION ALL (SELECT version,1 FROM orvex_definitions WHERE tenant=$1 AND process=$2 ORDER BY version DESC LIMIT 1)) v ORDER BY rank LIMIT 1`

// reschedule follows a deployment or a release. A schedule that did not
// change keeps its place; a new one begins now.
func (e *Engine) reschedule(ctx context.Context, tx pgx.Tx, t, process string) error {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,2))", t+"/"+process); err != nil {
		return err
	}
	var version int64
	if err := tx.QueryRow(ctx, activeVersion, t, process).Scan(&version); err != nil {
		return err
	}
	var d Definition
	if err := tx.QueryRow(ctx, "SELECT definition FROM orvex_definitions WHERE tenant=$1 AND version=$2", t, version).Scan(&d); err != nil {
		return err
	}
	p, err := e.programs.get(d)
	if err != nil {
		return err
	}
	text := p.Plan().Steps[0].Schedule
	if text == "" {
		_, err := tx.Exec(ctx, "DELETE FROM orvex_schedules WHERE tenant=$1 AND process=$2", t, process)
		return err
	}
	spec, err := schedule.Parse(text)
	if err != nil {
		return err
	}
	var now time.Time
	if err := tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&now); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO orvex_schedules(tenant,process,version,spec,next,remaining) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(tenant,process) DO UPDATE SET version=excluded.version, spec=excluded.spec,
 next=CASE WHEN orvex_schedules.spec=excluded.spec THEN orvex_schedules.next ELSE excluded.next END,
 remaining=CASE WHEN orvex_schedules.spec=excluded.spec THEN orvex_schedules.remaining ELSE excluded.remaining END,
 failure=''`, t, process, version, text, nullTime(spec.First(now)), spec.Count)
	return err
}

// Schedules lists the scheduled processes of a tenant.
func (e *Engine) Schedules(ctx context.Context, t string) ([]Schedule, error) {
	rows, err := e.db.Query(ctx, "SELECT process,version,spec,next,remaining,last,failure FROM orvex_schedules WHERE tenant=$1 ORDER BY process", t)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Schedule])
}

// startScheduled starts the processes that are due. Firings missed while
// the engine was down start one instance, not one each.
func (e *Engine) startScheduled(ctx context.Context) error {
	rows, err := e.db.Query(ctx, "SELECT tenant,process,version,spec,next,remaining,clock_timestamp() FROM orvex_schedules WHERE next<=clock_timestamp() AND tenant"+unlocked+" ORDER BY next LIMIT 100")
	if err != nil {
		return err
	}
	type due struct {
		Tenant, Process string
		Version         int64
		Spec            string
		Next            time.Time
		Remaining       int
		Now             time.Time
	}
	batch, err := pgx.CollectRows(rows, pgx.RowToStructByPos[due])
	if err != nil {
		return err
	}
	var failures error
	for _, s := range batch {
		at := s.Next.UTC().Format(time.RFC3339)
		// Named by process and time, so a second engine, or this one after
		// a crash, starts nothing twice.
		_, err := e.start(WithActor(ctx, ""), s.Tenant, StartRequest{Deployment: Deployment{Process: s.Process, Version: s.Version}, BusinessKey: s.Process + "@" + at}, "schedule/"+s.Process+"/"+at, "")
		failure := ""
		if errors.Is(err, ErrConflict) {
			err = nil
		}
		if err != nil {
			failure = truncate(err.Error(), 1000)
			if errors.Is(err, ErrLimit) || errors.Is(err, ErrLocked) || !deterministic(ctx, err) {
				// This passes with time: keep the firing.
				failures = errors.Join(failures, fmt.Errorf("%s/%s schedule: %w", s.Tenant, s.Process, err))
				_, err = e.db.Exec(ctx, "UPDATE orvex_schedules SET failure=$3 WHERE tenant=$1 AND process=$2", s.Tenant, s.Process, failure)
				failures = errors.Join(failures, err)
				continue
			}
		}
		spec, err := schedule.Parse(s.Spec)
		if err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		next := spec.Next(s.Next, s.Now)
		if s.Remaining > 0 {
			if s.Remaining--; s.Remaining == 0 {
				next = time.Time{}
			}
		}
		_, err = e.db.Exec(ctx, `UPDATE orvex_schedules SET next=$4,remaining=$5,failure=$6,last=CASE WHEN $6='' THEN $3 ELSE last END
 WHERE tenant=$1 AND process=$2 AND next=$3 AND spec=$7`, s.Tenant, s.Process, s.Next, nullTime(next), s.Remaining, failure, s.Spec)
		failures = errors.Join(failures, err)
	}
	return failures
}
