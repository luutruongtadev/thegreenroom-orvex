package devkit

import (
	"fmt"
	"strings"
	"sync"
)

// promoting serializes updates of the main branch: they are one queue even
// when several runs reach their last step together.
var promoting sync.Mutex

// merge brings the branches of the named worktrees into the worktree into,
// one at a time. A conflict is returned as text and leaves the worktree as it
// was before that merge; only a failure of git itself is an error.
func (r *Runner) merge(cfg *Config, run, into string, names []string) (string, error) {
	dir, err := r.workdir(cfg, run, into)
	if err != nil {
		return "", err
	}
	names, err = r.expand(dir, run, into, names)
	if err != nil {
		return "", err
	}
	for _, name := range names {
		branch := "orvex/" + branchName(run, name)
		if _, err := git(dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err != nil {
			return "", fmt.Errorf("cannot merge %q: branch %s does not exist (has its step run?)", name, branch)
		}
		out, err := git(dir, "merge", "--no-ff", "-m", "Merge "+branch, branch)
		if err == nil {
			continue
		}
		files, _ := git(dir, "diff", "--name-only", "--diff-filter=U")
		if files == "" {
			git(dir, "merge", "--abort")
			return "", fmt.Errorf("git merge %s: %s", branch, out)
		}
		git(dir, "merge", "--abort")
		return fmt.Sprintf("merging %s conflicts in: %s", branch, strings.Join(strings.Fields(files), ", ")), nil
	}
	return "", nil
}

// promote fast-forwards the branch checked out in the project directory to
// the branch of a worktree. It refuses when the main branch moved meanwhile,
// so nothing is ever overwritten.
func (r *Runner) promote(run, name string) error {
	return r.promoteRef(run, name, "")
}
func (r *Runner) promoteRef(run, name, tested string) error {
	promoting.Lock()
	defer promoting.Unlock()
	branch := "orvex/" + branchName(run, name)
	if _, err := git(r.Root, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err != nil {
		return fmt.Errorf("cannot promote %q: branch %s does not exist", name, branch)
	}
	if tested != "" {
		sha, err := git(r.Root, "rev-parse", "--verify", "refs/heads/"+branch)
		if err != nil || sha != tested {
			return fmt.Errorf("integration changed since approval, rerun tests")
		}
		branch = tested
	}
	if out, err := git(r.Root, "merge", "--ff-only", branch); err != nil {
		return fmt.Errorf("cannot fast-forward the main branch to %s (it moved or has local changes): %s", branch, out)
	}
	return nil
}

// expand replaces "*" by every other named worktree of the run that has a
// branch, in name order, so a diagram can gain a fourth agent without any
// change to the merge step.
func (r *Runner) expand(dir, run, into string, names []string) ([]string, error) {
	var out []string
	for _, n := range names {
		if n != "*" {
			out = append(out, n)
			continue
		}
		prefix := "orvex/" + branchName(run, "") + "-"
		list, err := git(dir, "for-each-ref", "--format=%(refname:short)", "refs/heads/"+prefix+"*")
		if err != nil {
			return nil, fmt.Errorf("git for-each-ref: %s", list)
		}
		for _, ref := range strings.Fields(list) {
			if name := strings.TrimPrefix(ref, prefix); name != into {
				out = append(out, name)
			}
		}
	}
	return out, nil
}
