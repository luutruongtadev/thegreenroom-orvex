package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

// Statuses of an action an agent requested.
const (
	ActionAllowed  = "allowed"
	ActionDenied   = "denied"
	ActionPending  = "pending"
	ActionApproved = "approved"
	ActionRejected = "rejected"
)

// ActionRequest asks whether the agent holding a job may call a tool.
type ActionRequest struct {
	// Key identifies the action within the step, so a retried attempt that
	// asks again for the same tool and arguments gets the same decision.
	Key, Tool string
	Args      map[string]any
	// Activity optionally names the reported activity this action belongs
	// to, such as the tool call, to show the decision beneath it.
	Activity string
	review   *review
}

// Action is a requested action and its decision.
type Action struct {
	ID, BusinessKey, Process  string
	Version                   int64
	Step, Key, Tool, Activity string
	Args                      map[string]any
	Revision                  int64
	Rule                      int
	Status, Reason            string
	CandidateGroups           []string
	CandidateUsers            []string
	Requested                 time.Time
	Decided                   *time.Time `json:",omitempty"`
	Decider, Note             string
}

// ActionDecision approves or rejects a pending action.
type ActionDecision struct {
	Approve *bool
	Reason  string
}

const maxActionArgs = 16 << 10

// parkLimit is how long a parked job may wait before it is released anyway,
// to ask again.
const parkLimit = 30 * 24 * time.Hour

// ParkJob releases the job of an agent that asked for an action still
// awaiting approval, so that no worker is held while people decide. The
// lease ends and the attempt is not a failure. When the action is decided
// the job becomes claimable again, and the agent, run afresh, finds its
// decision under the same key. It is a conflict when the action was
// decided already: ask again with WaitAction.
func (e *Engine) ParkJob(ctx context.Context, t, id string, c Command, key string) error {
	if c.Step == "" || c.Lease == "" || key == "" {
		return fmt.Errorf("step, revision, lease and key required")
	}
	key, err := e.visitKey(ctx, t, id, c.Step, key)
	if err != nil {
		return err
	}
	c.ParkKey = key
	_, err = e.change(ctx, t, Instance{ID: id}, "park", c)
	return err
}

// unpark makes a parked job claimable once its action has been decided.
// Decisions call it, and Tick again for any that missed it.
func (e *Engine) unpark(ctx context.Context, t, id, step string, revision int64) error {
	_, err := e.change(ctx, t, Instance{ID: id}, "unpark", Command{Step: step, Revision: revision})
	if errors.Is(err, ErrConflict) {
		return nil // not parked, or already released
	}
	return err
}

// visitKey scopes an action key to one visit of a step. A flow that loops
// back runs a step again; a decision made on an earlier visit must not
// answer the same key on a later one. The first visit keeps the plain key.
func (e *Engine) visitKey(ctx context.Context, t, id, step, key string) (string, error) {
	i, err := e.Get(ctx, t, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrConflict
		}
		return "", err
	}
	if n := i.visit(step); n > 1 {
		return key + "@" + strconv.Itoa(n), nil
	}
	return key, nil
}

// Final reports whether the agent may stop waiting.
func (a Action) Final() bool { return a.Status != ActionPending }

// Permitted reports whether the agent may go ahead.
func (a Action) Permitted() bool { return a.Status == ActionAllowed || a.Status == ActionApproved }

