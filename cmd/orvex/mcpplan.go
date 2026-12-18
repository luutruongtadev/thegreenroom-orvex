package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/devkit"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type preparedFlow struct {
	def      engine.Definition
	plan     *ir.Plan
	cfg      *devkit.Config
	warnings []string
}

func (d *devMCP) prepare(a flowArgs) (*preparedFlow, error) {
	if !filepath.IsLocal(a.File) {
		return nil, errors.New("use a relative project flow path")
	}
	path, err := filepath.EvalSymlinks(filepath.Join(d.root, a.File))
	if err != nil || !strings.HasPrefix(path, d.root+string(os.PathSeparator)) {
		return nil, errors.New("flow must exist inside the project")
	}
	stat, err := os.Stat(path)
	if err != nil || !stat.Mode().IsRegular() || stat.Size() > 4<<20 {
		return nil, errors.New("choose a regular flow file up to 4 MiB")
	}
	source, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	def := engine.Definition{Format: filepath.Ext(path), Source: string(source)}
	plan, err := def.Check()
	if err != nil {
		return nil, err
	}
	cfg, err := devkit.SessionConfig(d.root, path)
	if err != nil {
		return nil, err
	}
	if err = cfg.PrepareRoles(d.root, plan); err != nil {
		return nil, err
	}
	for name, s := range cfg.Steps {
		if len(s.Agents) > 0 {
			continue
		}
		cfg.Steps[name] = devkit.Step{Contract: s.Contract, Outcome: s.Outcome, Worktree: s.Worktree, Merge: s.Merge, Promote: s.Promote, Until: s.Until, Attempt: s.Attempt, Ok: s.Ok, Capture: s.Capture, Gate: s.Gate}
	}
	f := &preparedFlow{def: def, cfg: cfg, plan: plan}
	nodes := map[string]*ir.Step{}
	trees := map[string][]string{}
	integrations := map[string]bool{}
	scopes := map[string]string{}
	for _, n := range plan.Steps {
		nodes[n.ID] = n
		s := cfg.Steps[n.ID]
		if len(s.Merge) > 0 {
			integrations[s.Worktree] = true
		}
		if n.Worker != "" && n.Worker != "claude-session" && n.Worker != devkit.Worker {
			f.warnings = append(f.warnings, n.ID+": requires an external worker")
		}
		if n.Budget != nil && (n.Budget.Tokens > 0 || n.Budget.CostMicros > 0) {
			f.warnings = append(f.warnings, n.ID+": Claude usage may be unavailable; token/cost caps cannot be guaranteed")
		}
		inspect := func(id, tree string, c devkit.Contract) {
			if tree != "" {
				trees[tree] = append(trees[tree], n.ID)
			}
			for _, pattern := range c.Allow {
				if other := scopes[pattern]; other != "" {
					f.warnings = append(f.warnings, id+" shares "+pattern+" with "+other)
				}
				scopes[pattern] = id
			}
		}
		if len(s.Merge) == 0 {
			inspect(n.ID, s.Worktree, s.Contract)
		}
		for _, role := range s.Agents {
			inspect(n.ID+"/"+role.Role, role.Worktree, role.Contract)
			if role.Worktree == "" && !role.Contract.ReadOnly && s.Execution == "parallel" {
				f.warnings = append(f.warnings, n.ID+"/"+role.Role+": shared workspace, restrict writes or assign a worktree")
			}
		}
	}
	for id, s := range cfg.Steps {
		if nodes[id] == nil {
			f.warnings = append(f.warnings, "unused binding "+id)
			continue
		}
		for _, name := range s.Merge {
			if name != "*" && (len(trees[name]) == 0 || name == s.Worktree) {
				return nil, fmt.Errorf("%s: unknown or recursive merge source %s", id, name)
			}
		}
		if s.Promote != "" && !integrations[s.Promote] {
			return nil, fmt.Errorf("%s: missing integration for %s", id, s.Promote)
		}
	}
	for tree, ids := range trees {
		if integrations[tree] {
			return nil, fmt.Errorf("integration worktree %s must be dedicated", tree)
		}
		if len(ids) > 1 {
			f.warnings = append(f.warnings, tree+": shared worktree; serialize "+strings.Join(ids, ", "))
		}
	}
	for _, loop := range plan.Loops {
		f.warnings = append(f.warnings, loop.From+" -> "+loop.To+": confirm an exit and retry bound")
	}
	sort.Strings(f.warnings)
	return f, nil
}
func (d *devMCP) preview(ctx context.Context, a flowArgs) (any, error) {
	f, err := d.prepare(a)
	if err != nil {
		return nil, err
	}
	if a.Suite == nil {
		tasks := []object{}
		for _, n := range f.plan.Steps {
			row := object{"step": n.ID, "kind": n.Kind, "next": n.Next}
			if n.Worker != "" {
				s := f.cfg.Steps[n.ID]
				row["worker"], row["results"], row["budget"] = n.Worker, n.Results, n.Budget
				row["contract"], row["worktree"], row["until"] = s.Contract, s.Worktree, s.Until
				row["merge"], row["promote"] = s.Merge, s.Promote
				row["generated"] = []string{s.Ok, s.Attempt, s.Outcome, s.Capture}
				if len(s.Agents) > 0 {
					row["execution"], row["completion"], row["judge"], row["quorum"] = s.Execution, s.Completion, s.Judge, s.Quorum
					roles := []object{}
					for _, r := range s.Agents {
						roles = append(roles, object{"role": r.Role, "contract": r.Contract, "until": r.Until, "results": r.Results, "worktree": r.Worktree, "skill": r.Skill, "instructionFile": r.Instruction})
					}
					row["agents"] = roles
				}
			}
			tasks = append(tasks, row)
		}
		return object{"steps": tasks, "loops": f.plan.Loops, "warnings": f.warnings, "deployed": false}, nil
	}
	var suite verify.Suite
	if err := decode(bytes.NewReader(a.Suite), &suite); err != nil {
		return nil, err
	}
	if len(suite.Cases) == 0 {
		return nil, errors.New("provide at least one mock case")
	}
	source := verify.Source{Format: f.def.Format, Source: f.def.Source}
	return verify.Compare(ctx, verify.Request{Before: source, After: source, Suite: suite})
}
