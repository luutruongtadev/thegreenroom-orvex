// Package engine executes durable acyclic workflow instances.
package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"

	"os"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

//go:embed schema.sql
var schema string

//go:embed backfill.sql
var backfill string

var ErrConflict = errors.New("stale revision, duplicate business key or invalid transition")

type Engine struct {
	programs programCache
	db       *pgxpool.Pool
	policies map[string]Policy
	// ready is closed after each committed transition to wake long polls.
	mu    sync.Mutex
	ready chan struct{}
}
type Definition struct {
	Format, Source string
	Types          map[string]string
	// Decisions holds the DMN documents deployed with the workflow. They
	// are bound at deploy time, so a version never changes its tables.
	Decisions []string `json:",omitempty"`
	// part limits the program to a repeated subprocess, see of.
	part string
}
type Deployment struct {
	Process string
	Version int64
}
type StartRequest struct {
	Deployment
	BusinessKey string
	Variables   map[string]any
}
type Instance struct {
	Branches          verify.Branches
	Waits             []Wait
	Arrivals          map[string]int
	Handled, Assignee string
	CandidateGroups   []string   `json:",omitempty"`
	CandidateUsers    []string   `json:",omitempty"`
	Claimed           bool       `json:",omitempty"`
	Correlation       string     `json:",omitempty"`
	Deadline          *time.Time `json:",omitempty"`
	Race              string     `json:",omitempty"`
	// Parked is the key of the agent action a released job waits on.
	Parked string `json:",omitempty"`
	// Halted is the status of a wait the engine halted, see Tick.
	Halted string `json:",omitempty"`
	// Fired counts the firings of each non-interrupting scope event, and
	// Spawned numbers the side paths of repeated firings.
	Deferred []string       `json:",omitempty"`
	Fired    map[string]int `json:",omitempty"`
	Spawned  int            `json:",omitempty"`
	// Catching lists the error events of the scopes now open. They wait for
	// nothing, so they have no Wait.
	Catching []string `json:",omitempty"`
	// Repeats holds the progress of each task repeating per item.
	Repeats map[string]*Repeat `json:",omitempty"`
	// Finished marks the transition that ended a repeated task, for replay.
	Finished bool `json:",omitempty"`
	// Raised is the BPMN error this transition threw. On a cancelled
	// instance it is the error that ended it, for its caller to catch.
	Raised *Raised `json:",omitempty"`
	// Thrown is the code a worker or called instance threw in this
	// transition. Raised may move on to the code of an error end event.
	Thrown string `json:",omitempty"`
	// Parent is the call activity that started this instance.
	Parent *Parent `json:",omitempty"`
	// Part names the repeated subprocess this instance runs one item of.
	// Its caller is an instance of the same version.
	Part string `json:",omitempty"`
	// Completed logs the activities that compensation can still undo, in
	// order, and Undoing the compensation under way.
	Completed []string   `json:",omitempty"`
	Undoing   []*Undoing `json:",omitempty"`
	// Sent lists the signals this transition threw.
	Sent []Sent `json:",omitempty"`
	// outside reports whether a caller of the instance catches an error.
	outside func(code string) (bool, error)
	// recorded is the snapshot a replayed transition must reproduce.
	recorded *Instance
	// focused is the wait the current transition acts on. kept names a
	// wait a non-interrupting timer left running.
	focused               Wait
	kept                  string
	Input                 map[string]any
	Form                  map[string]string
	Actor                 string
	Action, Failure       string
	At                    time.Time
	Failures, MaxAttempts int
	Deployment
	ID, BusinessKey, Status, Step, Worker string
	Revision                              int64
	Variables                             map[string]any
	Path, Decisions                       []string
	Due                                   *time.Time
}
type Command struct {
	// Assignee is the new owner for AssignTask.
	Lease, Reason, Step, Assignee string
	Revision                      int64
	// Terminal makes a failure open an incident at once, without retries.
	// Only the engine sets it.
	Terminal bool `json:"-"`
	// ParkKey names the action a parked job waits for. Only the engine sets it.
	ParkKey string `json:"-"`
	// Buffered consumes a buffered message for a correlate transition.
	Buffered int64 `json:"-"`
	// signal consumes a recorded signal for a correlate transition.
	signal int64
	Output map[string]any
	// ErrorCode and ErrorMessage describe the BPMN error of ThrowError.
	ErrorCode    string `json:",omitempty"`
	ErrorMessage string `json:",omitempty"`
}

