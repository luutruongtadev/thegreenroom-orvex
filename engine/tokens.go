package engine

import (
	"context"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
	"maps"
	"slices"
	"strconv"
	"time"
)

type Wait struct {
	Step, Status, Worker, Failure, Assignee string
	Failures, MaxAttempts                   int
	Due                                     *time.Time
	Revision                                int64
	Input                                   map[string]any
	Form                                    map[string]string
}

func (i *Instance) selectWait(w Wait) {
	i.Step, i.Status, i.Worker, i.Failure = w.Step, w.Status, w.Worker, w.Failure
	i.Failures, i.MaxAttempts, i.Due = w.Failures, w.MaxAttempts, w.Due
	i.Assignee, i.Form, i.Input = w.Assignee, w.Form, w.Input
}
func (i Instance) wait() Wait {
	return Wait{i.Step, i.Status, i.Worker, i.Failure, i.Assignee, i.Failures, i.MaxAttempts, i.Due, i.Revision + 1, i.Input, i.Form}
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
	w := i.Waits[0]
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
	if i.Handled != "" {
		if _, err := tx.Exec(ctx, "DELETE FROM orvex_waits WHERE tenant=$1 AND id=$2 AND step=$3", t, i.ID, i.Handled); err != nil {
			return err
		}
	}
	for _, w := range i.Waits {
		if w.Revision != i.Revision {
			continue
		}
		if _, err := tx.Exec(ctx, "INSERT INTO orvex_waits(tenant,id,step,revision,status,worker,due,assignee) VALUES($1,$2,$3,$4,$5,$6,$7,$8)", t, i.ID, w.Step, w.Revision, w.Status, w.Worker, w.Due, w.Assignee); err != nil {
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
	if i.Revision == 0 {
		i.Variables, err = verify.Values(output, p.Types)
	} else {
		s := p.Step(i.Step)
		if s == nil {
			return ErrConflict
		}
		queue = s.Next
		if i.Status != "timer" && i.Action != "replay" {
			i.Variables, err = p.Commit(s, i.Variables, output, i.Branches)
		}
	}
	if err != nil {
		return err
	}
	i.Assignee = ""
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
		switch s.Kind {
		case "endEvent":
			i.Status = "completed"
			i.Step = id
		case "userTask", "serviceTask", "timer":
			w := Wait{Step: id, Status: "human", Revision: i.Revision + 1, Form: s.Form}
			if s.Kind == "timer" {
				due := now.Add(time.Duration(s.Seconds) * time.Second)
				w.Status = "timer"
				w.Due = &due
			} else {
				w.Input, w.Assignee, err = verify.Input(s, local)
				if err != nil {
					return fmt.Errorf("%s: %w", id, err)
				}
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
			i.Waits = append(i.Waits, w)
		case "exclusiveGateway":
			vars := maps.Clone(local)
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
	if len(i.Waits) == 0 && (len(i.Arrivals) > 0 || i.Status != "completed") {
		return fmt.Errorf("incomplete join or no reachable wait")
	}
	i.summary()
	return nil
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
func canAct(ctx context.Context, assignee string) bool {
	actor, _ := ctx.Value(actorKey{}).(string)
	return assignee == "" || actor == assignee
}
