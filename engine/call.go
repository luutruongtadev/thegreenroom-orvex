package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

// Parent names the call activity that started an instance.
type Parent struct {
	ID, Step string
	// Depth counts the calls above this instance.
	Depth int
}

// maxCallDepth bounds processes that call each other without end.
const maxCallDepth = 16

// A call activity waits with status "call" and, in Correlation, the ID its
// called instance will have. The ID is fixed before the instance exists,
// so starting it again after a crash cannot start it twice.
func childID(parent, step string, revision int64) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%d", parent, step, revision))
	return hex.EncodeToString(sum[:16])
}

func (i *Instance) call(w *Wait) {
	if w.Status == "call" {
		w.Correlation = childID(i.ID, w.Step, w.Revision)
	}
}

func (i Instance) calls() bool {
	for _, w := range i.Waits {
		if w.Status == "call" || w.Halted == "call" {
			return true
		}
	}
	return false
}

type settling struct{}

// settle does what a transition left to do in other instances: cancel the
// called instances nothing waits for, start new ones, and return to the
// caller. Each step is its own transaction and safe to repeat; Tick
// repeats them for every instance, so a crash in between loses nothing.
func (e *Engine) settle(ctx context.Context, t string, i Instance) Instance {
	depth, _ := ctx.Value(settling{}).(int)
	if depth > 2*maxCallDepth {
		return i // a loop of calls that never wait: Tick goes on with it
	}
	ctx = context.WithValue(WithActor(ctx, ""), settling{}, depth+1)
	// Tick reports and retries what fails here.
	_ = e.settleCalls(ctx, t, i.ID)
	if i.Parent != nil && (i.Status == "completed" || i.Status == "cancelled") {
		_ = e.settleReturns(ctx, t, i.Parent.ID)
	}
	if now, err := e.Get(ctx, t, i.ID); err == nil {
		return now
	}
	return i
}

func (e *Engine) settleCalls(ctx context.Context, t, id string) error {
	return errors.Join(e.settleOrphans(ctx, t, id), e.settleStarts(ctx, t, id))
}

// settleAll covers every unlocked tenant.
func (e *Engine) settleAll(ctx context.Context) error {
	return errors.Join(e.settleCalls(ctx, "", ""), e.settleReturns(ctx, "", ""))
}

const unlocked = " IN (SELECT id FROM orvex_tenants WHERE NOT locked)"

func (e *Engine) settleOrphans(ctx context.Context, t, parent string) error {
	rows, err := e.db.Query(ctx, `SELECT c.tenant,c.id,c.revision FROM orvex_instances c
 WHERE c.parent<>'' AND c.status NOT IN ('completed','cancelled') AND ($1='' OR c.tenant=$1) AND ($2='' OR c.parent=$2)
 AND c.tenant`+unlocked+` AND NOT EXISTS (SELECT 1 FROM orvex_waits w WHERE w.tenant=c.tenant AND w.id=c.parent AND w.correlation=c.id) LIMIT 100`, t, parent)
	if err != nil {
		return err
	}
	type orphan struct {
		Tenant, ID string
		Revision   int64
	}
	batch, err := pgx.CollectRows(rows, pgx.RowToStructByPos[orphan])
	if err != nil {
		return err
	}
	var failures error
	for _, c := range batch {
		if _, err := e.Cancel(ctx, c.Tenant, c.ID, c.Revision); err != nil && !errors.Is(err, ErrConflict) {
			failures = errors.Join(failures, err)
		}
	}
	return failures
}

type callWait struct {
	Tenant, ID, Step string
	Revision         int64
	Process, Child   string
}

func (e *Engine) settleStarts(ctx context.Context, t, id string) error {
	rows, err := e.db.Query(ctx, `SELECT w.tenant,w.id,w.step,w.revision,w.worker,w.correlation FROM orvex_waits w
 WHERE w.status='call' AND ($1='' OR w.tenant=$1) AND ($2='' OR w.id=$2) AND w.tenant`+unlocked+`
 AND NOT EXISTS (SELECT 1 FROM orvex_instances c WHERE c.tenant=w.tenant AND c.id=w.correlation) ORDER BY w.id,w.step LIMIT 1000`, t, id)
	if err != nil {
		return err
	}
	batch, err := pgx.CollectRows(rows, pgx.RowToStructByPos[callWait])
	if err != nil {
		return err
	}
	var failures error
	for _, w := range batch {
		failures = errors.Join(failures, e.halting(ctx, w, "call "+w.Process, e.startChild(ctx, w)))
	}
	return failures
}

// halting turns a failure a retry will not fix into an incident on the
// call activity. Limits and locks pass with time.
func (e *Engine) halting(ctx context.Context, w callWait, what string, err error) error {
	if err == nil || errors.Is(err, ErrConflict) || errors.Is(err, ErrLimit) || errors.Is(err, ErrLocked) {
		return nil
	}
	if !deterministic(ctx, err) {
		return fmt.Errorf("%s/%s %s: %w", w.Tenant, w.ID, w.Step, err)
	}
	_, err = e.change(ctx, w.Tenant, Instance{ID: w.ID}, "halt", Command{Step: w.Step, Revision: w.Revision, Reason: what + ": " + err.Error()})
	if errors.Is(err, ErrConflict) {
		return nil
	}
	return err
}

