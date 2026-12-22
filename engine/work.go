package engine

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

// Tick resumes a bounded batch of overdue timers, including those missed during downtime.
func (e *Engine) Tick(ctx context.Context) error {
	// Boundary deadlines win over lease expiry and retries of the same wait.
	rows, err := e.db.Query(ctx, `SELECT tenant,id,step,revision,CASE WHEN deadline<=now() THEN 'timeout' WHEN status='job' THEN 'expire' ELSE 'wake' END AS action FROM orvex_waits WHERE tenant IN (SELECT id FROM orvex_tenants WHERE NOT locked) AND NOT halted AND ((status IN ('timer','retry') AND due<=now()) OR (status='job' AND expires<=now()) OR deadline<=now()) ORDER BY least(deadline,due,expires) LIMIT 100`)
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
		if err == nil || errors.Is(err, ErrConflict) {
			continue
		}
		// A timer whose transition fails for a reason a retry will not
		// fix, such as a bad expression, would fail every tick and fill
		// the batch. It halts as an incident of that instance instead.
		if deterministic(ctx, err) {
			_, herr := e.change(ctx, t.Tenant, Instance{ID: t.ID}, "halt", Command{Revision: t.Revision, Step: t.Step, Reason: t.Action + ": " + err.Error()})
			if herr == nil || errors.Is(herr, ErrConflict) {
				continue
			}
		}
		failures = errors.Join(failures, fmt.Errorf("%s/%s %s: %w", t.Tenant, t.ID, t.Step, err))
	}
	// Parked jobs whose action was decided but not yet released.
	if err := e.unparkDecided(ctx); err != nil {
		failures = errors.Join(failures, err)
	}
	// Buffered messages normally reach a wait when it is created. This
	// catches the ones published while the wait was being committed.
	if err := e.deliverAll(ctx, ""); err != nil {
		failures = errors.Join(failures, err)
	}
	if err := e.spread(ctx, ""); err != nil {
		failures = errors.Join(failures, err)
	}
	if err := e.startScheduled(ctx); err != nil {
		failures = errors.Join(failures, err)
	}
	// Called instances whose start, return or cancellation was cut short.
	if err := e.settleAll(ctx); err != nil {
		failures = errors.Join(failures, err)
	}
	if _, err := e.db.Exec(ctx, "DELETE FROM orvex_messages WHERE expires<=now()"); err != nil {
		failures = errors.Join(failures, err)
	}
	if _, err := e.db.Exec(ctx, "DELETE FROM orvex_signals WHERE failure<>'' AND sent<now()-interval '30 days'"); err != nil {
		failures = errors.Join(failures, err)
	}
	return failures
}

// deterministic reports whether a failed transition would fail the same
// way again: not a database, network or cancellation error.
func deterministic(ctx context.Context, err error) bool {
	var pe *pgconn.PgError
	var ne net.Error
	return ctx.Err() == nil && !errors.As(err, &pe) && !errors.As(err, &ne) && !pgconn.Timeout(err) &&
		!errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) && !pgconn.SafeToRetry(err)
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
	seconds int
}

// Lease bounds for claims. Heartbeats renew a claim by its own duration.
const (
	DefaultLease = 30 * time.Second
	MinLease     = 5 * time.Second
	MaxLease     = time.Hour
)

// Claim leases the oldest job for worker for DefaultLease.
func (e *Engine) Claim(ctx context.Context, tenant, worker string) (Claim, error) {
	return e.claim(ctx, tenant, worker, DefaultLease)
}

func (e *Engine) claim(ctx context.Context, tenant, worker string, lease time.Duration) (Claim, error) {
	return e.claimMatching(ctx, tenant, worker, lease, "", "")
}

// ClaimStep restricts a session claim to one wait. Parallel jobs for the same
// worker in another run must never be taken by mistake.
func (e *Engine) ClaimStep(ctx context.Context, tenant, id, step, worker string) (Claim, error) {
	if id == "" || step == "" || worker == "" {
		return Claim{}, ErrConflict
	}
	return e.claimMatching(ctx, tenant, worker, DefaultLease, id, step)
}

func (e *Engine) claimMatching(ctx context.Context, tenant, worker string, lease time.Duration, id, step string) (Claim, error) {
	var j Claim
	err := pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		if err := gate(ctx, tx, tenant, "claim"); err != nil {
			return err
		}
		var err error
		j.Instance, err = readTask(tx.QueryRow(ctx, `SELECT w.step,i.snapshot FROM orvex_waits w JOIN orvex_instances i USING(tenant,id) WHERE w.tenant=$1 AND w.worker=$2 AND w.status='job' AND w.lease IS NULL AND ($3='' OR w.id=$3) AND ($4='' OR w.step=$4) ORDER BY w.id,w.step LIMIT 1 FOR UPDATE OF w SKIP LOCKED`, tenant, worker, id, step))
		if err != nil {
			return err
		}
		j.Lease = uuid.NewString()
		j.seconds = int(lease / time.Second)
		return renew(ctx, tx, tenant, &j, "claim")
	})
	return j, err
}