// Raised is a BPMN error: an expected business outcome the model handles
// with an error event, unlike a technical failure, which is retried.
type Raised struct {
	Code    string
	Message string `json:",omitempty"`
	// Output holds the thrown variables until the caller has read them.
	Output map[string]any `json:",omitempty"`
}

func Open(ctx context.Context, url string) (*Engine, error) {
	if url == "" {
		return nil, fmt.Errorf("DATABASE_URL required")
	}
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	if err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		// Check again under the migration lock. Repeating ALTER ... IF NOT EXISTS
		// still takes AccessExclusive locks and can deadlock with live Inbox reads.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(172916, 1)"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "CREATE TABLE IF NOT EXISTS orvex_schema_versions (digest text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT clock_timestamp())"); err != nil {
			return err
		}
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte(schema)))
		var installed bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM orvex_schema_versions WHERE digest=$1)", digest).Scan(&installed); err != nil {
			return err
		}
		if !installed {
			if _, err := tx.Exec(ctx, schema); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO orvex_schema_versions(digest) VALUES($1)", digest); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, backfill)
		return err
	}); err != nil {
		db.Close()
		return nil, err
	}
	return &Engine{db: db}, nil
}
func (e *Engine) Close() { e.db.Close() }

// actionRules returns the agent action rules of the definition as canonical
// JSON, "{}" when it has none.
func (d Definition) actionRules() (string, error) {
	p, err := d.program()
	if err != nil {
		return "", err
	}
	return p.ActionRules(), nil
}

func (d Definition) program() (verify.Program, error) {
	types := map[string]string{"now": "int"}
	for k, v := range d.Types {
		if k == "now" || !verify.Type(v) {
			return verify.Program{}, fmt.Errorf("invalid declaration %s", k)
		}
		types[k] = v
	}
	p, err := verify.Compile(verify.Source{Format: d.Format, Source: d.Source, Decisions: d.Decisions}, types)
	if err != nil {
		return p, err
	}
	for _, part := range p.All() {
		for _, s := range part.Plan().Steps {
			if s.Kind == "serviceTask" && s.Retries != "" {
				if _, err := strconv.ParseUint(s.Retries, 10, 32); err != nil {
					return p, fmt.Errorf("%s: invalid retry count", s.ID)
				}
			}
			if s.Kind == "serviceTask" && s.Worker == "" {
				return p, fmt.Errorf("%s: missing worker", s.ID)
			}
		}
	}
	return p.Part(d.part)
}

// of limits a definition to the part of it an instance runs.
func (d Definition) of(i Instance) Definition {
	d.part = i.Part
	return d
}
func (e *Engine) Deploy(ctx context.Context, tenant string, d Definition) (Deployment, error) {
	process, err := e.Validate(tenant, d)
	if err != nil {
		return Deployment{}, err
	}
	dep := Deployment{Process: process}
	err = pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO orvex_tenants(id,name) VALUES($1,$1) ON CONFLICT DO NOTHING", tenant); err != nil {
			return err
		}
		if err := gate(ctx, tx, tenant, "deploy"); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "INSERT INTO orvex_definitions(tenant,process,definition) VALUES($1,$2,$3) RETURNING version", tenant, dep.Process, d).Scan(&dep.Version); err != nil {
			return err
		}
		return e.reschedule(ctx, tx, tenant, dep.Process)
	})
	return dep, err
}

