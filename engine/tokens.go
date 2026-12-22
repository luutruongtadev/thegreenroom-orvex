package engine

import (
	"context"
	"errors"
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
	// Parked is the key of the agent action whose approval a released job
	// waits for. The job is claimable again once it is decided.
	Parked string `json:",omitempty"`
	// Halted is the status a wait had before the engine halted it as an
	// incident. Resolving puts it back.
	Halted string `json:",omitempty"`
}

func (i *Instance) selectWait(w Wait) {
	i.Step, i.Status, i.Worker, i.Failure = w.Step, w.Status, w.Worker, w.Failure
	i.Failures, i.MaxAttempts, i.Due = w.Failures, w.MaxAttempts, w.Due
	i.Assignee, i.Form, i.Input = w.Assignee, w.Form, w.Input
	i.CandidateGroups, i.CandidateUsers, i.Claimed = w.CandidateGroups, w.CandidateUsers, w.Claimed
	i.Correlation, i.Deadline, i.Race, i.Parked, i.Halted = w.Correlation, w.Deadline, w.Race, w.Parked, w.Halted
}
func (i Instance) wait() Wait {
	return Wait{Step: i.Step, Status: i.Status, Worker: i.Worker, Failure: i.Failure, Assignee: i.Assignee,
		Failures: i.Failures, MaxAttempts: i.MaxAttempts, Due: i.Due, Revision: i.Revision + 1, Input: i.Input, Form: i.Form,
		CandidateGroups: i.CandidateGroups, CandidateUsers: i.CandidateUsers, Claimed: i.Claimed, Correlation: i.Correlation, Deadline: i.Deadline, Race: i.Race,
		Scope: i.focused.Scope, Parked: i.Parked, Halted: i.Halted}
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
		// Also when an error ended the instance, see abort.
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
	// Waits dropped from the snapshot, such as the losers of a race, and
	// waits a loop replaced with a new one for the same step.
	steps, revisions := []string{}, []int64{}
	for _, w := range i.Waits {
		steps = append(steps, w.Step)
		revisions = append(revisions, w.Revision)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM orvex_waits WHERE tenant=$1 AND id=$2
 AND (step, revision) NOT IN (SELECT * FROM unnest($3::text[], $4::bigint[]))`, t, i.ID, steps, revisions); err != nil {
		return err
	}
	for _, w := range i.Waits {
		if w.Revision != i.Revision {
			continue
		}
		if _, err := tx.Exec(ctx, "INSERT INTO orvex_waits(tenant,id,step,revision,status,worker,due,assignee,candidate_groups,candidate_users,correlation,deadline,halted) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)",
			t, i.ID, w.Step, w.Revision, w.Status, w.Worker, w.Due, w.Assignee, names(w.CandidateGroups), names(w.CandidateUsers), w.Correlation, w.Deadline, w.Halted != ""); err != nil {
			return err
		}
	}
	return nil
}

// Steps of a side path started by a repeated non-interrupting event carry
// a token suffix, "Note#3", so that several runs of the same path wait at
// once. Suffixes nest: a token belongs to every scope entered under a
// prefix of its suffix.
func base(token string) string {
	id, _, _ := strings.Cut(token, "#")
	return id
}
func suffix(token string) string { return token[len(base(token)):] }
func under(token, prefix string) bool {
	s := suffix(token)
	return s == prefix || strings.HasPrefix(s, prefix+"#")
}
func tokens(ids []string, suf string) []string {
	out := make([]string, len(ids))
	for k, id := range ids {
		out[k] = id + suf
	}
	return out
}

// visit reports how many times the flow has entered the step of token,
// counting the current entry: 1 unless the flow looped back to it.
func (i Instance) visit(token string) int {
	n := 0
	for _, id := range i.Path {
		if id == base(token) {
			n++
		}
	}
	return max(n, 1)
}

// Visit reports which entry of its step the instance's current job is.
func (i Instance) Visit() int { return i.visit(i.Step) }

// reachable reports whether a token other than the one held at the inclusive
// join token could still arrive there: a step waiting, a scope exit held
// back, or another join, from which the flows lead to it.
func (i *Instance) reachable(p verify.Program, token string) bool {
	target, suf := base(token), suffix(token)
	var queue []string
	for _, w := range i.Waits {
		step := i.origin(w.Step)
		if body, _, ok := repeated(step); ok {
			step = body
		}
		if w.Scope == "" && suffix(step) == suf {
			queue = append(queue, base(step))
		}
	}
	for _, d := range i.Deferred {
		if suffix(d) == suf {
			queue = append(queue, base(d))
		}
	}
	for k := range i.Arrivals {
		if k != token && suffix(k) == suf {
			queue = append(queue, base(k))
		}
	}
	seen := map[string]bool{}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if id == target {
			return true
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		if s := p.Step(id); s != nil {
			queue = append(queue, s.Next...)
			if s.Boundary != "" {
				queue = append(queue, s.Boundary)
			}
		}
	}
	return false
}

// maxMoves bounds the steps one transition may pass without waiting.
const maxMoves = 10000

func (i *Instance) advance(ctx context.Context, d Definition, output map[string]any, now time.Time) error {
	p, err := d.program()
	if err != nil {
		return err
	}
	return i.advanceProgram(ctx, p, output, now)
}
func (i *Instance) advanceProgram(ctx context.Context, p verify.Program, output map[string]any, now time.Time) error {
	var err error
	p = p.At(now.Unix())
	if i.Branches == nil {
		i.Branches = verify.Branches{}
	}
	queue := []string{p.Plan().Steps[0].ID}
	// ended marks an end event passed before the walk below.
	ended := false
	// open subscribes to the events of a scope as it is entered.
	open := func(scope, suf string, local map[string]any) error {
		for _, e := range p.Events(scope) {
			if e.Raised() {
				i.Catching = append(i.Catching, e.ID+suf)
				continue
			}
			w, err := newWait(p, e, local, now, i.Revision+1)
			if err != nil {
				return err
			}
			w.Step, w.Scope = e.ID+suf, scope+suf
			i.Waits = append(i.Waits, w)
		}
		return nil
	}
	// within reports whether a wait or join belongs to one entry of a scope.
	within := func(token, scope, suf string) bool {
		return under(token, suf) && p.Within(base(token), scope)
	}
	// leave ends the subscriptions of one entry of a scope.
	leave := func(scope string) {
		i.Waits = slices.DeleteFunc(i.Waits, func(w Wait) bool { return w.Scope == scope })
		i.Catching = slices.DeleteFunc(i.Catching, func(c string) bool { return p.EventScope(base(c))+suffix(c) == scope })
		// Entering the scope again, as a loop does, starts its events afresh.
		for k := range i.Fired {
			if under(k, suffix(scope)) && p.EventScope(base(k)) == base(scope) {
				delete(i.Fired, k)
			}
		}
	}
	// drop ends what runs at the tokens inside, and the waits and events
	// also names.
	drop := func(inside func(token string) bool, also func(event, scope string) bool) {
		waiting := slices.Clone(i.Undoing)
		origin := func(token string) string {
			for _, u := range waiting {
				if u.Handler == token {
					return u.Throw
				}
			}
			return token
		}
		i.Waits = slices.DeleteFunc(i.Waits, func(w Wait) bool {
			return inside(origin(w.Step)) || w.Scope != "" && also(base(w.Step), w.Scope)
		})
		i.Catching = slices.DeleteFunc(i.Catching, func(c string) bool {
			return inside(c) || also(base(c), p.EventScope(base(c))+suffix(c))
		})
		i.Undoing = slices.DeleteFunc(i.Undoing, func(u *Undoing) bool { return inside(u.Throw) })
		i.Deferred = slices.DeleteFunc(i.Deferred, inside)
		queue = slices.DeleteFunc(queue, inside)
		maps.DeleteFunc(i.Arrivals, func(token string, _ int) bool { return inside(token) })
		maps.DeleteFunc(i.Repeats, func(token string, _ *Repeat) bool { return inside(token) })
	}
	// interrupt ends everything still running in one entry of the scope an
	// event is attached to. A boundary event ends the scope with its other
	// events; an event subprocess runs inside the scope, whose boundary
	// events still apply until it completes.
	interrupt := func(event, suf string) {
		scope, trigger := p.EventScope(event), p.Trigger(event)
		drop(func(token string) bool { return within(token, scope, suf) },
			func(_, of string) bool { return !trigger && of == scope+suf })
	}
	// fire counts a firing of a non-interrupting scope event and queues its
	// path. The first run keeps the plain step names; later runs get a
	// token of their own.
	fire := func(token string) int {
		if i.Fired == nil {
			i.Fired = map[string]int{}
		}
		i.Fired[token]++
		suf := suffix(token)
		if i.Fired[token] > 1 {
			i.Spawned++
			suf += "#" + strconv.Itoa(i.Spawned)
		}
		queue = append(queue, tokens(p.Step(base(token)).Next, suf)...)
		return i.Fired[token]
	}
	// escalate hands an escalation to the event that catches it, if any.
	// It reports whether that ended the step which raised it.
	escalate := func(token, code string) (bool, error) {
		catcher := i.catcher(p, token, "boundaryEscalation", code)
		if catcher == "" {
			return false, nil
		}
		e := p.Step(base(catcher))
		i.Path = append(i.Path, e.ID)
		if e.NonInterrupting {
			fire(catcher)
			return false, nil
		}
		interrupt(e.ID, suffix(catcher))
		if i.Action != "replay" {
			if i.Variables, err = p.Commit(e, i.Variables, p.Raised(e.ID, verify.EscalationValues(code)), i.Branches); err != nil {
				return false, fmt.Errorf("%s: %w", e.ID, err)
			}
		}
		queue = append(queue, tokens(e.Next, suffix(catcher))...)
		return true, nil
	}
	// complete logs an activity that compensation can undo later.
	complete := func(s *ir.Step, token string) {
		if s.Compensate != "" {
			i.Completed = append(i.Completed, token)
		}
	}
	// raise hands an error thrown at token to the event that catches it.
	raise := func(token string) error {
		catcher := i.catcher(p, i.origin(token), "boundaryError", i.Raised.Code)
		if catcher == "" {
			return errUncaught
		}
		e, suf := p.Step(base(catcher)), suffix(catcher)
		interrupt(e.ID, suf)
		i.Path = append(i.Path, e.ID)
		if i.Action != "replay" {
			values := verify.ErrorValues(i.Raised.Code, i.Raised.Message, i.Raised.Output)
			if i.Variables, err = p.Commit(e, i.Variables, p.Raised(e.ID, values), i.Branches); err != nil {
				return fmt.Errorf("%s: %w", e.ID, err)
			}
		}
		i.Raised.Output = nil
		queue = append(queue, tokens(e.Next, suf)...)
		return nil
	}
	if i.Revision == 0 {
		i.Variables, err = verify.Values(output, p.Types)
		if err == nil {
			err = open(p.Process(), "", i.Variables)
		}
	} else {
		s := p.Step(base(i.Step))
		if s == nil {
			return ErrConflict
		}
		suf := suffix(i.Step)
		queue = tokens(s.Next, suf)
		if i.Race != "" {
			// This event won its race: drop the other waits of the gateway.
			i.Waits = slices.DeleteFunc(i.Waits, func(w Wait) bool { return w.Race == i.Race })
			i.Path = append(i.Path, s.ID)
			i.Decisions = append(i.Decisions, p.Route(base(i.Race), s.ID))
			i.Race = ""
		}
		if i.Action == "throw" || i.Raised != nil {
			queue = nil
			if err := raise(i.Step); errors.Is(err, errUncaught) {
				return i.uncaught()
			} else if err != nil {
				return err
			}
		} else if body, k, ok := repeated(i.Step); ok && s.MultiInstance != nil {
			// One run of a repeated task ended: start the next, or go on.
			queue = nil
			done, err := i.repeatDone(ctx, p, s, body, k, output, now)
			if err != nil {
				return err
			}
			if done {
				suf = suffix(body)
				complete(s, body)
				queue = tokens(s.Next, suf)
				if ts := p.TaskScope(s.ID); ts != "" {
					leave(ts + suf)
				}
			}
		} else if i.Action == "timeout" {
			// The boundary timer interrupts the step without its output.
			b := p.Step(s.Boundary)
			if b == nil {
				return ErrConflict
			}
			queue = []string{s.Boundary + suf}
			if b.NonInterrupting {
				// The task keeps waiting, without its deadline.
				w := i.focused
				w.Deadline = nil
				i.Waits = append(i.Waits, w)
				i.kept = w.Step
			} else if ts := p.TaskScope(s.ID); ts != "" {
				leave(ts + suf)
			}
		} else if scope := p.EventScope(s.ID); scope != "" {
			i.Path = append(i.Path, s.ID)
			if s.Signal {
				output = p.Raised(s.ID, output)
			}
			if !s.NonInterrupting {
				next := queue
				queue = nil
				interrupt(s.ID, suf)
				queue = next
				if i.Status != "timer" && i.Action != "replay" {
					i.Variables, err = p.Commit(s, i.Variables, output, i.Branches)
				}
			} else {
				// It fires again for every message, or every cycle of its
				// timer, until the scope ends.
				queue = nil
				n := fire(i.Step)
				w := i.focused
				w.Revision = i.Revision + 1
				if s.Kind == "boundaryMessage" {
					i.Waits = append(i.Waits, w)
				} else if s.Repeat < 0 || n < s.Repeat {
					due := w.Due.Add(time.Duration(s.Seconds) * time.Second)
					w.Due = &due
					i.Waits = append(i.Waits, w)
				}
			}
		} else if i.Status != "timer" && i.Action != "replay" {
			if s.Kind == "callActivity" {
				output = p.ChildOutput(s, output)
			}
			if s.Signal {
				output = p.Raised(s.ID, output)
			}
			i.Variables, err = p.Commit(s, i.Variables, output, i.Branches)
		}
		if err == nil && s.MultiInstance == nil && i.Raised == nil && i.Action != "timeout" {
			if complete(s, i.Step); s.ForCompensation {
				var throw string
				if throw, err = i.undone(p, i.Step, now); throw != "" {
					next := p.Step(base(throw)).Next
					queue = tokens(next, suffix(throw))
					ended = len(next) == 0
				}
			}
		}
		// A task that completes leaves the scope of its extra boundaries.
		if ts := p.TaskScope(s.ID); ts != "" && i.Action != "timeout" && i.Raised == nil && s.MultiInstance == nil {
			leave(ts + suf)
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
	if ended {
		i.Status = "completed"
	}
	if i.Arrivals == nil {
		i.Arrivals = map[string]int{}
	}

	// An embedded scope stays open until its active event handlers finish.
	busy := func(token string) bool {
		scope := p.Closes(base(token))
		return scope != "" && slices.ContainsFunc(i.Waits, func(w Wait) bool { return w.Scope == "" && within(i.origin(w.Step), scope, suffix(token)) })
	}
	// A loop must pass a step that waits; one that does not would spin.
	moves := 0
	// released marks inclusive joins that no other token can still reach.
	released := map[string]bool{}
	for {
		if moves++; moves > maxMoves {
			return fmt.Errorf("the flow passed %d steps without waiting: a loop needs a task, timer or message on its way", maxMoves)
		}
		if len(queue) == 0 {
			i.Deferred = slices.DeleteFunc(i.Deferred, func(exit string) bool {
				if busy(exit) {
					return false
				}
				queue = append(queue, exit)
				return true
			})
		}
		if len(queue) == 0 {
			for _, token := range slices.Sorted(maps.Keys(i.Arrivals)) {
				if s := p.Step(base(token)); s.Kind == "inclusiveGateway" && !i.reachable(p, token) {
					released[token] = true
					queue = append(queue, token)
					break
				}
			}
			if len(queue) == 0 {
				break
			}
		}
		token := queue[0]
		queue = queue[1:]
		id, suf := base(token), suffix(token)
		s := p.Step(id)
		if s == nil {
			return fmt.Errorf("unknown step %q", id)
		}
		if s.Kind == "parallelGateway" && p.Degree[id] > 1 {
			i.Arrivals[token]++
			if i.Arrivals[token] < p.Degree[id] {
				continue
			}
			delete(i.Arrivals, token)
		}
		if s.Kind == "inclusiveGateway" && p.Degree[id] > 1 {
			// An inclusive join waits for the branches that were taken:
			// it goes on once every flow arrived, or once no other token
			// can still reach it.
			if released[token] {
				delete(released, token)
			} else if i.Arrivals[token]++; i.Arrivals[token] < p.Degree[id] {
				continue
			}
			delete(i.Arrivals, token)
		}
		if busy(token) {
			i.Deferred = append(i.Deferred, token)
			continue
		}
		local := p.Enter(s, i.Variables, i.Branches)
		if s.MultiInstance != nil {
			// Nothing to repeat: the task is passed without being entered.
			done, err := i.repeatEnter(p, s, token, local, now)
			if err != nil {
				return err
			}
			if done {
				queue = append(queue, tokens(s.Next, suf)...)
				continue
			}
		}
		i.Path = append(i.Path, id)
		if scope := p.Opens(id); scope != "" {
			if err := open(scope, suf, local); err != nil {
				return err
			}
		}
		if scope := p.Closes(id); scope != "" {
			leave(scope + suf)
		}
		if s.Terminate {
			scope, in := s.Scope, suf
			if scope == "" {
				scope, in = p.Process(), ""
			}
			drop(func(t string) bool { return within(t, scope, in) }, func(string, string) bool { return false })
			if exit := p.Exit(scope); exit != "" {
				queue = append(queue, exit+suf)
				continue
			}
		}
		if s.Kind == "throwSignal" || s.Kind == "endEvent" && s.Signal {
			sent := Sent{Name: s.Message}
			if i.Action != "replay" {
				if sent.Variables, err = p.Sends(s, local); err != nil {
					return err
				}
			}
			for _, w := range i.Waits {
				if w.Status == "signal" && w.Worker == s.Message {
					sent.Own = append(sent.Own, w.Step)
				}
			}
			i.Sent = append(i.Sent, sent)
		}
		if s.Escalation != "" && !s.Event() {
			if over, err := escalate(token, s.Escalation); err != nil {
				return err
			} else if over {
				continue
			}
		}
		if s.Kind == "compensate" || s.Compensates {
			if none, err := i.undo(p, s, token, now); err != nil {
				return err
			} else if !none {
				continue
			}
		}
		switch s.Kind {
		case "endEvent":
			if s.Error != "" {
				i.Raised = &Raised{Code: s.Error}
				if err := raise(token); errors.Is(err, errUncaught) {
					err := i.uncaught()
					if !errors.Is(err, errUncaught) {
						return err
					}
					// Keep the instance where people can see it stopped.
					i.Waits = append(i.Waits, Wait{Step: token, Status: "incident", Halted: haltedError, Revision: i.Revision + 1,
						Failure: "uncaught error " + i.Raised.String()})
				} else if err != nil {
					return err
				}
				continue
			}
			i.Status = "completed"
			i.Step = token
		case "userTask", "serviceTask", "callActivity", "timer", "message":
			if s.MultiInstance != nil {
				continue // repeatEnter placed its waits
			}
			w, err := newWait(p, s, local, now, i.Revision+1)
			if err != nil {
				return err
			}
			w.Step = token
			i.call(&w)
			if slices.ContainsFunc(i.Waits, func(o Wait) bool { return o.Step == token }) {
				return fmt.Errorf("%s: two paths reached it at once; join them with a parallel gateway first", id)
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
				w.Step, w.Race = id+suf, token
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
			queue = append(queue, tokens(s.Next, suf)...)
		case "inclusiveGateway":
			if len(s.Next) < 2 {
				queue = append(queue, tokens(s.Next, suf)...)
				break
			}
			vars := maps.Clone(local)
			if vars == nil {
				vars = map[string]any{}
			}
			vars["now"] = now.Unix()
			next, flows, err := p.Inclusive(ctx, id, vars)
			if err != nil {
				return err
			}
			i.Decisions = append(i.Decisions, flows...)
			queue = append(queue, tokens(next, suf)...)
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
			queue = append(queue, next+suf)
		default:
			queue = append(queue, tokens(s.Next, suf)...)
		}
	}
	// Subscriptions alone do not keep an instance running.
	if len(i.Arrivals) == 0 && !slices.ContainsFunc(i.Waits, func(w Wait) bool { return w.Scope == "" }) {
		i.Waits, i.Catching, i.Completed = nil, nil, nil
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
		delay, err := p.Delay(b, local, now.Unix())
		if err != nil {
			return w, err
		}
		deadline := now.Add(time.Duration(delay) * time.Second)
		w.Deadline = &deadline
	}
	switch s.Kind {
	case "message", "boundaryMessage":
		w.Status, w.Worker = "message", s.Message
		if s.Signal {
			w.Status = "signal"
			break
		}
		w.Correlation, err = p.Correlation(s, local)
	case "timer", "boundaryTimer":
		var delay int64
		delay, err = p.Delay(s, local, now.Unix())
		due := now.Add(time.Duration(delay) * time.Second)
		w.Status = "timer"
		w.Due = &due
	default:
		w.Input, w.Assignee, err = p.Input(s, local)
		if err != nil {
			return w, fmt.Errorf("%s: %w", s.ID, err)
		}
		w.CandidateGroups, w.CandidateUsers = s.CandidateGroups, s.CandidateUsers
		if s.Kind == "callActivity" {
			w.Status, w.Worker = "call", s.Worker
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
		i.Repeats, i.Catching, i.Raised = nil, nil, nil
		i.Completed, i.Undoing, i.Sent = nil, nil, nil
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
