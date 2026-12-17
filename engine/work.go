package engine

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// Tick resumes a bounded batch of overdue timers, including those missed during downtime.
func (e *Engine) Tick(ctx context.Context) error {
	rows, err := e.db.Query(ctx, `SELECT tenant,id,revision FROM orvex_instances WHERE status='timer' AND due<=now() ORDER BY due LIMIT 100`)
	if err != nil {
		return err
	}
	type timer struct {
		Tenant, ID string
		Revision   int64
	}
	batch, err := pgx.CollectRows(rows, pgx.RowToStructByPos[timer])
	if err != nil {
		return err
	}
	var failures error
	for _, t := range batch {
		_, err := e.change(ctx, t.Tenant, Instance{ID: t.ID}, "wake", Command{Revision: t.Revision})
		if err != nil && !errors.Is(err, ErrConflict) {
			failures = errors.Join(failures, err)
		}
	}
	return failures
}

func (e *Engine) Pending(ctx context.Context, tenant, status, worker string) ([]Instance, error) {
	rows, err := e.db.Query(ctx, `SELECT snapshot FROM orvex_instances WHERE tenant=$1 AND status=$2 AND worker=$3 ORDER BY id LIMIT 100`, tenant, status, worker)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Instance, error) { return read(r) })
}

// WorkOne runs a handler outside PostgreSQL transactions. Use one consumer per
// tenant/worker and deduplicate external effects by tenant, instance ID and revision.
func (e *Engine) WorkOne(ctx context.Context, tenant, worker string, handler func(context.Context, Instance) (map[string]any, error)) (bool, error) {
	jobs, err := e.Pending(ctx, tenant, "job", worker)
	if err != nil || len(jobs) == 0 {
		return false, err
	}
	job := jobs[0]
	out, err := handler(ctx, job)
	if err != nil {
		return true, err
	}
	_, err = e.Complete(ctx, tenant, job.ID, Command{Revision: job.Revision, Output: out})
	return true, err
}
