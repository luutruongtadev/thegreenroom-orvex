package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

const (
	defaultActionReplayLimit = 500
	maxActionReplayLimit     = 2000
)

// ActionReplayQuery selects the recorded agent actions to replay.
// Version 0 means the newest version of the process that has any.
type ActionReplayQuery struct {
	Process string
	Version int64
	Since   time.Time
	Limit   int
}

// ActionReplayResult is a Verify suite of action cases built from what
// agents really asked, each with the decision production made. Verified
// with a candidate as After, it lists the recorded calls whose decision
// the new rules would change, and which would loosen.
type ActionReplayResult struct {
	Version int64
	Suite   verify.Suite
	// Calls is how many recorded actions the cases stand for. Identical
	// calls share one case.
	Calls   int
	Skipped []string
}

// ProductionActionReplay builds the suite from orvex_actions. Arguments
// and variables are exposed as they were recorded, so only operators may
// call it. Actions recorded before variables were stored are skipped.
func (e *Engine) ProductionActionReplay(ctx context.Context, t string, q ActionReplayQuery) (ActionReplayResult, error) {
	var out ActionReplayResult
	if q.Process == "" {
		return out, fmt.Errorf("process required")
	}
	if q.Limit <= 0 {
		q.Limit = defaultActionReplayLimit
	}
	q.Limit = min(q.Limit, maxActionReplayLimit)
	version := q.Version
	if version == 0 {
		err := e.db.QueryRow(ctx, `SELECT coalesce(max(i.version),0) FROM orvex_actions a JOIN orvex_instances i USING(tenant,id)
 WHERE a.tenant=$1 AND i.process=$2 AND ($3::timestamptz IS NULL OR a.requested>=$3)`, t, q.Process, nullTime(q.Since)).Scan(&version)
		if err != nil {
			return out, err
		}
	}
	if version == 0 {
		return out, pgx.ErrNoRows
	}
	d, err := e.Definition(ctx, t, version)
	if err != nil {
		return out, err
	}
	rows, err := e.db.Query(ctx, `SELECT a.id,a.step,a.tool,a.args,a.vars,a.status,extract(epoch from a.requested)::bigint
 FROM orvex_actions a JOIN orvex_instances i USING(tenant,id)
 WHERE a.tenant=$1 AND i.process=$2 AND ($3::timestamptz IS NULL OR a.requested>=$3) AND a.tool<>'ai.guard'
 ORDER BY a.requested DESC,a.id,a.key LIMIT $4`, t, q.Process, nullTime(q.Since), q.Limit)
	if err != nil {
		return out, err
	}
	type row struct {
		ID, Step, Tool, Status string
		Args, Vars             []byte
		At                     int64
	}
	recorded, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var x row
		err := r.Scan(&x.ID, &x.Step, &x.Tool, &x.Args, &x.Vars, &x.Status, &x.At)
		return x, err
	})
	if err != nil {
		return out, err
	}
	// The program's types include the variables the workflow declares itself.
	p, err := d.program()
	if err != nil {
		return out, err
	}
	out.Version = version
	out.Suite = verify.Suite{Types: d.Types}
	index := map[string]int{}
	for _, x := range recorded {
		if x.Vars == nil {
			out.Skipped = append(out.Skipped, x.ID+": variables were not recorded")
			continue
		}
		args, err := decodeNumbers(x.Args)
		if err != nil {
			return out, err
		}
		raw, err := decodeNumbers(x.Vars)
		if err != nil {
			return out, err
		}
		// A variable the candidate's declarations no longer fit cannot be replayed.
		if _, err := verify.Values(raw, p.Types); err != nil {
			out.Skipped = append(out.Skipped, x.ID+": "+err.Error())
			continue
		}
		c := verify.ActionCase{Step: base(x.Step), Tool: x.Tool, Args: args, Variables: raw, Was: wasDecision(x.Status), Count: 1}
		key, _ := json.Marshal([]any{c.Step, c.Tool, c.Args, c.Variables, c.Was})
		if n, ok := index[string(key)]; ok {
			out.Suite.ActionCases[n].Count++
		} else {
			index[string(key)] = len(out.Suite.ActionCases)
			out.Suite.ActionCases = append(out.Suite.ActionCases, c)
		}
		out.Calls++
	}
	// Stable ids: most frequent first, so the report leads with what matters.
	sort.SliceStable(out.Suite.ActionCases, func(a, b int) bool { return out.Suite.ActionCases[a].Count > out.Suite.ActionCases[b].Count })
	for n := range out.Suite.ActionCases {
		out.Suite.ActionCases[n].ID = fmt.Sprintf("call-%d", n+1)
	}
	if len(out.Suite.ActionCases) == 0 {
		return out, fmt.Errorf("%w: no replayable actions, %d skipped", ErrConflict, len(out.Skipped))
	}
	return out, nil
}

// wasDecision names the rule decision an action status came from: an
// action that waited for a person had an approve rule.
func wasDecision(status string) string {
	switch status {
	case ActionAllowed:
		return verify.ActionAllow
	case ActionDenied:
		return verify.ActionDeny
	}
	return verify.ActionApprove
}

func decodeNumbers(b []byte) (map[string]any, error) {
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	for k, v := range m {
		if n, ok := v.(json.Number); ok {
			if x, err := n.Int64(); err == nil {
				m[k] = x
			}
		}
	}
	return m, nil
}
