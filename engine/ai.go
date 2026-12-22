package engine

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
)

// Tools the engine's model worker asks the action gate about. An AI task
// with action rules needs one for AIResultTool: its answer goes on only
// once that allows it. Guard reviews are decided by people alone.
const (
	AIResultTool = "ai.result"
	AIGuardTool  = "ai.guard"
)

// Wake returns a channel closed after the next committed transition.
func (e *Engine) Wake() <-chan struct{} { return e.changed() }

// WaitingTenants lists the unlocked tenants with a job for worker to claim.
func (e *Engine) WaitingTenants(ctx context.Context, worker string) ([]string, error) {
	rows, err := e.db.Query(ctx, "SELECT DISTINCT tenant FROM orvex_waits WHERE status='job' AND worker=$1 AND lease IS NULL AND tenant"+unlocked+" ORDER BY tenant LIMIT 1000", worker)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// JobStep returns the model step a job runs, as one run of it.
func (e *Engine) JobStep(ctx context.Context, t string, i Instance) (*ir.Step, error) {
	d, err := e.Definition(ctx, t, i.Version)
	if err != nil {
		return nil, err
	}
	p, err := e.programs.get(d.of(i))
	if err != nil {
		return nil, err
	}
	s := p.Step(base(i.Step))
	if s == nil {
		return nil, ErrConflict
	}
	return p.Body(s), nil
}

// StepAction finds an action the job's step asked for on this visit, also
// in an earlier attempt. It reports false when there is none.
func (e *Engine) StepAction(ctx context.Context, t, id, step, key string) (Action, bool, error) {
	key, err := e.visitKey(ctx, t, id, step, key)
	if err != nil {
		return Action{}, false, err
	}
	a, err := readAction(e.db.QueryRow(ctx, actionSelect+" WHERE a.tenant=$1 AND a.id=$2 AND a.step=$3 AND a.key=$4", t, id, step, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return a, false, nil
	}
	return a, err == nil, err
}

// RequestReview asks people to decide about something a guardrail found,
// whatever the step's action rules say.
func (e *Engine) RequestReview(ctx context.Context, t, id string, c Command, r ActionRequest, groups, users []string, reason string) (Action, error) {
	r.review = &review{groups, users, reason}
	return e.RequestAction(ctx, t, id, c, r)
}

type review struct {
	groups, users []string
	reason        string
}