func renew(ctx context.Context, tx pgx.Tx, t string, j *Claim, action string) error {
	// A claim sets the lease duration; heartbeats renew by the same amount.
	err := tx.QueryRow(ctx, `UPDATE orvex_waits SET lease=$4,
 lease_seconds=CASE WHEN $5='claim' THEN $7 ELSE lease_seconds END,
 expires=clock_timestamp()+make_interval(secs=>CASE WHEN $5='claim' THEN $7 ELSE lease_seconds END)
 WHERE tenant=$1 AND id=$2 AND revision=$3 AND status='job' AND ($6='' OR step=$6) AND
 (($5='claim' AND lease IS NULL) OR (lease=$4 AND expires>clock_timestamp())) RETURNING expires`, t, j.ID, j.Revision, j.Lease, action, j.Step, j.seconds).Scan(&j.Expires)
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
// With TimeToLive, a message that no instance waits for yet is buffered
// until a matching wait appears or the time runs out.
type Message struct {
	Name, CorrelationKey string
	Variables            map[string]any
	// TimeToLive in seconds, at most 30 days. Zero means no buffering.
	TimeToLive int64
	// MessageID rejects a second publish while the first is buffered.
	MessageID string
}

// Publication says whether a message resumed an instance or was buffered.
type Publication struct {
	Instance
	Buffered bool
	Expires  *time.Time `json:",omitempty"`
}

// Buffered describes a message waiting in the buffer, without its variables.
type Buffered struct {
	Seq                                      int64
	Name, CorrelationKey, MessageID, Failure string
	Published, Expires                       time.Time
}

const (
	MaxTimeToLive = 30 * 24 * 3600
	MaxBuffered   = 10000
)

// ErrNoSubscription means no instance waits for the message and key and the
// message has no time to live, so it was not buffered.
var ErrNoSubscription = errors.New("no instance waits for this message")

// ErrDuplicateMessage means a message with the same ID is still buffered.
var ErrDuplicateMessage = errors.New("message ID already buffered")

// Correlate resumes the oldest wait for the message name and key. The
// variables must match the results declared on the message step. It never
// buffers; use Publish with TimeToLive for that.
func (e *Engine) Correlate(ctx context.Context, tenant string, m Message) (Instance, error) {
	m.TimeToLive = 0
	p, err := e.PublishMessage(ctx, tenant, m)
	return p.Instance, err
}

// PublishMessage correlates the message, or buffers it when nothing waits and it
// has a time to live.
func (e *Engine) PublishMessage(ctx context.Context, tenant string, m Message) (Publication, error) {
	if m.Name == "" || m.CorrelationKey == "" {
		return Publication{}, fmt.Errorf("name and correlationKey required")
	}
	if m.TimeToLive < 0 || m.TimeToLive > MaxTimeToLive {
		return Publication{}, fmt.Errorf("timeToLive must be between 0 and %d seconds", MaxTimeToLive)
	}
	if len(m.MessageID) > 256 {
		return Publication{}, fmt.Errorf("messageId longer than 256 characters")
	}
	if m.MessageID != "" {
		var exists bool
		if err := e.db.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM orvex_messages WHERE tenant=$1 AND message_id=$2 AND expires>now())", tenant, m.MessageID).Scan(&exists); err != nil {
			return Publication{}, err
		}
		if exists {
			return Publication{}, ErrDuplicateMessage
		}
	}
	for attempt := 0; attempt < 3; attempt++ {
		var id, step string
		var revision int64
		err := e.db.QueryRow(ctx, `SELECT w.id,w.step,w.revision FROM orvex_waits w JOIN orvex_instances i USING(tenant,id)
 WHERE w.tenant=$1 AND w.status='message' AND w.worker=$2 AND w.correlation=$3 ORDER BY i.snapshot->>'At',w.id,w.step LIMIT 1`, tenant, m.Name, m.CorrelationKey).Scan(&id, &step, &revision)
		if errors.Is(err, pgx.ErrNoRows) {
			if m.TimeToLive == 0 {
				return Publication{}, ErrNoSubscription
			}
			return e.buffer(ctx, tenant, m)
		}
		if err != nil {
			return Publication{}, err
		}
		i, err := e.change(ctx, tenant, Instance{ID: id}, "correlate", Command{Step: step, Revision: revision, Output: m.Variables})
		// Another publisher may win the same wait; try the next match.
		if errors.Is(err, ErrConflict) {
			continue
		}
		return Publication{Instance: i}, err
	}
	return Publication{}, ErrConflict
}

