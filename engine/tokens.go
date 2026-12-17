package engine

import (
	"context"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Wait struct {
	Step, Status, Worker, Failure, Assignee string
	Failures, MaxAttempts                   int
	Due                                     *time.Time
	Revision                                int64
	Input                                   map[string]any
	Form                                    map[string]string
	CandidateGroups, CandidateUsers         []string `json:",omitempty"`
	// Claimed marks an assignee taken from the candidate pool, which may be
	// released again. A definition assignee without candidates cannot.
	Claimed bool `json:",omitempty"`
	// Correlation is the key a message must carry; Worker holds its name.
	Correlation string `json:",omitempty"`
	// Deadline is when an attached boundary timer interrupts the wait.
	Deadline *time.Time `json:",omitempty"`
	// Race names the event-based gateway this wait competes under. The
	// first wait of a race to fire removes the others.
	Race string `json:",omitempty"`
	// Scope names the subprocess, or the process, whose event this wait
	// listens for. It ends with the scope.
	Scope string `json:",omitempty"`
}

func (i *Instance) selectWait(w Wait) {
	i.Step, i.Status, i.Worker, i.Failure = w.Step, w.Status, w.Worker, w.Failure
	i.Failures, i.MaxAttempts, i.Due = w.Failures, w.MaxAttempts, w.Due
	i.Assignee, i.Form, i.Input = w.Assignee, w.Form, w.Input
	i.CandidateGroups, i.CandidateUsers, i.Claimed = w.CandidateGroups, w.CandidateUsers, w.Claimed
	i.Correlation, i.Deadline, i.Race = w.Correlation, w.Deadline, w.Race
}
func (i Instance) wait() Wait {
	return Wait{Step: i.Step, Status: i.Status, Worker: i.Worker, Failure: i.Failure, Assignee: i.Assignee,
		Failures: i.Failures, MaxAttempts: i.MaxAttempts, Due: i.Due, Revision: i.Revision + 1, Input: i.Input, Form: i.Form,
		CandidateGroups: i.CandidateGroups, CandidateUsers: i.CandidateUsers, Claimed: i.Claimed, Correlation: i.Correlation, Deadline: i.Deadline, Race: i.Race,
		Scope: i.focused.Scope}
}
func (i *Instance) focus(step string, revision int64) error {
	for k, w := range i.Waits {
		if step != "" && step != w.Step || step == "" && len(i.Waits) != 1 {
			continue
		}
		if revision != w.Revision && revision != i.Revision {
			return ErrConflict
		}
		i.selectWait(w)
		i.focused = w
		i.Handled = w.Step
		i.Waits = slices.Delete(i.Waits, k, k+1)
		return nil
	}
	return ErrConflict
}
func (i *Instance) summary() {
	if len(i.Waits) == 0 {
		return
	}
	// Prefer work over the event subscriptions of scopes.
	w := i.Waits[0]
	for _, x := range i.Waits {
		if w.Scope != "" && x.Scope == "" {
			w = x
		}
	}
	for _, x := range i.Waits {
		if x.Status == "incident" {
			w = x
			break
		}
	}
	i.selectWait(w)
}
func (i Instance) syncWaits(ctx context.Context, tx pgx.Tx, t string) error {
	if i.Status == "cancelled" {
		_, err := tx.Exec(ctx, "DELETE FROM orvex_waits WHERE tenant=$1 AND id=$2", t, i.ID)
		return err
	}
	if i.kept != "" {
		// The task keeps its row, lease and revision; only the timer ends.
		if _, err := tx.Exec(ctx, "UPDATE orvex_waits SET deadline=NULL WHERE tenant=$1 AND id=$2 AND step=$3", t, i.ID, i.kept); err != nil {
			return err
		}
	} else if i.Handled != "" {
		if _, err := tx.Exec(ctx, "DELETE FROM orvex_waits WHERE tenant=$1 AND id=$2 AND step=$3", t, i.ID, i.Handled); err != nil {
			return err
		}
	}
	// Waits dropped from the snapshot, such as the losers of a race.
	steps := []string{}
	for _, w := range i.Waits {
		steps = append(steps, w.Step)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM orvex_waits WHERE tenant=$1 AND id=$2 AND NOT step=ANY($3)", t, i.ID, steps); err != nil {
		return err
	}
	for _, w := range i.Waits {
		if w.Revision != i.Revision {
			continue
		}
		if _, err := tx.Exec(ctx, "INSERT INTO orvex_waits(tenant,id,step,revision,status,worker,due,assignee,candidate_groups,candidate_users,correlation,deadline) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)",
			t, i.ID, w.Step, w.Revision, w.Status, w.Worker, w.Due, w.Assignee, names(w.CandidateGroups), names(w.CandidateUsers), w.Correlation, w.Deadline); err != nil {
			return err
		}
	}
	return nil
}
func (i *Instance) advance(ctx context.Context, d Definition, output map[string]any, now time.Time) error {
	p, err := d.program()
	if err != nil {
		return err
	}
	if i.Branches == nil {
		i.Branches = verify.Branches{}
	}
	queue := []string{p.Plan().Steps[0].ID}
	// open subscribes to the events of a scope as it is entered.
	open := func(scope string, local map[string]any) error {
		for _, e := range p.Events(scope) {
			w, err := newWait(p, e, local, now, i.Revision+1)
			if err != nil {
				return err
			}
			w.Scope = scope
			i.Waits = append(i.Waits, w)
		}
		return nil
	}
	if i.Revision == 0 {
		i.Variables, err = verify.Values(output, p.Types)
		if err == nil {
			err = open(p.Process(), i.Variables)
		}
	} else {
		s := p.Step(i.Step)
		if s == nil {
			return ErrConflict
		}
		queue = s.Next
		if i.Race != "" {
			// This event won its race: drop the other waits of the gateway.
			i.Waits = slices.DeleteFunc(i.Waits, func(w Wait) bool { return w.Race == i.Race })
			i.Path = append(i.Path, s.ID)
			i.Decisions = append(i.Decisions, p.Route(i.Race, s.ID))
			i.Race = ""
		}
		if i.Action == "timeout" {
			// The boundary timer interrupts the step without its output.
			b := p.Step(s.Boundary)
			if b == nil {
				return ErrConflict
			}
			queue = []string{s.Boundary}
			if b.NonInterrupting {
				// The task keeps waiting, without its deadline.
				w := i.focused
				w.Deadline = nil
				i.Waits = append(i.Waits, w)
				i.kept = w.Step
			}
		} else if scope := p.EventScope(s.ID); scope != "" {
			// A scope event fired. An interrupting one ends everything still
			// running in the scope, its other events included. One that does
			// not interrupt fires once per scope, like the side paths of
			// task timers: a step holds one wait at a time.
			i.Path = append(i.Path, s.ID)
			if !s.NonInterrupting {
				i.Waits = slices.DeleteFunc(i.Waits, func(w Wait) bool { return w.Scope == scope || p.Within(w.Step, scope) })
				for id := range i.Arrivals {
					if p.Within(id, scope) {
						delete(i.Arrivals, id)
					}
				}
				if i.Status != "timer" && i.Action != "replay" {
					i.Variables, err = p.Commit(s, i.Variables, output, i.Branches)
				}
			}
		} else if i.Status != "timer" && i.Action != "replay" {
			i.Variables, err = p.Commit(s, i.Variables, output, i.Branches)
		}
	}
	if err != nil {
		return err
	}
	i.Assignee = ""
	i.CandidateGroups, i.CandidateUsers, i.Claimed, i.Correlation = nil, nil, false, ""
	i.Deadline = nil
	i.Form = nil
	i.Input = nil
	i.Failures, i.MaxAttempts, i.Failure = 0, 0, ""
	i.Due = nil
	i.Worker = ""
	if i.Arrivals == nil {
		i.Arrivals = map[string]int{}
	}

	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		s := p.Step(id)
		if s == nil {
			return fmt.Errorf("unknown step %q", id)
		}
		if s.Kind == "parallelGateway" && p.Degree[id] > 1 {
			i.Arrivals[id]++
			if i.Arrivals[id] < p.Degree[id] {
				continue
			}
			delete(i.Arrivals, id)
		}
		local := p.Enter(s, i.Variables, i.Branches)
		i.Path = append(i.Path, id)
		if scope := p.Opens(id); scope != "" {
			if err := open(scope, local); err != nil {
				return err
			}
		}
		if scope := p.Closes(id); scope != "" {
			i.Waits = slices.DeleteFunc(i.Waits, func(w Wait) bool { return w.Scope == scope })
		}
		switch s.Kind {
		case "endEvent":
			i.Status = "completed"
			i.Step = id
		case "userTask", "serviceTask", "timer", "message":
			w, err := newWait(p, s, local, now, i.Revision+1)
			if err != nil {
				return err
			}
			i.Waits = append(i.Waits, w)
		case "eventBasedGateway":
			// Every catch event waits at once; the first to fire wins.
			for _, id := range s.Next {
				target := p.Step(id)
				w, err := newWait(p, target, p.Enter(target, i.Variables, i.Branches), now, i.Revision+1)
				if err != nil {
					return err
				}
				w.Race = s.ID
				i.Waits = append(i.Waits, w)
			}
		case "businessRuleTask":
			// A decision table runs at once and writes its results.
			out, rule, err := p.Decide(ctx, id, local, now.Unix())
			if err != nil {
				return err
			}
			i.Decisions = append(i.Decisions, rule)
			if i.Variables, err = p.Commit(s, i.Variables, out, i.Branches); err != nil {
				return fmt.Errorf("%s: %w", id, err)
			}
			queue = append(queue, s.Next...)
		case "exclusiveGateway":
			vars := maps.Clone(local)
			if vars == nil {
				// Replayed snapshots without variables decode as nil.
				vars = map[string]any{}
			}
			vars["now"] = now.Unix()
			next, decision, err := p.Next(ctx, id, vars)
			if err != nil {
				return err
			}
			if decision != "" {
				i.Decisions = append(i.Decisions, decision)
			}
			queue = append(queue, next)
		default:
			queue = append(queue, s.Next...)
		}
	}
	// Subscriptions alone do not keep an instance running.
	if len(i.Arrivals) == 0 && !slices.ContainsFunc(i.Waits, func(w Wait) bool { return w.Scope == "" }) {
		i.Waits = nil
	}
	if len(i.Waits) == 0 && (len(i.Arrivals) > 0 || i.Status != "completed") {
		return fmt.Errorf("incomplete join or no reachable wait")
	}
	i.summary()
	return nil
}
func newWait(p verify.Program, s *ir.Step, local map[string]any, now time.Time, revision int64) (Wait, error) {
	w := Wait{Step: s.ID, Status: "human", Revision: revision, Form: s.Form}
	var err error
	if b := p.Step(s.Boundary); b != nil {
		deadline := now.Add(time.Duration(b.Seconds) * time.Second)
		w.Deadline = &deadline
	}
	switch s.Kind {
	case "message", "boundaryMessage":
		w.Status, w.Worker = "message", s.Message
		w.Correlation, err = verify.Correlation(s, local)
	case "timer", "boundaryTimer":
		due := now.Add(time.Duration(s.Seconds) * time.Second)
		w.Status = "timer"
		w.Due = &due
	default:
		w.Input, w.Assignee, err = verify.Input(s, local)
		if err != nil {
			return w, fmt.Errorf("%s: %w", s.ID, err)
		}
		w.CandidateGroups, w.CandidateUsers = s.CandidateGroups, s.CandidateUsers
		if s.Kind == "serviceTask" {
			w.Status = "job"
			w.Worker = s.Worker
			w.MaxAttempts = 3
			if s.Retries != "" {
				n, _ := strconv.Atoi(s.Retries)
				w.MaxAttempts = max(1, n)
			}
		}
	}
	return w, err
}

