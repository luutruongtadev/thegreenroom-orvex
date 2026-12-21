package devkit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// SessionConfig only reads bindings for this model. It never dispatches Run or Agent.
func SessionConfig(root, file string) (*Config, error) {
	c := &Config{Steps: map[string]Step{}}
	for _, path := range []string{filepath.Join(root, ConfigFile), strings.TrimSuffix(file, filepath.Ext(file)) + ".dev.yaml", file} {
		var steps map[string]Step
		var err error
		if path == file {
			if filepath.Ext(file) != ".bpmn" {
				continue
			}
			steps, err = embeddedSteps(path, true)
		} else {
			cfg, e := readBindings(path, true)
			if errors.Is(e, os.ErrNotExist) {
				continue
			}
			if e != nil {
				return nil, e
			}
			steps = cfg.Steps
		}
		if err != nil {
			return nil, err
		}
		for k, v := range steps {
			if _, ok := c.Steps[k]; ok {
				return nil, fmt.Errorf("duplicate binding for %s", k)
			}
			c.Steps[k] = v
		}
	}
	return c, nil
}

func Head(dir string) (string, error)   { return git(dir, "rev-parse", "--verify", "HEAD") }
func Branch(dir string) (string, error) { return git(dir, "symbolic-ref", "HEAD") }
func clean(dir string) error {
	status, err := git(dir, "status", "--porcelain")
	if err != nil || status != "" {
		return errors.New("commit or stash local changes before continuing")
	}
	return nil
}

// SessionDir accepts a native Claude worktree from this repository. For
// integration or clients without native isolation use the named Dev Kit branch.
func (r *Runner) SessionDir(cfg *Config, run string, s Step, native string) (string, error) {
	if s.Promote == "" {
		name := "orvex/" + branchName(run, s.Worktree)
		dir := filepath.Join(r.Root, StateDir, "worktrees", branchName(run, s.Worktree))
		if info, e := os.Lstat(dir); e == nil {
			ref, err := Branch(dir)
			if !info.IsDir() || err != nil || ref != "refs/heads/"+name {
				return "", fmt.Errorf("unexpected session branch in %s", dir)
			}
			return dir, nil
		} else if !os.IsNotExist(e) {
			return "", e
		}
		// A cleanly removed worktree can be reattached to the existing ref.
		// Never reset a branch or prune a missing but still registered checkout.
		if _, err := git(r.Root, "show-ref", "--verify", "--quiet", "refs/heads/"+name); err == nil {
			if _, err = git(r.Root, "worktree", "add", dir, name); err != nil {
				return "", fmt.Errorf("inspect git worktree list before restoring %s", name)
			}
			return dir, nil
		}
	}

	// A different agent may claim each revision. Reuse the named branch
	// feeding a rework gate rather than starting over in a fresh checkout.
	if s.Worktree != "" && (s.Contract.Enabled() || s.Attempt != "") {
		return r.workdir(cfg, run, s.Worktree)
	}
	if s.Worktree != "" && cfg != nil {
		for _, gate := range cfg.Steps {
			if gate.Attempt != "" && (slices.Contains(gate.Merge, s.Worktree) || slices.Contains(gate.Merge, "*")) {
				return r.workdir(cfg, run, s.Worktree)
			}
		}
	}
	if native != "" && native != r.Root && s.Worktree != "" && len(s.Merge) == 0 && s.Promote == "" {
		common, err := git(native, "rev-parse", "--path-format=absolute", "--git-common-dir")
		own, e := git(r.Root, "rev-parse", "--path-format=absolute", "--git-common-dir")
		top, t := git(native, "rev-parse", "--show-toplevel")
		if err == nil && e == nil && t == nil && own == common && top != r.Root {
			return top, nil
		}
	}
	if s.Promote != "" {
		return r.Root, nil
	}
	return r.workdir(cfg, run, s.Worktree)
}

// RecordBranch pins a native worktree's commit under the name merge expects.
func (r *Runner) RecordBranch(run, name, dir string) error {
	if name == "" {
		return nil
	}
	if err := clean(dir); err != nil {
		return err
	}
	sha, err := Head(dir)
	if err != nil {
		return err
	}
	ref := "refs/heads/orvex/" + branchName(run, name)
	if own, _ := Branch(dir); own == ref {
		return nil
	}
	if existing, _ := git(r.Root, "rev-parse", "--verify", ref); existing == sha {
		return nil
	}
	_, err = git(r.Root, "update-ref", ref, sha, "")
	return err
}