func (e *Engine) startChild(ctx context.Context, w callWait) error {
	parent, err := e.Get(ctx, w.Tenant, w.ID)
	if err != nil {
		return err
	}
	var input map[string]any
	found := false
	for _, x := range parent.Waits {
		if x.Step == w.Step && x.Revision == w.Revision {
			input, found = x.Input, true
		}
	}
	if !found {
		return ErrConflict
	}
	depth := 1
	if parent.Parent != nil {
		depth = parent.Parent.Depth + 1
	}
	if depth > maxCallDepth {
		return fmt.Errorf("calls nested deeper than %d", maxCallDepth)
	}
	version, err := e.calledVersion(ctx, w.Tenant, w.Process)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("process %q is not deployed", w.Process)
	}
	if err != nil {
		return err
	}
	d, err := e.Definition(ctx, w.Tenant, version)
	if err != nil {
		return err
	}
	child, err := e.programs.get(d)
	if err != nil {
		return err
	}
	d, err = e.Definition(ctx, w.Tenant, parent.Version)
	if err != nil {
		return err
	}
	p, err := e.programs.get(d)
	if err != nil {
		return err
	}
	if s := p.Step(base(w.Step)); s == nil {
		return ErrConflict
	} else if s.Inputs == nil {
		// Without a mapping the called process gets what it declares.
		input = child.Known(input)
	}
	_, err = e.transition(ctx, w.Tenant, Instance{
		Deployment: Deployment{Process: w.Process, Version: version}, ID: w.Child, Variables: map[string]any{},
		BusinessKey: parent.BusinessKey + "/" + w.Step + "/" + w.Child[:8],
		Parent:      &Parent{ID: w.ID, Step: w.Step, Depth: depth},
	}, "start", Command{Output: input}, "", "")
	return err
}

// calledVersion picks the version a call activity starts: the one released
// to production, or the newest when the process has no production release.
func (e *Engine) calledVersion(ctx context.Context, t, process string) (version int64, err error) {
	err = e.db.QueryRow(ctx, `SELECT version FROM (
 (SELECT version,0 AS rank FROM orvex_releases WHERE tenant=$1 AND process=$2 AND environment='production' ORDER BY revision DESC LIMIT 1)
 UNION ALL (SELECT version,1 FROM orvex_definitions WHERE tenant=$1 AND process=$2 ORDER BY version DESC LIMIT 1)) v ORDER BY rank LIMIT 1`, t, process).Scan(&version)
	return version, err
}

// settleReturns moves callers on whose called instance ended.
func (e *Engine) settleReturns(ctx context.Context, t, id string) error {
	rows, err := e.db.Query(ctx, `SELECT w.tenant,w.id,w.step,w.revision,w.worker,w.correlation FROM orvex_waits w
 JOIN orvex_instances c ON c.tenant=w.tenant AND c.id=w.correlation AND c.status IN ('completed','cancelled')
 WHERE w.status='call' AND ($1='' OR w.tenant=$1) AND ($2='' OR w.id=$2) AND w.tenant`+unlocked+` ORDER BY w.id,w.step LIMIT 1000`, t, id)
	if err != nil {
		return err
	}
	batch, err := pgx.CollectRows(rows, pgx.RowToStructByPos[callWait])
	if err != nil {
		return err
	}
	var failures error
	for _, w := range batch {
		child, err := e.Get(ctx, w.Tenant, w.Child)
		if err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		c := Command{Step: w.Step, Revision: w.Revision, Output: child.Variables}
		action := "return"
		switch {
		case child.Status == "cancelled" && child.Raised != nil:
			action = "throw"
			c.ErrorCode, c.ErrorMessage, c.Output = child.Raised.Code, child.Raised.Message, child.Raised.Output
		case child.Status == "cancelled":
			failures = errors.Join(failures, e.halting(ctx, w, "call "+w.Process, fmt.Errorf("the called instance %s was cancelled", w.Child)))
			continue
		}
		_, err = e.change(ctx, w.Tenant, Instance{ID: w.ID}, action, c)
		failures = errors.Join(failures, e.halting(ctx, w, "return from "+w.Process, err))
	}
	return failures
}

// caughtOutside reports whether a call activity above an instance catches
// a code, so that the error should end the instance.
func (e *Engine) caughtOutside(ctx context.Context, tx pgx.Tx, t, id string, parent *Parent, code string) (bool, error) {
	for parent != nil {
		i, err := read(tx.QueryRow(ctx, "SELECT snapshot FROM orvex_instances WHERE tenant=$1 AND id=$2", t, parent.ID))
		if err != nil {
			return false, err
		}
		waiting := false
		for _, w := range i.Waits {
			waiting = waiting || w.Step == parent.Step && w.Correlation == id && w.Status == "call"
		}
		if !waiting {
			return false, nil
		}
		var d Definition
		if err := tx.QueryRow(ctx, "SELECT definition FROM orvex_definitions WHERE tenant=$1 AND version=$2", t, i.Version).Scan(&d); err != nil {
			return false, err
		}
		var p verify.Program
		if p, err = e.programs.get(d); err != nil {
			return false, err
		}
		if i.catcher(p, parent.Step, code) != "" {
			return true, nil
		}
		id, parent = i.ID, i.Parent
	}
	return false, nil
}
