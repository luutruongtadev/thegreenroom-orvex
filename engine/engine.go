// Package engine executes one durable token per acyclic workflow instance.
package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"maps"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

//go:embed schema.sql
var schema string

var ErrConflict = errors.New("stale revision, duplicate business key or invalid transition")

type Engine struct {
	db       *pgxpool.Pool
	policies map[string]Policy
}
type Definition struct {
	Format, Source string
	Types          map[string]string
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
	Lease, Reason string
	Revision      int64
	Output        map[string]any
}

func Open(ctx context.Context, url string) (*Engine, error) {
	if url == "" {
		return nil, fmt.Errorf("DATABASE_URL required")
	}
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	if _, err = db.Exec(ctx, schema); err != nil {
		db.Close()
		return nil, err
	}
	return &Engine{db: db}, nil
}
func (e *Engine) Close() { e.db.Close() }

func (d Definition) program() (verify.Program, error) {
	types := map[string]string{"now": "int"}
	for k, v := range d.Types {
		if k == "now" || (v != "int" && v != "bool" && v != "string") {
			return verify.Program{}, fmt.Errorf("invalid declaration %s", k)
		}
		types[k] = v
	}
	p, err := verify.Compile(verify.Source{Format: d.Format, Source: d.Source}, types)
	if err != nil {
		return p, err
	}
	for _, s := range p.Plan().Steps {
		if s.Kind == "serviceTask" && s.Retries != "" {
			if _, err := strconv.ParseUint(s.Retries, 10, 32); err != nil {
				return p, fmt.Errorf("%s: invalid retry count", s.ID)
			}
		}
		if s.Kind == "serviceTask" && s.Worker == "" {
			return p, fmt.Errorf("%s: missing worker", s.ID)
		}
	}
	return p, nil
}
func (e *Engine) Deploy(ctx context.Context, tenant string, d Definition) (Deployment, error) {
	p, err := d.program()
	if err != nil {
		return Deployment{}, err
	}
	if err := e.policies[tenant].check(p); err != nil {
		return Deployment{}, err
	}
	dep := Deployment{Process: p.Plan().Process}
	err = pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO orvex_tenants(id,name) VALUES($1,$1) ON CONFLICT DO NOTHING", tenant); err != nil {
			return err
		}
		if err := gate(ctx, tx, tenant, "deploy"); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "INSERT INTO orvex_definitions(tenant,process,definition) VALUES($1,$2,$3) RETURNING version", tenant, dep.Process, d).Scan(&dep.Version)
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
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(&i); err != nil {
		return i, err
	}
	for k, v := range i.Variables {
		if n, ok := v.(json.Number); ok {
			x, err := n.Int64()
			if err != nil {
				return i, err
			}
			i.Variables[k] = x
		}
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
	if r.BusinessKey == "" {
		return Instance{}, fmt.Errorf("businessKey required")
	}
	key := make([]byte, 16)
	if _, err := rand.Read(key); err != nil {
		return Instance{}, err
	}
	i := Instance{Deployment: r.Deployment, ID: hex.EncodeToString(key), BusinessKey: r.BusinessKey, Variables: map[string]any{}}
	return e.change(ctx, tenant, i, "start", Command{Output: r.Variables})
}
func (e *Engine) Complete(ctx context.Context, tenant, id string, c Command) (Instance, error) {
	return e.change(ctx, tenant, Instance{ID: id}, "complete", c)
}
func (e *Engine) Cancel(ctx context.Context, tenant, id string, revision int64) (Instance, error) {
	return e.change(ctx, tenant, Instance{ID: id}, "cancel", Command{Revision: revision})
}