func (i Instance) taskView(step string) (Instance, error) {
	for _, w := range i.Waits {
		if w.Step != step {
			continue
		}
		i.selectWait(w)
		i.Revision = w.Revision
		i.Variables = w.Input
		i.Waits = nil
		i.Arrivals = nil
		i.Branches = nil
		return i, nil
	}
	return Instance{}, ErrConflict
}
func names(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// eligible reports whether the caller may view and complete a user task.
// An assignee owns the task. Otherwise candidates restrict the open pool,
// and a task without candidates stays open to every approver.
func eligible(ctx context.Context, w Wait) bool {
	actor, _ := ctx.Value(actorKey{}).(string)
	if w.Assignee != "" {
		return actor == w.Assignee
	}
	if len(w.CandidateGroups) == 0 && len(w.CandidateUsers) == 0 {
		return true
	}
	g, _ := ctx.Value(groupsKey{}).(membership)
	if g.all || actor != "" && slices.Contains(w.CandidateUsers, actor) {
		return true
	}
	for _, name := range g.names {
		if slices.Contains(w.CandidateGroups, name) {
			return true
		}
	}
	return false
}

// reassign applies claim, unclaim or assign to the focused user task.
func (i *Instance) reassign(ctx context.Context, action, target string) error {
	actor, _ := ctx.Value(actorKey{}).(string)
	supervisor, _ := ctx.Value(supervisorKey{}).(bool)
	pool := len(i.CandidateGroups) > 0 || len(i.CandidateUsers) > 0
	if i.Status != "human" {
		return ErrConflict
	}
	switch action {
	case "claim":
		if actor == "" || i.Assignee != "" || !eligible(ctx, i.wait()) {
			return ErrConflict
		}
		i.Assignee, i.Claimed = actor, true
	case "unclaim":
		if i.Assignee == "" || !(i.Claimed || pool) || (i.Assignee != actor && !supervisor) {
			return ErrConflict
		}
		i.Assignee, i.Claimed = "", false
	case "assign":
		target = strings.TrimSpace(target)
		if target == "" || len(target) > 512 {
			return fmt.Errorf("assignee required")
		}
		if !supervisor && (i.Assignee == "" || i.Assignee != actor) {
			return ErrConflict
		}
		// The new owner may return a pooled or claimed task to the pool.
		i.Assignee, i.Claimed = target, i.Claimed || pool
	default:
		return ErrConflict
	}
	return nil
}