// Preserve exact int64 variables when reading JSONB, including values above 2^53.
func read(row pgx.Row) (Instance, error) {
	var i Instance
	var raw []byte
	if err := row.Scan(&raw); err != nil {
		return i, err
	}
	return decodeInstance(raw)
}
func decodeInstance(raw []byte) (Instance, error) {
	var i Instance
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(&i); err != nil {
		return i, err
	}
	restore := func(data map[string]any) error {
		for k, v := range data {
			x, err := verify.Normalize(v)
			if err != nil {
				return err
			}
			data[k] = x
		}
		return nil
	}
	if err := restore(i.Variables); err != nil {
		return i, err
	}
	if err := restore(i.Input); err != nil {
		return i, err
	}
	for _, w := range i.Waits {
		if err := restore(w.Input); err != nil {
			return i, err
		}
	}
	for _, data := range i.Branches {
		if err := restore(data); err != nil {
			return i, err
		}
	}
	for _, r := range i.Repeats {
		for _, list := range [][]any{r.Items, r.Results} {
			for k, v := range list {
				x, err := verify.Normalize(v)
				if err != nil {
					return i, err
				}
				list[k] = x
			}
		}
	}
	if i.Raised != nil {
		if err := restore(i.Raised.Output); err != nil {
			return i, err
		}
	}
	if i.Waits == nil && i.Status != "cancelled" && i.Status != "completed" {
		w := i.wait()
		w.Revision = i.Revision
		w.Input = i.Variables
		i.Waits = []Wait{w}
	}
	return i, nil
}
func (e *Engine) Get(ctx context.Context, tenant, id string) (Instance, error) {
	return read(e.db.QueryRow(ctx, "SELECT snapshot FROM orvex_instances WHERE tenant=$1 AND id=$2", tenant, id))
}
func (e *Engine) History(ctx context.Context, tenant, id string) ([]Instance, error) {
	rows, err := e.db.Query(ctx, "SELECT snapshot FROM orvex_history WHERE tenant=$1 AND id=$2 ORDER BY revision", tenant, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Instance, error) { return read(r) })
}

func (e *Engine) Start(ctx context.Context, tenant string, r StartRequest) (Instance, error) {
	return e.start(ctx, tenant, r, "", "")
}

