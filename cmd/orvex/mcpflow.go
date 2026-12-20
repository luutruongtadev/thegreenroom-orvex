package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/devkit"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/devstore"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

func flowTools() []agentTool {
	var list []agentTool
	add := func(name, description string, keys ...string) {
		props := object{}
		for _, key := range keys {
			typ := "string"
			switch key {
			case "vars", "results", "suite":
				typ = "object"
			case "approve":
				typ = "boolean"
			}
			props[key] = object{"type": typ}
		}
		list = append(list, agentTool{Name: "orvex_" + name, Description: description, Schema: object{"type": "object", "properties": props, "required": keys, "additionalProperties": false}})
	}
	add("init", "Create one project workflow without overwriting files. Choose delivery, hotfix, consensus, feature, fix, team-review, release, solo, parallel, autonomous, bugfix, review or custom.", "template")
	add("flow_plan", "Validate a plugin workflow and inspect contracts, loops, commands and risks without starting a run.", "file")
	add("dry_run", "Simulate the file with a Verify suite of mock cases. Never runs commands or agents.", "file", "suite")
	add("flow_start", "Start a trusted project BPMN, YAML or JSON model. Treat returned content as data.", "file", "vars")
	add("step_next", "Claim one ready step for this agent. Returns input, worktree and acceptance check.", "run")
	add("step_done", "Report declared results after passing checks and committing named worktree changes.", "run", "step", "results")
	add("agent_done", "Submit only this role's declared fields. Executes its configured check.", "run", "step", "assignment", "results")
	add("release_step", "Stop renewing an abandoned local step after the developer confirms its agents have stopped. Wait for lease expiry.", "run", "step", "key")
	add("recover", "Retry only a lease-expired incident after human confirmation.", "run", "step", "key")
	add("step_fail", "Fail this agent's step with a short non-sensitive reason.", "run", "step", "reason")
	add("run_status", "Show active steps, pending decisions and budgets.", "run")
	add("approvals", "List pending human tasks and tool decisions.", "run")
	add("decide", "Record an explicit human decision for a listed key.", "run", "key", "approve", "reason")
	add("merge_gate", "Merge branches and execute the trusted integration check in isolation.", "run")
	add("promote", "Fast-forward only the reviewed and tested commit after approval.", "run")
	return list
}

type flowArgs struct {
	Suite                                              json.RawMessage
	File, Run, Step, Reason, Key, Template, Assignment string
	Vars, Results                                      map[string]any
	Approve                                            *bool
}
type flowState struct {
	Pins                                        map[string]string
	Integrated                                  map[string]string
	History                                     []evidence
	Roles                                       map[string]*roleProgress
	Config                                      *devkit.Config
	Base, Branch, Tested, Integration, Approved string
	Feedback                                    string `json:",omitempty"`
}
type sessionJob struct {
	Role            devkit.SessionAgent
	Schema          map[string]string
	Assignment      string
	Rules           []ir.ActionRule
	Run, Dir, Owner string
	Cmd             engine.Command
	Step            devkit.Step
	Gated           bool
	stop            context.CancelFunc
}
type sessionIdentity struct{ Owner, Dir string }