// RequestAction applies the action rules of the job's step to a tool call
// the agent holding the lease wants to make, and records the decision. An
// approve rule leaves it pending until a candidate decides; the agent
// waits with WaitAction. The same key with the same tool and arguments
// returns the earlier decision; with others it is a conflict.
func (e *Engine) RequestAction(ctx context.Context, t, id string, c Command, r ActionRequest) (Action, error) {
	var out Action
	r.Key, r.Tool = strings.TrimSpace(r.Key), strings.TrimSpace(r.Tool)
	if c.Step == "" || c.Lease == "" {
		return out, fmt.Errorf("step, revision and lease required")
	}
	if r.Key == "" || len(r.Key) > maxActivityText || r.Tool == "" || len(r.Tool) > maxActivityText || len(r.Activity) > maxActivityText {
		return out, fmt.Errorf("key and tool (1–%d bytes) required", maxActivityText)
	}
	if r.Args == nil {
		r.Args = map[string]any{}
	}
	args, err := json.Marshal(r.Args)
	if err != nil || len(args) > maxActionArgs {
		return out, fmt.Errorf("args must be a JSON object up to %d bytes", maxActionArgs)
	}
	// An agent over budget gets no more approvals; its job stops here.
	if err := e.enforceBudget(ctx, t, id, c); err != nil {
		return out, err
	}
	if r.Key, err = e.visitKey(ctx, t, id, c.Step, r.Key); err != nil {
		return out, err
	}
	err = pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		if err := gate(ctx, tx, t, "action"); err != nil {
			return err
		}
		if err := leaseHeld(ctx, tx, t, id, c); err != nil {
			return err
		}
		existing, err := readAction(tx.QueryRow(ctx, actionSelect+" WHERE a.tenant=$1 AND a.id=$2 AND a.step=$3 AND a.key=$4 FOR UPDATE OF a", t, id, c.Step, r.Key))
		if err == nil {
			var same bool
			if err := tx.QueryRow(ctx, "SELECT args=$1::jsonb FROM orvex_actions WHERE tenant=$2 AND id=$3 AND step=$4 AND key=$5", args, t, id, c.Step, r.Key).Scan(&same); err != nil {
				return err
			}
			if existing.Tool != r.Tool || !same {
				return fmt.Errorf("%w: key %s was used for another tool or other arguments", ErrConflict, r.Key)
			}
			out = existing
			return gateActivity(ctx, tx, t, id, c, out, r.Activity)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		i, err := read(tx.QueryRow(ctx, "SELECT snapshot FROM orvex_instances WHERE tenant=$1 AND id=$2", t, id))
		if err != nil {
			return err
		}
		d, err := e.Definition(ctx, t, i.Version)
		if err != nil {
			return err
		}
		p, err := d.of(i).program()
		if err != nil {
			return err
		}
		vars := map[string]any{"now": time.Now().Unix()}
		for k, v := range i.Variables {
			vars[k] = v
		}
		// Decode the arguments as the HTTP API does: whole numbers as int64.
		var decoded map[string]any
		dec := json.NewDecoder(bytes.NewReader(args))
		dec.UseNumber()
		if err := dec.Decode(&decoded); err != nil {
			return err
		}
		var v verify.Verdict
		if r.review != nil {
			v = verify.Verdict{Rule: -1, Decision: verify.ActionApprove, Reason: r.review.reason, CandidateGroups: r.review.groups, CandidateUsers: r.review.users}
		} else if v, err = p.Action(ctx, base(c.Step), r.Tool, decoded, vars); err != nil {
			return err
		}
		status := map[string]string{verify.ActionAllow: ActionAllowed, verify.ActionDeny: ActionDenied, verify.ActionApprove: ActionPending}[v.Decision]
		groups, users := v.CandidateGroups, v.CandidateUsers
		if groups == nil {
			groups = []string{}
		}
		if users == nil {
			users = []string{}
		}
		decided := "NULL"
		if status != ActionPending {
			decided = "clock_timestamp()"
		}
		stored := maps.Clone(i.Variables)
		if stored == nil {
			stored = map[string]any{}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO orvex_actions(tenant,id,step,key,revision,tool,args,activity,rule,status,reason,candidate_groups,candidate_users,vars,decided)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,`+decided+`)`,
			t, id, c.Step, r.Key, c.Revision, r.Tool, args, r.Activity, v.Rule, status, v.Reason, groups, users, stored); err != nil {
			return err
		}
		out, err = readAction(tx.QueryRow(ctx, actionSelect+" WHERE a.tenant=$1 AND a.id=$2 AND a.step=$3 AND a.key=$4", t, id, c.Step, r.Key))
		if err != nil {
			return err
		}
		return gateActivity(ctx, tx, t, id, c, out, r.Activity)
	})
	return out, err
}

// WaitAction returns once the action is no longer pending, or after wait
// (at most 30 seconds) with the action still pending. The caller must
// still hold the job lease.
func (e *Engine) WaitAction(ctx context.Context, t, id string, c Command, key string, wait time.Duration) (Action, error) {
	wait = min(max(wait, 0), 30*time.Second)
	deadline := time.Now().Add(wait)
	key, err := e.visitKey(ctx, t, id, c.Step, key)
	if err != nil {
		return Action{}, err
	}
	for {
		var a Action
		err := pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
			if err := leaseHeld(ctx, tx, t, id, c); err != nil {
				return err
			}
			var err error
			a, err = readAction(tx.QueryRow(ctx, actionSelect+" WHERE a.tenant=$1 AND a.id=$2 AND a.step=$3 AND a.key=$4", t, id, c.Step, key))
			if err != nil {
				return err
			}
			// Show the outcome under the attempt that waits for it.
			return gateActivity(ctx, tx, t, id, c, a, a.Activity)
		})
		if err != nil || a.Final() || !time.Now().Before(deadline) {
			return a, err
		}
		select {
		case <-ctx.Done():
			return a, ctx.Err()
		case <-time.After(min(500*time.Millisecond, time.Until(deadline))):
		}
	}
}

// DecideAction approves or rejects a pending action. Only a candidate of
// the deciding rule may decide, or a supervisor.
func (e *Engine) DecideAction(ctx context.Context, t, id, step, key string, d ActionDecision) (Action, error) {
	var out Action
	actor, _ := Caller(ctx)
	d.Reason = strings.TrimSpace(d.Reason)
	if actor == "" || d.Approve == nil || d.Reason == "" || len(d.Reason) > 4096 {
		return out, fmt.Errorf("decider, decision and reason (up to 4096 bytes) required")
	}
	err := pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		if err := gate(ctx, tx, t, "action"); err != nil {
			return err
		}
		a, err := readAction(tx.QueryRow(ctx, actionSelect+" WHERE a.tenant=$1 AND a.id=$2 AND a.step=$3 AND a.key=$4 FOR UPDATE OF a", t, id, step, key))
		if err != nil {
			return err
		}
		supervisor, _ := ctx.Value(supervisorKey{}).(bool)
		if a.Status != ActionPending || !supervisor && !eligible(ctx, Wait{CandidateGroups: a.CandidateGroups, CandidateUsers: a.CandidateUsers}) {
			return fmt.Errorf("%w: the action is not pending or you are not one of its candidates", ErrConflict)
		}
		status := ActionRejected
		if *d.Approve {
			status = ActionApproved
		}
		if _, err := tx.Exec(ctx, `UPDATE orvex_actions SET status=$5,decided=clock_timestamp(),decider=$6,note=$7
 WHERE tenant=$1 AND id=$2 AND step=$3 AND key=$4`, t, id, step, key, status, actor, d.Reason); err != nil {
			return err
		}
		out, err = readAction(tx.QueryRow(ctx, actionSelect+" WHERE a.tenant=$1 AND a.id=$2 AND a.step=$3 AND a.key=$4", t, id, step, key))
		if err != nil {
			return err
		}
		// Finish the gate rows of every attempt that showed this action.
		errText := ""
		if !*d.Approve {
			errText = "rejected by " + actor + ": " + d.Reason
		}
		_, err = tx.Exec(ctx, `UPDATE orvex_activities SET status=$5,finished=clock_timestamp(),error=$9,
 attributes=attributes||jsonb_build_object('status',$6::text,'decider',$7::text,'note',$8::text),seq=nextval('orvex_activity_seq')
 WHERE tenant=$1 AND id=$2 AND step=$3 AND activity=$4 AND status='running'`,
			t, id, step, "gate:"+key, map[bool]string{true: "ok", false: "error"}[*d.Approve], status, actor, d.Reason, errText)
		return err
	})
	if err != nil {
		return out, err
	}
	// A job parked on this action goes back to the workers.
	if i, err := e.Get(ctx, t, id); err == nil {
		for _, w := range i.Waits {
			if w.Step == step && w.Status == "retry" && w.Parked == key {
				if err := e.unpark(ctx, t, id, step, w.Revision); err != nil {
					return out, err
				}
			}
		}
	}
	return out, nil
}

// PendingActions lists the pending actions the caller may decide.
func (e *Engine) PendingActions(ctx context.Context, t string) ([]Action, error) {
	rows, err := e.db.Query(ctx, actionSelect+" WHERE a.tenant=$1 AND a.status='pending' ORDER BY a.requested LIMIT 500", t)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Action, error) { return readAction(r) })
	if err != nil {
		return nil, err
	}
	supervisor, _ := ctx.Value(supervisorKey{}).(bool)
	out := []Action{}
	for _, a := range all {
		if supervisor || eligible(ctx, Wait{CandidateGroups: a.CandidateGroups, CandidateUsers: a.CandidateUsers}) {
			out = append(out, a)
		}
	}
	return out, nil
}

// InstanceActions lists every action requested in an instance.
func (e *Engine) InstanceActions(ctx context.Context, t, id string) ([]Action, error) {
	if _, err := e.Get(ctx, t, id); err != nil {
		return nil, err
	}
	rows, err := e.db.Query(ctx, actionSelect+" WHERE a.tenant=$1 AND a.id=$2 ORDER BY a.requested", t, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Action, error) { return readAction(r) })
}

const actionSelect = `SELECT a.id,i.business_key,i.process,i.version,a.step,a.key,a.tool,a.activity,a.args,a.revision,a.rule,a.status,a.reason,
 a.candidate_groups,a.candidate_users,a.requested,a.decided,a.decider,a.note
 FROM orvex_actions a JOIN orvex_instances i USING(tenant,id)`

func readAction(r pgx.Row) (Action, error) {
	var a Action
	var args []byte
	err := r.Scan(&a.ID, &a.BusinessKey, &a.Process, &a.Version, &a.Step, &a.Key, &a.Tool, &a.Activity, &args, &a.Revision, &a.Rule,
		&a.Status, &a.Reason, &a.CandidateGroups, &a.CandidateUsers, &a.Requested, &a.Decided, &a.Decider, &a.Note)
	if err != nil {
		return a, err
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.UseNumber()
	if err := dec.Decode(&a.Args); err != nil {
		return a, err
	}
	for k, v := range a.Args {
		if n, ok := v.(json.Number); ok {
			if x, err := n.Int64(); err == nil {
				a.Args[k] = x
			}
		}
	}
	return a, nil
}

// gateActivity shows a decision in the Agent tab of the attempt that
// asked, beneath the activity it names when that exists. It adds the row
// once per attempt and leaves it running while the action is pending.
func gateActivity(ctx context.Context, tx pgx.Tx, t, id string, c Command, a Action, parent string) error {
	if parent != "" {
		var known bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM orvex_activities WHERE tenant=$1 AND id=$2 AND step=$3 AND revision=$4 AND activity=$5)",
			t, id, c.Step, c.Revision, parent).Scan(&known); err != nil {
			return err
		}
		if !known {
			parent = ""
		}
	}
	status := map[string]string{ActionAllowed: "ok", ActionApproved: "ok", ActionDenied: "error", ActionRejected: "error", ActionPending: "running"}[a.Status]
	attrs, err := json.Marshal(map[string]any{"status": a.Status, "rule": a.Rule, "reason": a.Reason, "decider": a.Decider, "note": a.Note})
	if err != nil {
		return err
	}
	var finished *time.Time
	if a.Final() {
		now := time.Now()
		finished = &now
		if a.Decided != nil {
			finished = a.Decided
		}
	}
	errText := ""
	if status == "error" {
		errText = a.Status + ": " + a.Reason
		if a.Note != "" {
			errText = a.Status + " by " + a.Decider + ": " + a.Note
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO orvex_activities(tenant,id,step,revision,activity,parent,kind,name,status,started,finished,attributes,error)
 VALUES($1,$2,$3,$4,$5,$6,'gate',$7,$8,$9,$10,$11,$12)
 ON CONFLICT (tenant,id,step,revision,activity) DO UPDATE SET status=EXCLUDED.status,finished=EXCLUDED.finished,
 attributes=EXCLUDED.attributes,error=EXCLUDED.error,seq=nextval('orvex_activity_seq')
 WHERE orvex_activities.status='running' AND EXCLUDED.status<>'running'`,
		t, id, c.Step, c.Revision, "gate:"+a.Key, parent, a.Tool, status, a.Requested, finished, attrs, errText)
	return err
}
