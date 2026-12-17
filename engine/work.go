package engine

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"time"

	"github.com/jackc/pgx/v5"
)

// Tick resumes a bounded batch of overdue timers, including those missed during downtime.
func (e *Engine) Tick(ctx context.Context) error {
	rows, err := e.db.Query(ctx, `SELECT tenant,id,revision,CASE WHEN status='job' THEN 'expire' ELSE 'wake' END AS action FROM orvex_instances WHERE tenant IN (SELECT id FROM orvex_tenants WHERE NOT locked) AND ((status IN ('timer','retry') AND due<=now()) OR (status='job' AND expires<=now())) ORDER BY coalesce(due,expires) LIMIT 100`)
	if err != nil {
		return err
	}
	type timer struct {
		Tenant, ID string
		Revision   int64
		Action     string
	}
	batch, err := pgx.CollectRows(rows, pgx.RowToStructByPos[timer])
	if err != nil {
		return err
	}
	var failures error
	for _, t := range batch {
		_, err := e.change(ctx, t.Tenant, Instance{ID: t.ID}, t.Action, Command{Revision: t.Revision})
		if err != nil && !errors.Is(err, ErrConflict) {
			failures = errors.Join(failures, err)
		}
	}
	return failures
}

func (e *Engine) Pending(ctx context.Context, tenant, status, worker string) ([]Instance, error) {
	rows, err := e.db.Query(ctx, `SELECT snapshot FROM orvex_instances WHERE tenant=$1 AND ($3='' OR worker=$3) AND
 (status=$2 OR $2='all' OR ($2='jobs' AND status IN ('job','retry')) OR
 ($2='active' AND status NOT IN ('completed','cancelled')))
 ORDER BY snapshot->>'At' DESC NULLS LAST,id LIMIT 100`, tenant, status, worker)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Instance, error) { return read(r) })
}

type Claim struct {
	Instance
	Lease   string
	Expires time.Time
}

func (e *Engine) Claim(ctx context.Context, tenant, worker string) (Claim, error) {
	var j Claim
	err := pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		if err := gate(ctx, tx, tenant, "claim"); err != nil {
			return err
		}
		var err error
		j.Instance, err = read(tx.QueryRow(ctx, `SELECT snapshot FROM orvex_instances WHERE tenant=$1 AND worker=$2 AND status='job' AND lease IS NULL ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED`, tenant, worker))
		if err != nil {
			return err
		}
		j.Lease = uuid.NewString()
		return renew(ctx, tx, tenant, &j, "claim")
	})
	return j, err
}

func renew(ctx context.Context, tx pgx.Tx, t string, j *Claim, action string) error {
	err := tx.QueryRow(ctx, `UPDATE orvex_instances SET lease=$4,expires=clock_timestamp()+interval '30 seconds'
 WHERE tenant=$1 AND id=$2 AND revision=$3 AND status='job' AND
 (($5='claim' AND lease IS NULL) OR (lease=$4 AND expires>clock_timestamp())) RETURNING expires`, t, j.ID, j.Revision, j.Lease, action).Scan(&j.Expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO orvex_lease_audit(tenant,id,revision,action,expires) VALUES($1,$2,$3,$4,$5)", t, j.ID, j.Revision, action, j.Expires)
	return err
}
func (e *Engine) Heartbeat(ctx context.Context, t, id string, c Command) (time.Time, error) {
	j := Claim{Instance: Instance{ID: id, Revision: c.Revision}, Lease: c.Lease}
	err := pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		if err := gate(ctx, tx, t, "heartbeat"); err != nil {
			return err
		}
		return renew(ctx, tx, t, &j, "heartbeat")
	})
	return j.Expires, err
}
func (e *Engine) Fail(ctx context.Context, t, id string, c Command) (Instance, error) {
	return e.change(ctx, t, Instance{ID: id}, "fail", c)
}
func (e *Engine) Resolve(ctx context.Context, t, id string, c Command) (Instance, error) {
	return e.change(ctx, t, Instance{ID: id}, "resolve", c)
}

// WorkOne renews the claim while the handler runs. Deduplicate effects by tenant, ID and Step.
func (e *Engine) WorkOne(ctx context.Context, t, worker string, handler func(context.Context, Instance) (map[string]any, error)) (bool, error) {
	j, err := e.Claim(ctx, t, worker)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	c := Command{Revision: j.Revision, Lease: j.Lease}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	go func(cmd Command) {
		defer close(done)
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-child.Done():
				return
			case <-ticker.C:
				if _, err := e.Heartbeat(child, t, j.ID, cmd); err != nil {
					cancel()
					return
				}
			}
		}
	}(c)
	out, err := handler(child, j.Instance)
	cancel()
	<-done
	if err != nil {
		c.Reason = err.Error()
		_, fail := e.Fail(ctx, t, j.ID, c)
		return true, errors.Join(err, fail)
	}
	c.Output = out
	_, err = e.Complete(ctx, t, j.ID, c)
	return true, err
}
