package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/devkit"
)

type evidence struct {
	Step     string    `json:"step"`
	Role     string    `json:"role,omitempty"`
	Revision int64     `json:"revision"`
	Time     time.Time `json:"time"`
	Files    []string  `json:"files,omitempty"`
	devkit.GateReport
}

func (j *sessionJob) contract() devkit.Contract {
	if j.Assignment != "" {
		return j.Role.Contract
	}
	return j.Step.Contract
}
func (st *flowState) record(j *sessionJob, g devkit.GateReport, files []string) {
	st.History = append(st.History, evidence{j.Cmd.Step, j.Role.Role, j.Cmd.Revision, time.Now().UTC(), files, g})
}
func (st *flowState) pin(name, sha string) {
	if name == "" {
		return
	}
	if st.Pins == nil {
		st.Pins = map[string]string{}
	}
	st.Pins[name] = sha
}
func (d *devMCP) inspect(ctx context.Context, st *flowState, j *sessionJob, out object) (string, error) {
	c := j.contract()
	tree, until, ok := j.Step.Worktree, j.Step.Until, j.Step.Ok
	if j.Assignment != "" {
		tree, until, ok = j.Role.Worktree, j.Role.Until, j.Role.Ok
	}
	sha, err := devkit.Head(j.Dir)
	if err != nil {
		return "", err
	}
	var files []string
	report := devkit.GateReport{Commit: sha, Outcome: "blocked"}
	if c.Enabled() {
		files, err = c.Audit(j.Dir, st.Base)
	}
	pass := false
	if err == nil {
		report.Checks, pass, err = c.Verify(ctx, j.Dir, sha, until)
	}
	if h, e := devkit.Head(j.Dir); e != nil || h != sha {
		err = errors.New("candidate moved during verification")
	}
	if err == nil && !pass {
		report.Outcome = "check_failed"
		last := report.Checks[len(report.Checks)-1]
		report.Detail = fmt.Sprintf("%s (exit %d) %s", last.ID, last.Exit, last.Detail)
		if ok == "" {
			err = errors.New(report.Detail)
		}
	}
	if err == nil && tree != "" {
		err = d.runner.RecordBranch(j.Run, tree, j.Dir)
	}
	if err != nil {
		report.Detail = err.Error()
		st.record(j, report, files)
		if e := d.save(j.Run, st); e != nil {
			return "", e
		}
		return "", err
	}
	if pass {
		report.Outcome = "passed"
		st.pin(tree, sha)
	} else {
		st.pin(tree, "")
	}
	if ok != "" && (until != "" || len(c.Checks) > 0) {
		out[ok] = pass
	}
	st.record(j, report, files)
	if tree == "" {
		sha = ""
	}
	return sha, nil
}
func (st *flowState) feedback(step string) string {
	for n := len(st.History) - 1; n >= 0; n-- {
		h := st.History[n]
		if h.Step == step {
			if h.Outcome != "passed" && strings.TrimSpace(h.Detail) != "" {
				return h.Detail
			}
			break
		}
	}
	return st.Feedback
}
func visits(path []string, name string) int {
	n := 0
	for _, v := range path {
		if v == name {
			n++
		}
	}
	return n
}

// Two active writers must never share a named branch, even across BPMN tasks.
func (d *devMCP) busy(run, name string) bool {
	if name == "" {
		return false
	}
	for _, active := range d.jobs {
		if active.Run != run {
			continue
		}
		tree := active.Step.Worktree
		if active.Assignment != "" {
			tree = active.Role.Worktree
		}
		if tree == name {
			return true
		}
	}
	return false
}
