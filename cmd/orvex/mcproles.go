package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/devkit"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

// Partial results live in the private per-run state, never in the repository.
// A retry of the same visit keeps verified submissions. BPMN loopback starts fresh.
type roleProgress struct {
	Visit     int
	InputHash string
	Done      map[string]roleResult
}
type roleResult struct {
	Score   int
	Owner   string
	Results object
	Commit  string
}

func (st *flowState) progress(i engine.Instance, w engine.Wait) *roleProgress {
	if st.Roles == nil {
		st.Roles = map[string]*roleProgress{}
	}
	n := 0
	for _, step := range i.Path {
		if step == w.Step {
			n++
		}
	}
	p := st.Roles[w.Step]
	hash := digest(w.Input)
	if p == nil || p.Visit != n || p.InputHash != hash {
		p = &roleProgress{Visit: n, InputHash: hash, Done: map[string]roleResult{}}
		st.Roles[w.Step] = p
	}
	return p
}

func (d *devMCP) stopWait(run, step string, revision int64) {
	for key, j := range d.jobs {
		if j.Run == run && j.Cmd.Step == step && j.Cmd.Revision == revision {
			j.stop()
			delete(d.jobs, key)
		}
	}
}
func (d *devMCP) roster(i engine.Instance, st *flowState) []object {
	rows := []object{}
	for _, w := range i.Waits {
		s := st.Config.Steps[w.Step]
		if w.Status != "job" || len(s.Agents) == 0 {
			continue
		}
		p := st.progress(i, w)
		blocked := false
		for _, a := range s.Agents {
			status := "ready"
			if _, ok := p.Done[a.Role]; ok {
				status = "done"
			} else if blocked {
				status = "waiting"
			} else {
				for _, j := range d.jobs {
					if j.Run == i.ID && j.Cmd.Step == w.Step && j.Role.Role == a.Role {
						status = "active"
					}
				}
				blocked = s.Execution == "sequential"
			}
			rows = append(rows, object{"step": w.Step, "role": a.Role, "status": status, "execution": s.Execution, "until": a.Until, "commit": p.Done[a.Role].Commit})
		}
	}
	return rows
}

func roleSchema(n *ir.Step, a devkit.SessionAgent) map[string]string {
	out := map[string]string{}
	for _, key := range a.Results {
		for k, v := range n.Results {
			if k == key || strings.HasPrefix(k, key+".") {
				out[k] = v
			}
		}
	}
	return out
}

// One lease per engine wait. Its heartbeat outlives individual subagents.
// The MCP stdio dispatcher processes claims and submissions serially.
func (d *devMCP) nextRole(ctx context.Context, i engine.Instance, w engine.Wait, n *ir.Step, st *flowState, who sessionIdentity) (object, error) {
	s := st.Config.Steps[w.Step]
	p := st.progress(i, w)
	j := d.jobs[who.Owner]
	if j == nil {
		for _, res := range p.Done {
			if res.Owner == who.Owner {
				return nil, nil
			}
		}
		var role devkit.SessionAgent
		for _, a := range s.Agents {
			if _, ok := p.Done[a.Role]; ok {
				continue
			}
			active := d.busy(i.ID, a.Worktree)
			for _, other := range d.jobs {
				if other.Run == i.ID && other.Cmd.Step == w.Step && other.Role.Role == a.Role {
					active = true
					break
				}
			}
			if !active {
				role = a
				break
			}
			if s.Execution == "sequential" {
				break
			}
		}
		if role.Role == "" {
			return nil, nil
		}
		key := "lease:" + i.ID + ":" + w.Step
		lease := d.jobs[key]
		if lease == nil {
			claim, e := d.e.ClaimStep(ctx, d.tenant(), i.ID, w.Step, w.Worker)
			if errors.Is(e, pgx.ErrNoRows) {
				return nil, nil
			}
			if e != nil {
				return nil, e
			}
			life, cancel := context.WithCancel(context.Background())
			lease = &sessionJob{Run: i.ID, Cmd: engine.Command{Step: w.Step, Revision: claim.Revision, Lease: claim.Lease}, stop: cancel}
			d.jobs[key] = lease
			go d.renew(life, lease)
		}
		if _, e := d.e.Heartbeat(ctx, d.tenant(), i.ID, lease.Cmd); e != nil {
			d.stopWait(i.ID, w.Step, w.Revision)
			return nil, e
		}
		// Stable named worktrees survive a change of native agent/session.
		dir, e := d.runner.SessionDir(st.Config, i.ID, devkit.Step{Worktree: role.Worktree}, "")
		j = &sessionJob{Run: i.ID, Owner: who.Owner, Step: s, Role: role, Assignment: uuid.NewString(), Schema: roleSchema(n, role), Cmd: lease.Cmd, Dir: dir, Rules: n.Actions, Gated: len(n.Actions) > 0, stop: func() {}}
		if e == nil {
			e = d.checkpoint(ctx, j, "start."+role.Role)
		}
		if e == nil && d.claude {
			e = d.bind(j)
		}
		if e != nil {
			cmd := lease.Cmd
			cmd.Reason = "role setup failed"
			_, _ = d.e.Fail(ctx, d.tenant(), i.ID, cmd)
			d.stopWait(i.ID, w.Step, w.Revision)
			return nil, e
		}
		d.jobs[who.Owner] = j
	}
	prior := object{}
	if s.Execution == "sequential" {
		for _, v := range p.Done {
			maps.Copy(prior, v.Results)
		}
	}
	return object{"step": w.Step, "description": n.Name, "input": w.Input, "feedback": st.feedback(w.Step), "contract": j.Role.Contract, "completion": s.Completion, "previous": prior, "role": j.Role.Role, "skill": j.Role.Skill, "instruction": j.Role.Prompt, "assignment": j.Assignment, "results": j.Schema, "worktree": j.Dir, "commit": j.Role.Worktree != "", "until": j.Role.Until, "finish": "orvex_agent_done"}, nil
}