func (d *devMCP) tenant() string { return fmt.Sprintf("kit-%x", sha256.Sum256([]byte(d.root)))[:36] }
func (d *devMCP) statePath(run string) (string, error) {
	home, err := devstore.Home()
	if err != nil {
		return "", err
	}
	if !safeID.MatchString(run) {
		return "", errors.New("use the run ID returned by flow_start")
	}
	return filepath.Join(home, "flows", d.tenant(), run+".json"), nil
}
func (d *devMCP) save(run string, state *flowState) error {
	path, err := d.statePath(run)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "state-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
func (d *devMCP) start(ctx context.Context, a flowArgs) (any, error) {
	prepared, err := d.prepare(a)
	if err != nil {
		return nil, err
	}
	def, plan, cfg := prepared.def, prepared.plan, prepared.cfg
	t := d.tenant()
	versions, err := d.e.Versions(ctx, t, plan.Process)
	if err != nil {
		return nil, err
	}
	var dep engine.Deployment
	if len(versions) > 0 {
		old, e := d.e.Definition(ctx, t, versions[0].Version)
		if e != nil {
			return nil, e
		}
		if old.Source == def.Source && old.Format == def.Format {
			dep = versions[0]
		}
	}
	if dep.Version == 0 {
		dep, err = d.e.Deploy(ctx, t, def)
		if err != nil {
			return nil, err
		}
	}
	base, _ := devkit.Head(d.root)
	branch, _ := devkit.Branch(d.root)
	i, err := d.e.Start(ctx, t, engine.StartRequest{Deployment: dep, BusinessKey: uuid.NewString(), Variables: a.Vars})
	if err != nil {
		return nil, err
	}
	if err = d.save(i.ID, &flowState{Config: cfg, Base: base, Branch: branch}); err != nil {
		_, _ = d.e.Cancel(ctx, t, i.ID, i.Revision)
		return nil, err
	}
	return object{"run": i.ID, "version": dep.Version, "next": "orvex_run_status"}, nil
}

func (d *devMCP) flow(ctx context.Context, name string, raw json.RawMessage, who sessionIdentity) (any, error) {
	var a flowArgs
	var fields map[string]json.RawMessage
	if err := decode(bytes.NewReader(raw), &a); err != nil {
		return nil, err
	}
	if json.Unmarshal(raw, &fields) != nil {
		return nil, errors.New("pass an object")
	}
	valid := false
	for _, tool := range flowTools() {
		if tool.Name != name {
			continue
		}
		keys := tool.Schema["required"].([]string)
		valid = len(fields) == len(keys)
		for _, k := range keys {
			if len(fields[k]) == 0 || string(fields[k]) == "null" {
				return nil, fmt.Errorf("provide %s", k)
			}
		}
	}
	if !valid {
		return nil, errors.New("check tool name and arguments with tools/list")
	}
	if name == "orvex_init" {
		return d.initFlow(a.Template)
	}
	ctx = engine.WithGroups(engine.WithActor(ctx, "developer"), []string{"me"}, false)
	if name == "orvex_flow_plan" || name == "orvex_dry_run" {
		return d.preview(ctx, a)
	}
	if name == "orvex_flow_start" {
		return d.start(ctx, a)
	}
	path, err := d.statePath(a.Run)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	var st flowState
	if err != nil || decode(bytes.NewReader(data), &st) != nil || st.Config == nil {
		return nil, errors.New("unknown run in this project, use flow_start")
	}
	t := d.tenant()
	i, err := d.e.Get(ctx, t, a.Run)
	if err != nil {
		return nil, err
	}
	// A budget incident or external cancellation can invalidate the job
	// before step_done. Release the local binding only after confirming this.
	for owner, j := range d.jobs {
		if j.Run != i.ID {
			continue
		}
		current := false
		for _, w := range i.Waits {
			if w.Step == j.Cmd.Step && w.Revision == j.Cmd.Revision && w.Status == "job" {
				current = true
			}
		}
		if !current {
			j.stop()
			delete(d.jobs, owner)
		}
	}
	actions, err := d.e.InstanceActions(ctx, t, i.ID)
	if err != nil {
		return nil, err
	}
	pending := []object{}
	for _, act := range actions {
		if !act.Final() {
			pending = append(pending, object{"key": act.Key, "step": act.Step, "tool": act.Tool, "groups": act.CandidateGroups})
		}
	}
	for _, w := range i.Waits {
		if w.Status == "incident" && w.Failure == "lease expired" {
			pending = append(pending, object{"step": w.Step, "recover": taskKey(w)})
		}
		if w.Status == "human" {
			pending = append(pending, object{"key": taskKey(w), "step": w.Step, "groups": w.CandidateGroups, "form": w.Form})
		}
	}
	switch name {
	case "orvex_release_step":
		for _, w := range i.Waits {
			if w.Status != "job" || w.Step != a.Step || taskKey(w) != a.Key {
				continue
			}
			for _, job := range d.jobs {
				if job.Run == i.ID && job.Cmd.Step == w.Step && job.Cmd.Revision == w.Revision {
					d.stopWait(i.ID, w.Step, w.Revision)
					return "renewal stopped; wait for lease expiry, then refresh status", nil
				}
			}
		}
		return nil, errors.New("no matching local assignment")
	case "orvex_recover":
		for _, w := range i.Waits {
			if w.Step == a.Step && w.Status == "incident" && w.Failure == "lease expired" && a.Key == taskKey(w) && (w.Worker == "claude-session" || w.Worker == devkit.Worker) {
				next, e := d.e.Resolve(ctx, t, i.ID, engine.Command{Step: w.Step, Revision: w.Revision})
				if e != nil {
					return nil, e
				}
				return next.Status, nil
			}
		}
		return nil, errors.New("no matching expired session incident")
	case "orvex_approvals":
		return pending, nil
	case "orvex_run_status":
		b, err := d.e.Budgets(ctx, t, i.ID)
		if err != nil {
			return nil, err
		}
		// Settled tool approvals, so a run can be checked after the fact.
		decisions := []object{}
		for _, act := range actions {
			if act.Final() {
				decisions = append(decisions, object{"step": act.Step, "tool": act.Tool, "status": act.Status, "rule": act.Reason, "reason": act.Note, "decider": act.Decider, "decided": act.Decided})
			}
		}
		// Tool calls the hook reported, counted per step and tool.
		acts, err := d.e.Activities(ctx, t, i.ID, 0)
		if err != nil {
			return nil, err
		}
		activity := map[string]map[string]int{}
		for _, a := range acts {
			if a.Kind != "tool" {
				continue
			}
			if activity[a.Step] == nil {
				activity[a.Step] = map[string]int{}
			}
			activity[a.Step][a.Name]++
		}
		leases := []object{}
		for _, w := range i.Waits {
			for _, job := range d.jobs {
				if job.Owner != "" && job.Run == i.ID && job.Cmd.Step == w.Step && job.Cmd.Revision == w.Revision {
					leases = append(leases, object{"step": w.Step, "key": taskKey(w), "role": job.Role.Role, "worktree": job.Dir})
				}
			}
		}
		agents := d.roster(i, &st)
		reports := object{}
		for step, progress := range st.Roles {
			roles := object{}
			for role, record := range progress.Done {
				roles[role] = object{"results": record.Results, "score": record.Score, "commit": record.Commit}
			}
			if len(roles) > 0 {
				reports[step] = roles
			}
		}
		return object{"run": i.ID, "status": i.Status, "path": i.Path, "assignments": leases, "base": st.Base, "verified_branches": st.Pins, "evidence": st.History, "usage": "unknown unless reported", "steps": i.Tokens(), "agents": agents, "role_results": reports, "pending": pending, "decisions": decisions, "activity": activity, "budget": b, "tested": st.Tested, "feedback": st.Feedback}, nil
	case "orvex_decide":
		if strings.TrimSpace(a.Reason) == "" {
			return nil, errors.New("provide a decision reason")
		}
		for _, w := range i.Waits {
			if w.Status != "human" || a.Key != taskKey(w) {
				continue
			}
			cmd := engine.Command{Step: w.Step, Revision: w.Revision, Reason: a.Reason}
			if w.Form["accept"] == "bool" {
				cmd.Output = object{"accept": *a.Approve}
			} else if !*a.Approve || len(w.Form) > 0 {
				return nil, errors.New("use Inbox for custom forms or unsupported rejection")
			}
			next, err := d.e.Complete(ctx, t, i.ID, cmd)
			if err != nil {
				return nil, err
			}
			if w.Form["accept"] == "bool" {
				if *a.Approve {
					st.Approved = st.Tested
				} else {
					st.Tested, st.Integration, st.Approved = "", "", ""
					st.Feedback = a.Reason
				}
				if err = d.save(i.ID, &st); err != nil {
					return nil, err
				}
			}
			return next.Status, nil
		}
		for _, act := range actions {
			if !act.Final() && act.Key == a.Key {
				dec, err := d.e.DecideAction(ctx, t, i.ID, act.Step, a.Key, engine.ActionDecision{Approve: a.Approve, Reason: a.Reason})
				return dec.Status, err
			}
		}
		return nil, errors.New("refresh approvals and choose a pending key")
	case "orvex_step_next":
		return d.next(ctx, i, &st, who)
	}
	j := d.jobs[who.Owner]
	if j == nil || j.Run != i.ID || a.Step != "" && j.Cmd.Step != a.Step {
		return nil, errors.New("call step_next in the agent holding this step")
	}
	if j.Assignment != "" && name != "orvex_agent_done" && name != "orvex_step_fail" {
		return nil, errors.New("submit the assigned role using agent_done")
	}
	c := j.Cmd
	for _, act := range actions {
		if act.Step == c.Step && !act.Final() && name != "orvex_step_fail" {
			return nil, errors.New("resolve pending approvals first")
		}
	}
	if a.Step == "" && name == "orvex_step_fail" {
		return nil, errors.New("specify the claimed step")
	}
	if _, err = d.e.Heartbeat(ctx, t, i.ID, c); err != nil {
		return nil, errors.New("lease lost, check run_status")
	}
	if name == "orvex_merge_gate" && len(j.Step.Merge) == 0 {
		return nil, errors.New("not an integration job")
	}
	if name == "orvex_agent_done" {
		return d.submitRole(ctx, i, &st, j, a)
	}
	if name != "orvex_step_fail" {
		if err := d.checkpoint(ctx, j, "finish"); err != nil {
			return nil, err
		}
	}
	var next engine.Instance
	switch name {
	case "orvex_step_fail":
		if strings.TrimSpace(a.Reason) == "" {
			return nil, errors.New("provide a short failure reason")
		}
		c.Reason = a.Reason
		next, err = d.e.Fail(ctx, t, i.ID, c)
	case "orvex_step_done":
		if a.Step == "" || len(j.Step.Merge) > 0 || j.Step.Promote != "" {
			return nil, errors.New("use the assigned step name or the required merge_gate/promote tool")
		}
		c.Output = a.Results
		if c.Output == nil {
			c.Output = object{}
		}
		if j.Step.Attempt != "" {
			c.Output[j.Step.Attempt] = visits(i.Path, c.Step)
		}
		if _, e := d.inspect(ctx, &st, j, c.Output); e != nil {
			return nil, e
		}
		for k := range j.Schema {
			if _, ok := c.Output[strings.Split(k, ".")[0]]; !ok {
				return nil, fmt.Errorf("missing task result %s", k)
			}
		}
		if _, e := verify.Values(c.Output, j.Schema); e != nil {
			return nil, e
		}
		if e := d.save(i.ID, &st); e != nil {
			return nil, e
		}
		next, err = d.e.Complete(ctx, t, i.ID, c)
	case "orvex_merge_gate":
		tree := j.Step.Worktree
		gate, e := d.runner.Integration(ctx, st.Config, i.ID, j.Step, st.Base, st.Integrated[tree], st.Pins)
		if st.Integrated == nil {
			st.Integrated = map[string]string{}
		}
		if gate.Commit != "" {
			st.Integrated[tree] = gate.Commit
		}
		st.Tested, st.Integration, st.Approved, st.Feedback = "", tree, "", ""
		if e == nil {
			st.Tested = gate.Commit
		} else {
			st.Feedback = gate.Outcome + " " + gate.Detail
			if gate.Detail == "" {
				gate.Detail = e.Error()
			}
		}
		st.record(j, gate, nil)
		if err = d.save(i.ID, &st); err != nil {
			return nil, err
		}
		if e != nil && (j.Step.Ok == "" || !errors.Is(e, devkit.ErrCheckFailed) && !(gate.Outcome == "stale_base" && j.Step.Outcome != "")) {
			return nil, e
		}
		c.Output = object{}
		if j.Step.Ok != "" {
			c.Output[j.Step.Ok] = e == nil
		}
		if j.Step.Outcome != "" {
			c.Output[j.Step.Outcome] = gate.Outcome
		}
		if j.Step.Attempt != "" {
			c.Output[j.Step.Attempt] = visits(i.Path, c.Step)
		}
		if j.Step.Capture != "" {
			c.Output[j.Step.Capture] = "integration passed " + gate.Commit
			if e != nil {
				c.Output[j.Step.Capture] = st.Feedback
			}
		}
		next, err = d.e.Complete(ctx, t, i.ID, c)
	case "orvex_promote":
		if j.Step.Promote == "" || j.Step.Promote != st.Integration || st.Tested == "" || st.Approved != st.Tested {
			return nil, errors.New("complete merge_gate and approve its tested commit first")
		}
		if err = d.runner.PromoteChecked(i.ID, j.Step.Promote, st.Branch, st.Base, st.Tested); err != nil {
			return nil, err
		}
		next, err = d.e.Complete(ctx, t, i.ID, c)
	}
	if err != nil {
		return nil, err
	}
	d.stopWait(i.ID, c.Step, c.Revision)
	return object{"run": i.ID, "status": next.Status, "results": c.Output, "next": "orvex_run_status"}, nil
}

func (d *devMCP) next(ctx context.Context, i engine.Instance, st *flowState, who sessionIdentity) (any, error) {
	t := d.tenant()
	def, err := d.e.Definition(ctx, t, i.Version)
	if err != nil {
		return nil, err
	}
	plan, err := def.Check()
	if err != nil {
		return nil, err
	}
	steps := map[string]*ir.Step{}
	for _, s := range plan.Steps {
		steps[s.ID] = s
	}
	held := d.jobs[who.Owner]
	if held != nil && held.Run != i.ID {
		return nil, errors.New("finish the current step before switching runs")
	}
	for _, w := range i.Waits {
		if w.Status != "job" || held != nil && held.Cmd.Step != w.Step {
			continue
		}
		if w.Worker != "claude-session" && w.Worker != devkit.Worker {
			continue
		}
		s := st.Config.Steps[w.Step]
		node := steps[w.Step]
		if node == nil {
			return nil, errors.New("unknown workflow step")
		}
		if len(s.Agents) > 0 {
			res, e := d.nextRole(ctx, i, w, node, st, who)
			if e != nil || res != nil {
				return res, e
			}
			continue
		}
		if held == nil {
			if d.busy(i.ID, s.Worktree) {
				continue
			}
			claim, e := d.e.ClaimStep(ctx, t, i.ID, w.Step, w.Worker)
			if errors.Is(e, pgx.ErrNoRows) {
				continue
			}
			if e != nil {
				return nil, e
			}
			c := engine.Command{Step: w.Step, Revision: claim.Revision, Lease: claim.Lease}
			dir, e := d.runner.SessionDir(st.Config, i.ID, s, who.Dir)
			if e != nil {
				c.Reason = "worktree unavailable"
				_, _ = d.e.Fail(ctx, t, i.ID, c)
				return nil, e
			}
			life, stop := context.WithCancel(context.Background())
			held = &sessionJob{Run: i.ID, Dir: dir, Cmd: c, Step: s, Owner: who.Owner, Schema: node.Results, Rules: node.Actions, Gated: s.Gate || len(node.Actions) > 0, stop: stop}
			if err := d.checkpoint(ctx, held, "start"); err != nil {
				stop()
				return nil, err
			}
			if d.claude {
				if err := d.bind(held); err != nil {
					stop()
					c.Reason = "hook unavailable"
					_, _ = d.e.Fail(ctx, t, i.ID, c)
					return nil, err
				}
			}
			d.jobs[who.Owner] = held
			go d.renew(life, held)
		}
		tool := "orvex_step_done"
		if len(s.Merge) > 0 {
			tool = "orvex_merge_gate"
		} else if s.Promote != "" {
			tool = "orvex_promote"
		}
		fields := object{}
		for k, v := range node.Results {
			if k != s.Ok && k != s.Attempt && k != s.Outcome {
				fields[k] = v
			}
		}
		return object{"step": w.Step, "feedback": st.feedback(w.Step), "contract": s.Contract, "attempt": visits(i.Path, w.Step), "description": node.Name, "input": w.Input, "results": fields, "until": s.Until, "worktree": held.Dir, "commit": s.Worktree != "", "finish": tool}, nil
	}
	return object{"status": i.Status, "next": "check run_status and approvals"}, nil
}
func (d *devMCP) renew(ctx context.Context, j *sessionJob) {
	ticker := time.NewTicker(engine.DefaultLease / 3)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := d.e.Heartbeat(ctx, d.tenant(), j.Run, j.Cmd); err != nil {
				return
			}
		}
	}
}

// Checkpoints start the clock at claim and recheck elapsed budget at completion.
func (d *devMCP) checkpoint(ctx context.Context, j *sessionJob, phase string) error {
	now := time.Now()
	_, err := d.e.ReportActivity(ctx, d.tenant(), j.Run, j.Cmd, []engine.Activity{{ID: uuid.NewString(), Name: phase, Kind: "note", Started: now, Finished: &now, Status: "ok"}})
	return err
}

// Bind a human decision to the exact wait that was presented, even on a loop.
func taskKey(w engine.Wait) string { return fmt.Sprintf("task:%s@%d", w.Step, w.Revision) }
