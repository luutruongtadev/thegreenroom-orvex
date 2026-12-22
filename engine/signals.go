package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

// Signal reaches every instance waiting for its name, unlike a message,
// which one instance receives by its correlation key. It is not buffered:
// who starts waiting later does not get it.
type Signal struct {
	Name      string
	Variables map[string]any
}

// Sent is a signal a transition threw. Own lists the waits of the instance
// itself that listened at that moment.
type Sent struct {
	Name      string
	Variables map[string]any `json:",omitempty"`
	Own       []string       `json:",omitempty"`
}

// PendingSignal is a signal on its way to one wait. Failure says why the
// wait did not accept it, for example because its variables do not have
// the types the event declares.
type PendingSignal struct {
	Seq                     int64
	Name, ID, Step, Failure string
	Sent                    time.Time
}

// maxSpread bounds the deliveries one call makes. Tick does the rest.
const maxSpread = 1000

// Broadcast sends a signal and returns how many waits it reached.
func (e *Engine) Broadcast(ctx context.Context, tenant string, s Signal) (int, error) {
	if s.Name == "" || len(s.Name) > 256 {
		return 0, fmt.Errorf("signal name of 1–256 bytes required")
	}
	if _, err := verify.Normalize(s.Variables); err != nil {
		return 0, err
	}
	n := 0
	err := pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		if err := gate(ctx, tx, tenant, "publish"); err != nil {
			return err
		}
		var err error
		n, err = addressed(ctx, tx, tenant, "", Sent{Name: s.Name, Variables: s.Variables})
		return err
	})
	if err != nil {
		return 0, err
	}
	return n, e.spread(ctx, tenant)
}

// addressed records a signal for each wait that listens now, in the
// transaction that sends it, so none is lost if the process stops.
func addressed(ctx context.Context, tx pgx.Tx, tenant, id string, s Sent) (int, error) {
	vars := s.Variables
	if vars == nil {
		vars = map[string]any{}
	}
	tag, err := tx.Exec(ctx, `INSERT INTO orvex_signals(tenant,id,step,name,variables)
 SELECT tenant,id,step,worker,$3 FROM orvex_waits WHERE tenant=$1 AND status='signal' AND worker=$2 AND (id<>$4 OR step=ANY($5))`,
		tenant, s.Name, vars, id, names(s.Own))
	return int(tag.RowsAffected()), err
}

type spreading struct{}

// spread delivers recorded signals, each in a transition of its own. A
// delivery may send further signals; the outermost call takes those too.
func (e *Engine) spread(ctx context.Context, tenant string) error {
	if ctx.Value(spreading{}) != nil {
		return nil
	}
	ctx = context.WithValue(WithActor(ctx, ""), spreading{}, true)
	var failures error
	last := int64(0)
	for range maxSpread {
		var seq, revision int64
		var t, id, step string
		err := e.db.QueryRow(ctx, `SELECT s.seq,s.tenant,s.id,s.step,coalesce(w.revision,0) FROM orvex_signals s
 LEFT JOIN orvex_waits w ON w.tenant=s.tenant AND w.id=s.id AND w.step=s.step AND w.status='signal' AND w.worker=s.name
 WHERE s.seq>$2 AND s.failure='' AND ($1='' OR s.tenant=$1) AND s.tenant`+unlocked+` ORDER BY s.seq LIMIT 1`, tenant, last).Scan(&seq, &t, &id, &step, &revision)
		if errors.Is(err, pgx.ErrNoRows) {
			return failures
		}
		if err != nil {
			return errors.Join(failures, err)
		}
		last = seq
		if revision == 0 {
			// The wait ended before the signal arrived.
			if _, err := e.db.Exec(ctx, "DELETE FROM orvex_signals WHERE seq=$1", seq); err != nil {
				return errors.Join(failures, err)
			}
			continue
		}
		_, err = e.change(ctx, t, Instance{ID: id}, "correlate", Command{Step: step, Revision: revision, signal: seq})
		switch {
		case err == nil, errors.Is(err, ErrConflict), errors.Is(err, ErrLocked), errors.Is(err, ErrLimit):
			// Something else moved the instance: the next Tick looks again.
		case deterministic(ctx, err):
			_, err = e.db.Exec(ctx, "UPDATE orvex_signals SET failure=$2 WHERE seq=$1", seq, truncate(err.Error(), 1000))
			failures = errors.Join(failures, err)
		default:
			failures = errors.Join(failures, fmt.Errorf("%s/%s %s: %w", t, id, step, err))
		}
	}
	return failures
}

// Signals lists signals not delivered yet and those a wait refused.
func (e *Engine) Signals(ctx context.Context, tenant string) ([]PendingSignal, error) {
	rows, err := e.db.Query(ctx, "SELECT seq,name,id,step,failure,sent FROM orvex_signals WHERE tenant=$1 ORDER BY seq DESC LIMIT 100", tenant)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[PendingSignal])
}
