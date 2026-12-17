package devkit

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func git(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// workdir is where the steps of a run execute: a worktree of its own on the
// branch orvex/<first 8 characters of the run>, or the project directory when worktrees are off or the
// project is not a git repository with a commit.
func (r *Runner) workdir(cfg *Config, run string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if dir, ok := r.worktrees[run]; ok {
		return dir, nil
	}
	if r.worktrees == nil {
		r.worktrees = map[string]string{}
	}
	use := true
	if cfg.Worktree != nil {
		use = *cfg.Worktree
	}
	if _, err := git(r.Root, "rev-parse", "--verify", "HEAD"); err != nil {
		use = false
	}
	if !use {
		r.worktrees[run] = r.Root
		return r.Root, nil
	}
	top, err := git(r.Root, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("git: %s", top)
	}
	short := run[:min(len(run), 8)]
	dir := filepath.Join(r.Root, StateDir, "worktrees", short)
	if _, err := os.Stat(dir); err != nil {
		if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
			return "", err
		}
		if out, err := git(r.Root, "worktree", "add", "-b", "orvex/"+short, dir); err != nil {
			return "", fmt.Errorf("git worktree add: %s", out)
		}
		keepOut(top)
		if r.Logf != nil {
			r.Logf("run %s works in %s on branch orvex/%s", short, dir, short)
		}
	}
	r.worktrees[run] = dir
	return dir, nil
}

// keepOut stops git from showing the kit's own state as changes.
func keepOut(top string) {
	path, err := git(top, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(top, path)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), StateDir+"/") {
		return
	}
	os.MkdirAll(filepath.Dir(path), 0o755)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "\n%s/\n", StateDir)
}