// ErrCheckFailed only denotes a normal non-zero exit with a clean, unchanged
// checkout. A timeout, missing command or Git error requires intervention.
var ErrCheckFailed = errors.New("integration check failed")

type GateReport struct {
	Outcome string        `json:"outcome"`
	Commit  string        `json:"commit,omitempty"`
	Queue   []string      `json:"queue"`
	Checks  []CheckResult `json:"checks,omitempty"`
	Detail  string        `json:"detail,omitempty"`
}

func (r *Runner) Integration(ctx context.Context, c *Config, run string, s Step, base, prior string, pins map[string]string) (GateReport, error) {
	report := GateReport{Outcome: "blocked"}
	if len(s.Merge) == 0 || s.Worktree == "" || s.Until == "" {
		return report, errors.New("configure merge, worktree and until")
	}
	if head, e := Head(r.Root); e != nil || head != base {
		report.Outcome = "stale_base"
		return report, errors.New("base moved")
	}
	dir, e := r.workdir(c, run, s.Worktree)
	if e != nil {
		return report, e
	}
	if prior == "" {
		prior = base
	}
	if h, e := Head(dir); e != nil || h != prior || clean(dir) != nil {
		return report, errors.New("integration workspace changed")
	}
	names, e := r.expand(dir, run, s.Worktree, s.Merge)
	if e != nil || len(names) == 0 {
		return report, errors.New("empty merge queue")
	}
	for _, name := range names {
		ref := "refs/heads/orvex/" + branchName(run, name)
		if h, e := git(dir, "rev-parse", "--verify", ref); e != nil || pins[name] == "" || pins[name] != h || name == s.Worktree {
			return report, fmt.Errorf("unverified or changed branch %q", name)
		}
		report.Queue = append(report.Queue, name+"@"+pins[name])
	}
	report.Commit = prior
	for _, name := range names {
		if _, e := git(dir, "merge", "--no-ff", "-m", "Integrate "+name, pins[name]); e != nil {
			files, _ := git(dir, "diff", "--name-only", "--diff-filter=U")
			if _, abort := git(dir, "merge", "--abort"); abort != nil || files == "" {
				return report, fmt.Errorf("merge %s failed; inspect integration worktree", name)
			}
			report.Outcome = "conflict"
			report.Detail = fmt.Sprintf("%s: %.512s", name, files)
			return report, ErrCheckFailed
		}
		if report.Commit, e = Head(dir); e != nil {
			return report, e
		}
	}
	if s.Contract.Enabled() {
		if _, e := s.Contract.Audit(dir, base); e != nil {
			return report, e
		}
	}
	var pass bool
	report.Checks, pass, e = s.Contract.Verify(ctx, dir, report.Commit, s.Until)
	if e != nil {
		return report, e
	}
	if h, e := Head(dir); e != nil || h != report.Commit || clean(dir) != nil {
		return report, errors.New("integration changed during verification")
	}
	if !pass {
		report.Outcome = "integration_failed"
		last := report.Checks[len(report.Checks)-1]
		if last.ID == "build" {
			report.Outcome = "build_failed"
		}
		report.Detail = fmt.Sprintf("%s (exit %d) %s", last.ID, last.Exit, last.Detail)
		return report, ErrCheckFailed
	}
	report.Outcome = "passed"
	return report, nil
}

func (r *Runner) PromoteChecked(run, name, branch, base, tested string) error {
	current, err := Head(r.Root)
	ref, e := Branch(r.Root)
	if err != nil || e != nil || current != base || ref != branch || tested == "" {
		return errors.New("base changed or approval missing, review integration again")
	}
	// Claude leaves its native worktrees under the checkout. Ignore only
	// untracked worktree metadata, without changing the user's gitignore.
	tracked, err := git(r.Root, "status", "--porcelain", "--untracked-files=no")
	if err != nil || tracked != "" {
		return errors.New("commit or stash tracked changes before promotion")
	}
	other, err := git(r.Root, "status", "--porcelain", "--", ".", ":(exclude).claude/worktrees")
	if err != nil || other != "" {
		return errors.New("move untracked files out of the checkout before promotion")
	}
	return r.promoteRef(run, name, tested)
}