func (e *Engine) change(ctx context.Context, tenant string, i Instance, action string, c Command) (Instance, error) {
	ctx, span := otel.Tracer("orvex").Start(ctx, "engine."+action)
	defer span.End()
	err := pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		if err := gate(ctx, tx, tenant, action); err != nil {
			return err
		}
		if action != "start" {
			current, err := read(tx.QueryRow(ctx, "SELECT snapshot FROM orvex_instances WHERE tenant=$1 AND id=$2 FOR UPDATE", tenant, i.ID))
			if err != nil {
				return err
			}
			i = current
			if i.Revision != c.Revision || i.Status == "completed" || i.Status == "cancelled" {
				return ErrConflict
			}
			if action == "complete" && i.Status == "human" && c.Lease != "" {
				return ErrConflict
			}
			if action == "complete" && i.Status != "human" && i.Status != "job" {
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
		if action == "expire" || action == "fail" || (action == "complete" && i.Status == "job") {
			if i.Status != "job" {
				return ErrConflict
			}
			var valid bool
			err := tx.QueryRow(ctx, `SELECT CASE WHEN $3 THEN expires <= $4 ELSE lease=$5 AND expires > $4 END IS TRUE FROM orvex_instances WHERE tenant=$1 AND id=$2`, tenant, i.ID, action == "expire", now, c.Lease).Scan(&valid)
			if err != nil {
				return err
			}
			if !valid {
				return ErrConflict
			}
		}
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
		case "resolve":
			if i.Status != "incident" {
				return ErrConflict
			}
			i.Status = "job"
			i.Failures = 0
			i.Failure = ""
		case "cancel":
			i.Status = "cancelled"
			i.Worker = ""
			i.Due = nil
		default:
			if action == "wake" && i.Status == "retry" && i.Due != nil && !now.Before(*i.Due) {
				i.Status = "job"
				i.Due = nil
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
			if policy, ok := e.policies[tenant]; ok && action == "start" {
				p, err := d.program()
				if err != nil {
					return err
				}
				if err = policy.check(p); err != nil {
					return err
				}
			}
			if err := i.advance(ctx, d, c.Output, now); err != nil {
				return err
			}
		}
		i.Revision++
		if action == "start" {
			_, err := tx.Exec(ctx, `INSERT INTO orvex_instances(tenant,id,process,version,business_key,revision,status,worker,due,snapshot)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, tenant, i.ID, i.Process, i.Version, i.BusinessKey, i.Revision, i.Status, i.Worker, i.Due, i)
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
		_, err := tx.Exec(ctx, "INSERT INTO orvex_history(tenant,id,revision,snapshot) VALUES($1,$2,$3,$4)", tenant, i.ID, i.Revision, i)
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
	return i, nil
}

func (i *Instance) advance(ctx context.Context, d Definition, output map[string]any, now time.Time) error {
	p, err := d.program()
	if err != nil {
		return err
	}
	updates, err := verify.Values(output, d.Types)
	if err != nil {
		return err
	}
	maps.Copy(i.Variables, updates)
	vars := maps.Clone(i.Variables)
	vars["now"] = now.Unix()
	i.Failures, i.MaxAttempts, i.Failure = 0, 0, ""
	i.Worker = ""
	i.Due = nil
	active := p.Plan().Steps[0].ID
	if i.Revision > 0 {
		active, _, err = p.Next(ctx, i.Step, vars)
		if err != nil {
			return err
		}
	}
	for _, s := range p.Plan().Steps {
		if active != s.ID {
			continue
		}
		i.Step = s.ID
		i.Path = append(i.Path, s.ID)
		switch s.Kind {
		case "endEvent":
			i.Status = "completed"
			return nil
		case "userTask":
			i.Status = "human"
			return nil
		case "serviceTask":
			i.MaxAttempts = 3
			if s.Retries != "" {
				n, _ := strconv.Atoi(s.Retries)
				i.MaxAttempts = max(1, n)
			}
			i.Status = "job"
			i.Worker = s.Worker
			return nil
		case "timer":
			due := now.Add(time.Duration(s.Seconds) * time.Second)
			i.Status = "timer"
			i.Due = &due
			return nil
		}
		next, decision, err := p.Next(ctx, s.ID, vars)
		if err != nil {
			return err
		}
		if decision != "" {
			i.Decisions = append(i.Decisions, decision)
		}
		active = next
	}
	return fmt.Errorf("no reachable wait or end")
}