func (e *Engine) buffer(ctx context.Context, tenant string, m Message) (Publication, error) {
	vars, err := verify.Normalize(map[string]any(m.Variables))
	if err != nil {
		return Publication{}, err
	}
	if vars == nil {
		vars = map[string]any{}
	}
	var expires time.Time
	err = pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		if err := gate(ctx, tx, tenant, "publish"); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM orvex_messages WHERE tenant=$1 AND expires>now()", tenant).Scan(&n); err != nil {
			return err
		}
		if n >= MaxBuffered {
			return ErrLimit
		}
		err := tx.QueryRow(ctx, `INSERT INTO orvex_messages(tenant,name,correlation,message_id,variables,expires)
 VALUES($1,$2,$3,$4,$5,now()+make_interval(secs=>$6)) RETURNING expires`, tenant, m.Name, m.CorrelationKey, m.MessageID, vars, m.TimeToLive).Scan(&expires)
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23505" {
			return ErrDuplicateMessage
		}
		return err
	})
	if err != nil {
		return Publication{}, err
	}
	// An instance may have reached the wait since the lookup above.
	e.signal()
	e.deliverAll(ctx, tenant)
	return Publication{Buffered: true, Expires: &expires}, nil
}

// Messages lists buffered messages that have not expired, oldest first.
func (e *Engine) Messages(ctx context.Context, tenant string) ([]Buffered, error) {
	rows, err := e.db.Query(ctx, `SELECT seq,name,correlation,message_id,failure,published,expires FROM orvex_messages
 WHERE tenant=$1 AND expires>now() ORDER BY seq LIMIT 100`, tenant)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Buffered])
}

// deliver hands buffered messages to the message waits of one instance and
// returns its latest state. A payload the wait rejects is set aside with
// its error, so it is not retried; it stays listed until it expires.
func (e *Engine) deliver(ctx context.Context, tenant string, i Instance) Instance {
	for attempt := 0; attempt < 8; attempt++ {
		var step string
		var revision, seq int64
		err := e.db.QueryRow(ctx, `SELECT w.step,w.revision,m.seq FROM orvex_waits w
 JOIN LATERAL (SELECT seq FROM orvex_messages m WHERE m.tenant=w.tenant AND m.name=w.worker AND m.correlation=w.correlation
  AND m.failure='' AND m.expires>now() ORDER BY seq LIMIT 1) m ON true
 WHERE w.tenant=$1 AND w.id=$2 AND w.status='message' ORDER BY w.step LIMIT 1`, tenant, i.ID).Scan(&step, &revision, &seq)
		if err != nil {
			return i
		}
		next, err := e.change(ctx, tenant, Instance{ID: i.ID}, "correlate", Command{Step: step, Revision: revision, Buffered: seq})
		switch {
		case err == nil:
			i = next
		case errors.Is(err, ErrConflict), errors.Is(err, ErrLocked), ctx.Err() != nil:
			return i
		default:
			e.db.Exec(ctx, "UPDATE orvex_messages SET failure=$3 WHERE tenant=$1 AND seq=$2", tenant, seq, truncate(err.Error(), 1000))
		}
	}
	return i
}

// deliverAll matches buffered messages to waits of a tenant, or of every
// unlocked tenant when tenant is empty. Tick calls it as a fallback.
func (e *Engine) deliverAll(ctx context.Context, tenant string) error {
	rows, err := e.db.Query(ctx, `SELECT DISTINCT w.tenant,w.id FROM orvex_waits w JOIN orvex_messages m
 ON m.tenant=w.tenant AND m.name=w.worker AND m.correlation=w.correlation AND m.failure='' AND m.expires>now()
 WHERE w.status='message' AND ($1='' OR w.tenant=$1) AND w.tenant IN (SELECT id FROM orvex_tenants WHERE NOT locked) LIMIT 100`, tenant)
	if err != nil {
		return err
	}
	type match struct{ Tenant, ID string }
	batch, err := pgx.CollectRows(rows, pgx.RowToStructByPos[match])
	if err != nil {
		return err
	}
	for _, m := range batch {
		e.deliver(ctx, m.Tenant, Instance{ID: m.ID})
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func (e *Engine) unparkDecided(ctx context.Context) error {
	rows, err := e.db.Query(ctx, `SELECT w.tenant,w.id,w.step,w.revision FROM orvex_waits w JOIN orvex_instances i USING(tenant,id)
 CROSS JOIN LATERAL jsonb_array_elements(CASE jsonb_typeof(i.snapshot->'Waits') WHEN 'array' THEN i.snapshot->'Waits' ELSE '[]' END) s
 WHERE w.status='retry' AND s->>'Step'=w.step AND s->>'Parked'<>'' AND w.tenant IN (SELECT id FROM orvex_tenants WHERE NOT locked)
 AND EXISTS(SELECT 1 FROM orvex_actions a WHERE a.tenant=w.tenant AND a.id=w.id AND a.step=w.step AND a.key=s->>'Parked' AND a.status<>'pending') LIMIT 100`)
	if err != nil {
		return err
	}
	type parked struct {
		Tenant, ID, Step string
		Revision         int64
	}
	batch, err := pgx.CollectRows(rows, pgx.RowToStructByPos[parked])
	if err != nil {
		return err
	}
	var failures error
	for _, p := range batch {
		failures = errors.Join(failures, e.unpark(ctx, p.Tenant, p.ID, p.Step, p.Revision))
	}
	return failures
}
