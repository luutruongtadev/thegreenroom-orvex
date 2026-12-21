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

// branchName is the short name of a run's worktree and, after "orvex/", of its
// branch: the first 8 characters of the run, plus -name for a named one.
func branchName(run, name string) string {
	short := run[:min(len(run), 8)]
	if name != "" {
		short += "-" + name
	}
	return short
}

// workdir is where the steps of a run execute: a worktree of its own on the
// branch orvex/<first 8 characters of the run>, or the project directory when worktrees are off or the
// project is not a git repository with a commit.
func (r *Runner) workdir(cfg *Config, run, name string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := run + "/" + name
	if dir, ok := r.worktrees[key]; ok {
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
		if name != "" {
			return "", fmt.Errorf("worktree %q needs a git repository with a commit and worktrees on", name)
		}
		r.worktrees[key] = r.Root
		return r.Root, nil
	}
	top, err := git(r.Root, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("git: %s", top)
	}
	short := branchName(run, name)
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
	r.worktrees[key] = dir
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

// commitAll records what a step left in a named worktree, so the branch
// carries the work the merge gate will merge. It does nothing when there is
// no change. Git's identity is used when set, else a neutral one.
func commitAll(dir, message string) error {
	if _, err := git(dir, "add", "-A"); err != nil {
		return err
	}
	if out, _ := git(dir, "status", "--porcelain"); out == "" {
		return nil
	}
	args := []string{"-c", "user.name=orvex", "-c", "user.email=orvex@localhost"}
	if name, _ := git(dir, "config", "user.name"); name != "" {
		args = nil
	}
	if out, err := git(dir, append(args, "commit", "-q", "-m", message)...); err != nil {
		return fmt.Errorf("git commit: %s", out)
	}
	return nil
}
