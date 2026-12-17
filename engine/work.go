package engine

import (
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"time"

	"github.com/jackc/pgx/v5"
)

// Tick resumes a bounded batch of overdue timers, including those missed during downtime.
func (e *Engine) Tick(ctx context.Context) error {
	// Boundary deadlines win over lease expiry and retries of the same wait.
	rows, err := e.db.Query(ctx, `SELECT tenant,id,step,revision,CASE WHEN deadline<=now() THEN 'timeout' WHEN status='job' THEN 'expire' ELSE 'wake' END AS action FROM orvex_waits WHERE tenant IN (SELECT id FROM orvex_tenants WHERE NOT locked) AND ((status IN ('timer','retry') AND due<=now()) OR (status='job' AND expires<=now()) OR deadline<=now()) ORDER BY least(deadline,due,expires) LIMIT 100`)
	if err != nil {
		return err
	}
	type timer struct {
		Tenant, ID, Step string
		Revision         int64
		Action           string
	}
	batch, err := pgx.CollectRows(rows, pgx.RowToStructByPos[timer])
	if err != nil {
		return err
	}
	var failures error
	for _, t := range batch {
		_, err := e.change(ctx, t.Tenant, Instance{ID: t.ID}, t.Action, Command{Revision: t.Revision, Step: t.Step})
		if err != nil && !errors.Is(err, ErrConflict) {
			failures = errors.Join(failures, err)
		}
	}
	return failures
}

func (e *Engine) Pending(ctx context.Context, tenant, status, worker string) ([]Instance, error) {
	if status == "active" || status == "all" || status == "cancelled" || status == "completed" {
		rows, err := e.db.Query(ctx, `SELECT snapshot FROM orvex_instances WHERE tenant=$1 AND ($2='all' OR status=$2 OR ($2='active' AND status NOT IN ('completed','cancelled'))) AND ($3='' OR worker=$3) ORDER BY snapshot->>'At' DESC LIMIT 100`, tenant, status, worker)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Instance, error) { return read(r) })
	}
	actor, _ := ctx.Value(actorKey{}).(string)
	g, _ := ctx.Value(groupsKey{}).(membership)
	// Mirrors eligible: owners, then candidates, then open tasks.
	rows, err := e.db.Query(ctx, `SELECT w.step,i.snapshot FROM orvex_waits w JOIN orvex_instances i USING(tenant,id)
 WHERE w.tenant=$1 AND ($3='' OR w.worker=$3) AND (w.status=$2 OR ($2='jobs' AND w.status IN ('job','retry')))
 AND (w.assignee=$4 AND $4<>'' OR w.assignee='' AND (cardinality(w.candidate_groups)+cardinality(w.candidate_users)=0
  OR $6 OR $4<>'' AND $4=ANY(w.candidate_users) OR w.candidate_groups && $5::text[]))
 ORDER BY i.snapshot->>'At' DESC,w.id,w.step LIMIT 100`, tenant, status, worker, actor, names(g.names), g.all)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Instance, error) { return readTask(r) })
}
func readTask(row pgx.Row) (Instance, error) {
	var step string
	var raw []byte
	if err := row.Scan(&step, &raw); err != nil {
		return Instance{}, err
	}
	i, err := decodeInstance(raw)
	if err != nil {
		return Instance{}, err
	}
	return i.taskView(step)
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
		j.Instance, err = readTask(tx.QueryRow(ctx, `SELECT w.step,i.snapshot FROM orvex_waits w JOIN orvex_instances i USING(tenant,id) WHERE w.tenant=$1 AND w.worker=$2 AND w.status='job' AND w.lease IS NULL ORDER BY w.id,w.step LIMIT 1 FOR UPDATE OF w SKIP LOCKED`, tenant, worker))
		if err != nil {
			return err
		}
		j.Lease = uuid.NewString()
		return renew(ctx, tx, tenant, &j, "claim")
	})
	return j, err
}

func renew(ctx context.Context, tx pgx.Tx, t string, j *Claim, action string) error {
	err := tx.QueryRow(ctx, `UPDATE orvex_waits SET lease=$4,expires=clock_timestamp()+interval '30 seconds'
 WHERE tenant=$1 AND id=$2 AND revision=$3 AND status='job' AND ($6='' OR step=$6) AND
 (($5='claim' AND lease IS NULL) OR (lease=$4 AND expires>clock_timestamp())) RETURNING expires`, t, j.ID, j.Revision, j.Lease, action, j.Step).Scan(&j.Expires)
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
	j := Claim{Instance: Instance{ID: id, Revision: c.Revision, Step: c.Step}, Lease: c.Lease}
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
	c := Command{Revision: j.Revision, Lease: j.Lease, Step: j.Step}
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

// Message is published by an outside system to resume a waiting instance.
type Message struct {
	Name, CorrelationKey string
	Variables            map[string]any
}

// ErrNoSubscription means no instance waits for the message and key. Orvex
// does not buffer messages, so publishers should retry or record the miss.
var ErrNoSubscription = errors.New("no instance waits for this message")

// Correlate resumes the oldest wait for the message name and key. The
// variables must match the results declared on the message step.
func (e *Engine) Correlate(ctx context.Context, tenant string, m Message) (Instance, error) {
	if m.Name == "" || m.CorrelationKey == "" {
		return Instance{}, fmt.Errorf("name and correlationKey required")
	}
	for attempt := 0; attempt < 3; attempt++ {
		var id, step string
		var revision int64
		err := e.db.QueryRow(ctx, `SELECT w.id,w.step,w.revision FROM orvex_waits w JOIN orvex_instances i USING(tenant,id)
 WHERE w.tenant=$1 AND w.status='message' AND w.worker=$2 AND w.correlation=$3 ORDER BY i.snapshot->>'At',w.id,w.step LIMIT 1`, tenant, m.Name, m.CorrelationKey).Scan(&id, &step, &revision)
		if errors.Is(err, pgx.ErrNoRows) {
			return Instance{}, ErrNoSubscription
		}
		if err != nil {
			return Instance{}, err
		}
		i, err := e.change(ctx, tenant, Instance{ID: id}, "correlate", Command{Step: step, Revision: revision, Output: m.Variables})
		// Another publisher may win the same wait; try the next match.
		if errors.Is(err, ErrConflict) {
			continue
		}
		return i, err
	}
	return Instance{}, ErrConflict
}
