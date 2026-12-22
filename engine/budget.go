package engine

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
)

// BudgetUse is what one attempt of an agent job has spent so far.
type BudgetUse struct {
	Tokens, CostMicros, ToolCalls, Seconds int64
}

// BudgetStatus is the budget of a job step and the use of its latest attempt.
type BudgetStatus struct {
	Step     string
	Revision int64
	Limit    ir.Budget
	Used     BudgetUse
	// Exceeded says which limit was passed, empty while within budget.
	Exceeded string `json:",omitempty"`
}

// A definition never changes once deployed, so its budgets are cached.
var budgets sync.Map // "tenant/version" -> map[string]*ir.Budget

func (e *Engine) stepBudgets(ctx context.Context, t string, version int64) (map[string]*ir.Budget, error) {
	key := fmt.Sprintf("%s/%d", t, version)
	if v, ok := budgets.Load(key); ok {
		return v.(map[string]*ir.Budget), nil
	}
	d, err := e.Definition(ctx, t, version)
	if err != nil {
		return nil, err
	}
	p, err := d.program()
	if err != nil {
		return nil, err
	}
	out := map[string]*ir.Budget{}
	for _, part := range p.All() {
		for _, s := range part.Plan().Steps {
			if s.Budget != nil {
				out[s.ID] = s.Budget
			}
		}
	}
	budgets.Store(key, out)
	return out, nil
}

type queryer interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func attemptUse(ctx context.Context, q queryer, t, id, step string, revision int64) (BudgetUse, error) {
	var u BudgetUse
	err := q.QueryRow(ctx, `SELECT coalesce(sum(input_tokens+output_tokens),0)::bigint, coalesce(sum(cost_micros),0)::bigint,
 count(*) FILTER (WHERE kind='tool'), coalesce(extract(epoch from clock_timestamp()-min(started)),0)::bigint
 FROM orvex_activities WHERE tenant=$1 AND id=$2 AND step=$3 AND revision=$4`, t, id, step, revision).
		Scan(&u.Tokens, &u.CostMicros, &u.ToolCalls, &u.Seconds)
	return u, err
}

// units writes millionths as a decimal without trailing zeros.
func units(micros int64) string {
	return strconv.FormatFloat(float64(micros)/1e6, 'f', -1, 64)
}

// overBudget names the first limit the use has passed, "" when within.
func overBudget(b ir.Budget, u BudgetUse) string {
	switch {
	case b.CostMicros > 0 && u.CostMicros > b.CostMicros:
		return fmt.Sprintf("cost %s of %s", units(u.CostMicros), units(b.CostMicros))
	case b.Tokens > 0 && u.Tokens > b.Tokens:
		return fmt.Sprintf("tokens %d of %d", u.Tokens, b.Tokens)
	case b.ToolCalls > 0 && u.ToolCalls > b.ToolCalls:
		return fmt.Sprintf("tool calls %d of %d", u.ToolCalls, b.ToolCalls)
	case b.Seconds > 0 && u.Seconds > b.Seconds:
		return fmt.Sprintf("seconds %d of %d", u.Seconds, b.Seconds)
	}
	return ""
}

// enforceBudget stops an agent job that spent more than its step allows.
// The job fails with an incident at once, with no retry that would spend
// the budget again, and the lease goes with it: the worker's next call is
// aborted, which tells its SDK to stop. It returns a conflict when it
// stopped the job.
func (e *Engine) enforceBudget(ctx context.Context, t, id string, c Command) error {
	var version int64
	if err := e.db.QueryRow(ctx, "SELECT version FROM orvex_instances WHERE tenant=$1 AND id=$2", t, id).Scan(&version); err != nil {
		return err
	}
	all, err := e.stepBudgets(ctx, t, version)
	if err != nil {
		return err
	}
	b := all[base(c.Step)]
	if b == nil {
		return nil
	}
	u, err := attemptUse(ctx, e.db, t, id, c.Step, c.Revision)
	if err != nil {
		return err
	}
	why := overBudget(*b, u)
	if why == "" {
		return nil
	}
	_, err = e.change(ctx, t, Instance{ID: id}, "fail", Command{Step: c.Step, Revision: c.Revision, Lease: c.Lease, Reason: "budget exceeded: " + why, Terminal: true})
	if err != nil && !errors.Is(err, ErrConflict) {
		return err
	}
	return fmt.Errorf("%w: budget exceeded: %s", ErrConflict, why)
}

// Budgets reports the budget and use of the latest attempt of each job
// step of an instance that has one.
func (e *Engine) Budgets(ctx context.Context, t, id string) ([]BudgetStatus, error) {
	i, err := e.Get(ctx, t, id)
	if err != nil {
		return nil, err
	}
	all, err := e.stepBudgets(ctx, t, i.Version)
	if err != nil {
		return nil, err
	}
	rows, err := e.db.Query(ctx, "SELECT step,max(revision) FROM orvex_activities WHERE tenant=$1 AND id=$2 GROUP BY step ORDER BY step", t, id)
	if err != nil {
		return nil, err
	}
	type latest struct {
		Step     string
		Revision int64
	}
	steps, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (latest, error) {
		var l latest
		return l, r.Scan(&l.Step, &l.Revision)
	})
	if err != nil {
		return nil, err
	}
	out := []BudgetStatus{}
	for _, l := range steps {
		b := all[base(l.Step)]
		if b == nil {
			continue
		}
		u, err := attemptUse(ctx, e.db, t, id, l.Step, l.Revision)
		if err != nil {
			return nil, err
		}
		out = append(out, BudgetStatus{Step: l.Step, Revision: l.Revision, Limit: *b, Used: u, Exceeded: overBudget(*b, u)})
	}
	return out, nil
}