// StartOnce returns the original instance ID on an identical retried command.
func (e *Engine) StartOnce(ctx context.Context, tenant, requestKey string, r StartRequest) (string, error) {
	if len(requestKey) == 0 || len(requestKey) > 256 || r.Version <= 0 {
		return "", fmt.Errorf("request key and pinned version required")
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	i, err := e.start(ctx, tenant, r, requestKey, fmt.Sprintf("%x", sha256.Sum256(raw)))
	return i.ID, err
}

func (e *Engine) start(ctx context.Context, tenant string, r StartRequest, requestKey, digest string) (Instance, error) {
	if r.BusinessKey == "" {
		return Instance{}, fmt.Errorf("businessKey required")
	}
	key := make([]byte, 16)
	if _, err := rand.Read(key); err != nil {
		return Instance{}, err
	}
	i := Instance{Deployment: r.Deployment, ID: hex.EncodeToString(key), BusinessKey: r.BusinessKey, Variables: map[string]any{}}
	return e.transition(ctx, tenant, i, "start", Command{Output: r.Variables}, requestKey, digest)
}
func (e *Engine) Complete(ctx context.Context, tenant, id string, c Command) (Instance, error) {
	return e.change(ctx, tenant, Instance{ID: id}, "complete", c)
}

// ClaimTask makes the caller the assignee of an unassigned user task it is
// a candidate for. Pass Step and the task Revision.
func (e *Engine) ClaimTask(ctx context.Context, tenant, id string, c Command) (Instance, error) {
	return e.change(ctx, tenant, Instance{ID: id}, "claim", c)
}

// ReleaseTask returns a claimed or pooled task to its candidates.
func (e *Engine) ReleaseTask(ctx context.Context, tenant, id string, c Command) (Instance, error) {
	return e.change(ctx, tenant, Instance{ID: id}, "unclaim", c)
}

// AssignTask hands a task to c.Assignee. The current assignee may delegate.
// A context from WithSupervisor may reassign any user task.
func (e *Engine) AssignTask(ctx context.Context, tenant, id string, c Command) (Instance, error) {
	return e.change(ctx, tenant, Instance{ID: id}, "assign", c)
}

// ThrowError ends a job with a BPMN error the model expects, such as a
// refused card. The innermost error event for c.ErrorCode around the step
// takes over and may keep c.Output, errorCode and errorMessage. Without
// one, here or in a calling process, the job becomes an incident.
func (e *Engine) ThrowError(ctx context.Context, tenant, id string, c Command) (Instance, error) {
	if c.Lease == "" || c.ErrorCode == "" || len(c.ErrorCode) > 256 || len(c.ErrorMessage) > 4096 {
		return Instance{}, fmt.Errorf("lease and errorCode (1–256 bytes) required, errorMessage up to 4096 bytes")
	}
	return e.change(ctx, tenant, Instance{ID: id}, "throw", c)
}
func (e *Engine) Cancel(ctx context.Context, tenant, id string, revision int64) (Instance, error) {
	return e.change(ctx, tenant, Instance{ID: id}, "cancel", Command{Revision: revision})
}

func (e *Engine) change(ctx context.Context, tenant string, i Instance, action string, c Command) (Instance, error) {
	return e.transition(ctx, tenant, i, action, c, "", "")
}

func (e *Engine) transition(ctx context.Context, tenant string, i Instance, action string, c Command, requestKey, digest string) (Instance, error) {
	ctx, span := otel.Tracer("orvex").Start(ctx, "engine."+action)
	defer span.End()
	called := false
	err := pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		if requestKey != "" {
			inserted, err := tx.Exec(ctx, "INSERT INTO orvex_start_receipts(tenant,request_key,digest,instance_id) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING", tenant, requestKey, digest, i.ID)
			if err != nil {
				return err
			}
			if inserted.RowsAffected() == 0 {
				var original string
				if err := tx.QueryRow(ctx, "SELECT digest,instance_id FROM orvex_start_receipts WHERE tenant=$1 AND request_key=$2", tenant, requestKey).Scan(&original, &i.ID); err != nil {
					return err
				}
				if original != digest {
					return ErrConflict
				}
				return gate(ctx, tx, tenant, "receipt")
			}
		}
		if err := gate(ctx, tx, tenant, action); err != nil {
			return err
		}
		if action != "start" {
			current, err := read(tx.QueryRow(ctx, "SELECT snapshot FROM orvex_instances WHERE tenant=$1 AND id=$2 FOR UPDATE", tenant, i.ID))
			if err != nil {
				return err
			}
			i = current
			called = i.calls()
			if i.Status == "completed" || i.Status == "cancelled" {
				return ErrConflict
			}
			i.Handled = ""
			if action == "cancel" {
				if i.Revision != c.Revision {
					return ErrConflict
				}
			} else if err := i.focus(c.Step, c.Revision); err != nil {
				return err
			}
			if action == "complete" && i.Status == "human" && (c.Lease != "" || !eligible(ctx, i.wait())) {
				return ErrConflict
			}
			if action == "complete" && i.Status != "human" && i.Status != "job" {
				return ErrConflict
			}
			if action == "return" && i.Status != "call" || action == "throw" && (i.Status == "call") != (c.Lease == "") {
				return ErrConflict
			}
			if (action == "correlate") != (i.Status == "message" || i.Status == "signal") && (action == "correlate" || action == "complete") {
				return ErrConflict
			}
		}
		var now time.Time
		if err := tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&now); err != nil {
			return err
		}
		i.Actor, _ = ctx.Value(actorKey{}).(string)
		i.Action = action
		i.At = now
		if action == "expire" || action == "fail" || action == "park" || action == "throw" && i.Status != "call" || (action == "complete" && i.Status == "job") {
			if i.Status != "job" {
				return ErrConflict
			}
			var valid bool
			err := tx.QueryRow(ctx, `SELECT CASE WHEN $3 THEN expires <= $4 ELSE lease=$5 AND expires > $4 END IS TRUE FROM orvex_waits WHERE tenant=$1 AND id=$2 AND step=$6 FOR UPDATE`, tenant, i.ID, action == "expire", now, c.Lease, i.Step).Scan(&valid)
			if err != nil {
				return err
			}
			if !valid {
				return ErrConflict
			}
		}

		if action == "correlate" && c.Buffered != 0 {
			// Consume the buffered message in the transition that uses it.
			var raw []byte
			err := tx.QueryRow(ctx, `DELETE FROM orvex_messages WHERE tenant=$1 AND seq=$2 AND name=$3 AND correlation=$4 AND failure='' AND expires>$5 RETURNING variables`,
				tenant, c.Buffered, i.Worker, i.Correlation, now).Scan(&raw)
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrConflict
			}
			if err != nil {
				return err
			}
			d := json.NewDecoder(bytes.NewReader(raw))
			d.UseNumber()
			if err := d.Decode(&c.Output); err != nil {
				return err
			}
		}

		if i.Status == "signal" && action == "correlate" {
			var raw []byte
			err := tx.QueryRow(ctx, "DELETE FROM orvex_signals WHERE seq=$1 AND tenant=$2 AND id=$3 AND step=$4 AND name=$5 RETURNING variables", c.signal, tenant, i.ID, i.Step, i.Worker).Scan(&raw)
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrConflict
			}
			if err != nil {
				return err
			}
			d := json.NewDecoder(bytes.NewReader(raw))
			d.UseNumber()
			if err := d.Decode(&c.Output); err != nil {
				return err
			}
		}

		moved := false
		i.Raised, i.Thrown, i.Finished, i.Sent = nil, "", false, nil
		i.outside = func(code string) (bool, error) { return e.caughtOutside(ctx, tx, tenant, i.ID, i.Parent, code) }
		switch action {
		case "fail", "expire":
			i.Failures++
			i.Failure = c.Reason
			if action == "expire" {
				i.Failure = "lease expired"
			}
			if i.MaxAttempts == 0 {
				i.MaxAttempts = 3
			}
			i.Status = "incident"
			if i.Failures < i.MaxAttempts {
				due := now.Add(time.Second << min(i.Failures-1, 8))
				i.Status = "retry"
				i.Due = &due
			}
			if c.Terminal {
				i.Status, i.Due = "incident", nil
			}
		case "park":
			// Release the job until a person decides the action it asked
			// about. Failures do not count: nothing went wrong.
			var status string
			err := tx.QueryRow(ctx, "SELECT status FROM orvex_actions WHERE tenant=$1 AND id=$2 AND step=$3 AND key=$4 FOR SHARE", tenant, i.ID, i.Step, c.ParkKey).Scan(&status)
			if err != nil {
				return err
			}
			if status != ActionPending {
				return fmt.Errorf("%w: the action was decided meanwhile", ErrConflict)
			}
			due := now.Add(parkLimit)
			i.Status, i.Due, i.Parked = "retry", &due, c.ParkKey
		case "unpark":
			if i.Status != "retry" || i.Parked == "" {
				return ErrConflict
			}
			i.Status, i.Due, i.Parked = "job", nil, ""
		case "claim", "unclaim", "assign":
			if err := i.reassign(ctx, action, c.Assignee); err != nil {
				return err
			}
		case "halt":
			if i.Status == "incident" || i.Status == "human" || i.Status == "message" || i.Status == "signal" {
				return ErrConflict
			}
			i.Halted, i.Status, i.Failure = i.Status, "incident", c.Reason
		case "resolve":
			if i.Status != "incident" {
				return ErrConflict
			}
			i.Status = "job"
			if i.Halted == haltedError {
				return fmt.Errorf("%w: nothing catches the error thrown at %s; cancel the instance", ErrConflict, i.Step)
			}
			if i.Halted != "" {
				i.Status, i.Halted = i.Halted, ""
			}
			if i.Status == "call" {
				// Call again unless the called instance is still there to
				// return from.
				var status string
				err := tx.QueryRow(ctx, "SELECT status FROM orvex_instances WHERE tenant=$1 AND id=$2", tenant, i.Correlation).Scan(&status)
				if errors.Is(err, pgx.ErrNoRows) || status == "cancelled" {
					i.Correlation = childID(i.ID, i.Step, i.Revision+1)
				} else if err != nil {
					return err
				}
			}
			i.Failures = 0
			i.Failure = ""
		case "cancel":
			i.Waits = nil
			i.Deferred = nil
			i.Arrivals = nil
			i.Catching, i.Repeats, i.Completed, i.Undoing = nil, nil, nil, nil
			i.Branches = nil
			i.Form = nil
			i.Assignee = ""
			i.CandidateGroups, i.CandidateUsers, i.Claimed, i.Correlation = nil, nil, false, ""
			i.Deadline = nil
			i.Race = ""
			i.Input = nil
			i.Status = "cancelled"
			i.Worker = ""
			i.Due = nil
		default:
			if action == "wake" && i.Status == "retry" && i.Due != nil && !now.Before(*i.Due) {
				i.Status = "job"
				i.Due, i.Parked = nil, ""
				break
			}
			var d Definition
			err := tx.QueryRow(ctx, "SELECT definition FROM orvex_definitions WHERE tenant=$1 AND process=$2 AND version=$3", tenant, i.Process, i.Version).Scan(&d)
			if err != nil {
				return err
			}
			if action == "wake" && (i.Due == nil || now.Before(*i.Due)) {
				return ErrConflict
			}
			if action == "timeout" && (i.Deadline == nil || now.Before(*i.Deadline)) {
				return ErrConflict
			}
			p, err := e.programs.get(d.of(i))
			if err != nil {
				return err
			}
			if policy, ok := e.policies[tenant]; ok && action == "start" {
				if i.Part != "" {
					// The instance that repeats it passed the approval.
					policy.Approval = ""
				}
				if err = policy.check(p); err != nil {
					return err
				}
			}
			if action == "throw" {
				i.Raised, i.Thrown = &Raised{c.ErrorCode, c.ErrorMessage, c.Output}, c.ErrorCode
			}
			moved = true
			if err := i.advanceProgram(ctx, p, c.Output, now); errors.Is(err, errUncaught) {
				// Someone must look: nothing in the model expects this.
				moved = false
				if i.Status == "call" {
					i.Halted = "call"
				}
				i.Status, i.Failure = "incident", "uncaught error "+i.Raised.String()
			} else if err != nil {
				return err
			}
		}
		if !moved && action != "cancel" {
			i.Waits = append(i.Waits, i.wait())
			i.summary()
		}
		i.Revision++
		if action == "start" {
			parent := ""
			if i.Parent != nil {
				parent = i.Parent.ID
			}
			_, err := tx.Exec(ctx, `INSERT INTO orvex_instances(tenant,id,process,version,business_key,revision,status,worker,due,snapshot,parent)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, tenant, i.ID, i.Process, i.Version, i.BusinessKey, i.Revision, i.Status, i.Worker, i.Due, i, parent)
			var pe *pgconn.PgError
			if errors.As(err, &pe) && pe.Code == "23505" {
				return ErrConflict
			}
			if err != nil {
				return err
			}
		} else {
			_, err := tx.Exec(ctx, `UPDATE orvex_instances SET lease=NULL,expires=NULL,revision=$3,status=$4,worker=$5,due=$6,snapshot=$7 WHERE tenant=$1 AND id=$2`, tenant, i.ID, i.Revision, i.Status, i.Worker, i.Due, i)
			if err != nil {
				return err
			}
		}
		if err := i.syncWaits(ctx, tx, tenant); err != nil {
			return err
		}
		for _, s := range i.Sent {
			if _, err := addressed(ctx, tx, tenant, i.ID, s); err != nil {
				return err
			}
		}
		var captured any
		if os.Getenv("ORVEX_CAPTURE_OUTPUT") == "1" && (action == "complete" || action == "correlate") {
			captured = c.Output
			if c.Output == nil {
				captured = map[string]any{}
			}
		}
		_, err := tx.Exec(ctx, "INSERT INTO orvex_history(tenant,id,revision,snapshot,debug_output) VALUES($1,$2,$3,$4,$5)", tenant, i.ID, i.Revision, i, captured)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO orvex_outbox(tenant,id,revision,action,status) VALUES($1,$2,$3,$4,$5)", tenant, i.ID, i.Revision, action, i.Status)
		return err
	})
	if err != nil {
		span.SetStatus(codes.Error, "transition rejected")
		return Instance{}, err
	}
	e.signal()
	// The outer delivery loop owns its batch. Avoid recursively draining
	// the buffer when a non-interrupting subscription re-arms.
	if c.Buffered != 0 {
		return i, nil
	}
	for _, w := range i.Waits {
		if w.Status == "message" && w.Revision == i.Revision {
			i = e.deliver(ctx, tenant, i)
			break
		}
	}
	if len(i.Sent) > 0 {
		// Tick repeats what fails here.
		_ = e.spread(ctx, tenant)
		if now, err := e.Get(ctx, tenant, i.ID); err == nil {
			i = now
		}
	}
	if called || i.calls() || i.Parent != nil && (i.Status == "completed" || i.Status == "cancelled") {
		return e.settle(ctx, tenant, i), nil
	}
	return i, nil
}
