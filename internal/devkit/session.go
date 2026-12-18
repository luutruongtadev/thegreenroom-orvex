package devkit

import (
	"context"
	"errors"
	"fmt"
	"io"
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
	// A different agent may claim each revision. Reuse the named branch
	// feeding a rework gate rather than starting over in a fresh checkout.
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

func (r *Runner) Integration(ctx context.Context, c *Config, run string, s Step) (string, error) {
	if len(s.Merge) == 0 || s.Worktree == "" || s.Until == "" {
		return "", errors.New("configure merge, worktree and until on the integration step")
	}
	dir, err := r.workdir(c, run, s.Worktree)
	if err != nil {
		return "", err
	}
	if err = clean(dir); err != nil {
		return "", err
	}
	conflict, err := r.merge(c, run, s.Worktree, s.Merge)
	if err != nil {
		return "", err
	}
	if conflict != "" {
		return "", errors.New(conflict)
	}
	before, err := Head(dir)
	if err != nil {
		return "", err
	}
	code, err := execute(ctx, defaultTimeout, dir, s.Until, os.Environ(), io.Discard)
	after, e := Head(dir)
	if err != nil || ctx.Err() != nil || code < 0 || code >= 126 || e != nil || before != after || clean(dir) != nil {
		return "", errors.New("integration check failed or changed the worktree, fix it and retry merge_gate")
	}
	if code != 0 {
		return "", fmt.Errorf("%w (exit %d)", ErrCheckFailed, code)
	}
	return after, nil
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