func (d *devMCP) submitRole(ctx context.Context, i engine.Instance, st *flowState, j *sessionJob, a flowArgs) (any, error) {
	if a.Step != j.Cmd.Step || j.Assignment == "" || a.Assignment != j.Assignment {
		return nil, errors.New("stale or foreign assignment")
	}
	if len(a.Results) != len(j.Role.Results) {
		return nil, errors.New("provide exactly the assigned result fields")
	}
	for _, k := range j.Role.Results {
		if _, ok := a.Results[k]; !ok {
			return nil, fmt.Errorf("missing result %s", k)
		}
	}
	out, err := verify.Values(a.Results, j.Schema)
	if err != nil {
		return nil, err
	}
	sha, err := d.inspect(ctx, st, j, out)
	if err != nil {
		return nil, err
	}
	if err = d.checkpoint(ctx, j, "done."+j.Role.Role); err != nil {
		return nil, err
	}
	r := roleResult{Owner: j.Owner, Results: out, Commit: sha}
	if j.Step.Judge != "" {
		data, e := json.Marshal(out)
		if e != nil {
			return nil, e
		}
		r.Score, e = devkit.Judge(ctx, j.Dir, j.Step.Judge, string(data), j.Step.Completion == "competitive")
		if e != nil {
			return nil, e
		}
	}
	var p *roleProgress
	for _, w := range i.Waits {
		if w.Step == a.Step && w.Revision == j.Cmd.Revision {
			p = st.progress(i, w)
		}
	}
	if p == nil {
		return nil, errors.New("step no longer active")
	}
	p.Done[j.Role.Role] = r
	result, ready := p.collect(j.Step)
	if !ready && len(p.Done) == len(j.Step.Agents) {
		cmd := j.Cmd
		cmd.Reason = "no qualifying " + j.Step.Completion + " result"
		next, e := d.e.Fail(ctx, d.tenant(), i.ID, cmd)
		if e != nil {
			return nil, e
		}
		d.stopWait(i.ID, cmd.Step, cmd.Revision)
		delete(st.Roles, cmd.Step)
		if err := d.save(i.ID, st); err != nil {
			return nil, err
		}
		return object{"run": i.ID, "status": next.Status, "reason": cmd.Reason}, nil
	}
	if !ready {
		if err = d.save(i.ID, st); err != nil {
			return nil, err
		}
		j.stop()
		delete(d.jobs, j.Owner)
		return object{"run": i.ID, "status": "collecting", "agents": d.roster(i, st)}, nil
	}
	c := j.Cmd
	c.Output = result
	// A named branch may have moved while another role was working.
	latest := map[string]string{}
	for _, role := range j.Step.Agents {
		if role.Worktree != "" {
			latest[role.Worktree] = p.Done[role.Role].Commit
		}
	}
	for name, want := range latest {
		dir, e := d.runner.SessionDir(st.Config, i.ID, devkit.Step{Worktree: name}, "")
		if e != nil {
			return nil, e
		}
		if got, e := devkit.Head(dir); e != nil || got != want {
			return nil, fmt.Errorf("worktree %s moved since submission", name)
		}
		if e := d.runner.RecordBranch(i.ID, name, dir); e != nil {
			return nil, e
		}
	}
	next, err := d.e.Complete(ctx, d.tenant(), i.ID, c)
	if err != nil {
		return nil, err
	}
	d.stopWait(i.ID, c.Step, c.Revision)
	reply := object{"run": i.ID, "status": next.Status, "results": c.Output, "next": "orvex_run_status"}
	if err := d.save(i.ID, st); err != nil {
		reply["warning"] = "step completed but local role report could not be saved"
	}
	return reply, nil
}

// Alternate policies apply only to read-only candidates with identical schemas.
// Ties are broken in declaration order. Late submissions lose their lease.
func (p *roleProgress) collect(s devkit.Step) (object, bool) {
	all := len(p.Done) == len(s.Agents)
	output := object{}
	votes := map[string]int{}
	best := -1
	for _, a := range s.Agents {
		r, ok := p.Done[a.Role]
		if !ok {
			continue
		}
		switch s.Completion {
		case "any":
			return r.Results, true
		case "quorum":
			key := digest(r.Results)
			votes[key]++
			if votes[key] >= s.Quorum {
				return r.Results, true
			}
		case "first-success", "competitive":
			if r.Score > best {
				best = r.Score
				output = r.Results
			}
		default:
			maps.Copy(output, r.Results)
		}
	}
	switch s.Completion {
	case "competitive":
		return output, all && best >= 0
	case "first-success":
		return output, best >= 0
	case "quorum", "any":
		return nil, false
	}
	return output, all
}
