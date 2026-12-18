package devkit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Contract is local to Claude Code. Patterns are repository relative.
type Contract struct {
	RequireChanges bool     `yaml:"requireChanges" json:"requireChanges,omitempty"`
	Allow          []string `yaml:"allow" json:"allow,omitempty"`
	Deny           []string `yaml:"deny" json:"deny,omitempty"`
	Checks         []Check  `yaml:"checks" json:"checks,omitempty"`
	ReadOnly       bool     `yaml:"readonly" json:"readonly,omitempty"`
}
type Check struct {
	ID      string `yaml:"id" json:"id"`
	Command string `yaml:"command" json:"command"`
	Seconds int    `yaml:"seconds" json:"seconds,omitempty"`
}
type CheckResult struct {
	ID     string `json:"id"`
	Exit   int    `json:"exit"`
	Millis int64  `json:"ms"`
	Detail string `json:"detail,omitempty"`
}

func (c Contract) Enabled() bool {
	return c.RequireChanges || c.ReadOnly || len(c.Allow)+len(c.Deny)+len(c.Checks) > 0
}
func (c Contract) Validate() error {
	if c.ReadOnly && c.RequireChanges {
		return errors.New("read-only roles cannot require changes")
	}
	for _, p := range append(append([]string{}, c.Allow...), c.Deny...) {
		if p == "" || p == "." || path.Clean(p) != p || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "../") || p == ".." || strings.Contains(p, "\\") || strings.Contains(strings.TrimSuffix(p, "/**"), "**") && p != "**" {
			return fmt.Errorf("invalid scope pattern %q", p)
		}
		if _, err := path.Match(p, ""); err != nil {
			return err
		}
	}
	seen := map[string]bool{"until": true}
	for _, v := range c.Checks {
		if !roleName.MatchString(v.ID) || seen[v.ID] || strings.TrimSpace(v.Command) == "" || v.Seconds < 0 || v.Seconds > 100 {
			return fmt.Errorf("invalid or duplicate check %q (seconds 1..100 or omitted)", v.ID)
		}
		seen[v.ID] = true
	}
	return nil
}
func matchFile(patterns []string, file string) bool {
	for _, pat := range patterns {
		if pat == "**" {
			return true
		}
		if dir, recursive := strings.CutSuffix(pat, "/**"); recursive {
			for parent := path.Dir(file); parent != "." && parent != "/"; parent = path.Dir(parent) {
				if ok, _ := path.Match(dir, parent); ok {
					return true
				}
			}
		} else if ok, _ := path.Match(pat, file); ok {
			return true
		}
	}
	return false
}
func (c Contract) Permits(file string) bool {
	return !c.ReadOnly && filepath.IsLocal(file) && !matchFile(c.Deny, file) && (len(c.Allow) == 0 || matchFile(c.Allow, file))
}
func (c Contract) ToolAllowed(dir, tool string, args map[string]any) bool {
	if c.ReadOnly {
		return tool == "Read" || tool == "Grep" || tool == "Glob"
	}
	if !c.Enabled() {
		return true
	}
	switch tool {
	case "Edit", "Write", "MultiEdit", "NotebookEdit":
		file, _ := args["file_path"].(string)
		if tool == "NotebookEdit" {
			file, _ = args["notebook_path"].(string)
		}
		if file == "" {
			return false
		}
		if !filepath.IsAbs(file) {
			file = filepath.Join(dir, file)
		}
		rel, e := filepath.Rel(dir, file)
		return e == nil && c.Permits(filepath.ToSlash(rel))
	}
	return true
}
func (c Contract) Audit(dir, base string) ([]string, error) {
	if base == "" {
		return nil, errors.New("scope requires a Git baseline")
	}
	if err := clean(dir); err != nil {
		return nil, err
	}
	if _, e := git(dir, "merge-base", "--is-ancestor", base, "HEAD"); e != nil {
		return nil, errors.New("candidate does not descend from baseline")
	}
	b, e := exec.Command("git", "-C", dir, "diff", "--name-only", "--no-renames", "-z", base, "HEAD", "--").Output()
	if e != nil {
		return nil, e
	}
	var files []string
	for _, f := range strings.Split(string(b), "\x00") {
		if f == "" {
			continue
		}
		if !utf8.ValidString(f) || !c.Permits(f) {
			return nil, fmt.Errorf("scope violation: %q", f)
		}
		files = append(files, f)
	}
	if c.RequireChanges && len(files) == 0 {
		return nil, errors.New("task requires committed changes relative to the run baseline")
	}
	return files, nil
}

// Bound diagnostic data, never persist the process environment or full logs.
type excerpt []byte

func (b *excerpt) Write(p []byte) (int, error) {
	*b = append(*b, p[:min(len(p), 1024-len(*b))]...)
	return len(p), nil
}
func (c Contract) Run(ctx context.Context, dir, until string) ([]CheckResult, bool, error) {
	checks := append([]Check{}, c.Checks...)
	if until != "" {
		checks = append(checks, Check{ID: "until", Command: until})
	}
	var report []CheckResult
	for _, v := range checks {
		before, e := Head(dir)
		if e != nil || clean(dir) != nil {
			return report, false, errors.New("commit changes before checking")
		}
		duration := defaultTimeout
		if v.Seconds > 0 {
			duration = time.Duration(v.Seconds) * time.Second
		}
		var out excerpt
		start := time.Now()
		code, e := execute(ctx, duration, dir, v.Command, checkEnv(), &out)
		after, err := Head(dir)
		result := CheckResult{ID: v.ID, Exit: code, Millis: time.Since(start).Milliseconds()}
		if code != 0 {
			detail := strings.ToValidUTF8(string(out), "?")
			for _, secret := range []string{"token", "password", "credential", "secret", "authorization", "api_key", "private key", "bearer ", "ghp_", "sk-"} {
				if strings.Contains(strings.ToLower(detail), secret) {
					detail = "[redacted]"
					break
				}
			}
			result.Detail = detail
		}
		report = append(report, result)
		if e != nil || ctx.Err() != nil || code < 0 || code >= 126 || err != nil || before != after || clean(dir) != nil {
			return report, false, fmt.Errorf("check %s unavailable or checkout changed", v.ID)
		}
		if code != 0 {
			return report, false, nil
		}
	}
	return report, true, nil
}

// Judge receives untrusted candidate data as JSON, never shell source.
// A zero exit accepts a candidate. A competitive judge also prints its score.
func Judge(ctx context.Context, dir, command, data string, rank bool) (int, error) {
	var out excerpt
	cmd := shellCommand(command)
	cmd.Dir = dir
	cmd.Env = append(checkEnv(), "ORVEX_RESULT="+data)
	cmd.Stdout = &out
	code, e := executeCmd(ctx, 30*time.Second, cmd)
	if e != nil || code < 0 || code >= 126 || ctx.Err() != nil {
		return -1, errors.New("judge unavailable")
	}
	if code != 0 {
		return -1, nil
	}
	if !rank {
		return 0, nil
	}
	score, e := strconv.Atoi(strings.TrimSpace(string(out)))
	if e != nil || score < 0 || score > 100 {
		return -1, errors.New("judge must print an integer 0..100")
	}
	return score, nil
}

// Evaluate explicit checks against committed files in a disposable checkout.
// The reviewed shell remains trusted and runs as the developer.
func (c Contract) Verify(ctx context.Context, dir, sha, until string) ([]CheckResult, bool, error) {
	if len(c.Checks) == 0 {
		return c.Run(ctx, dir, until)
	}
	temp, e := os.MkdirTemp("", "orvex-check-")
	if e != nil {
		return nil, false, e
	}
	defer os.RemoveAll(temp)
	if _, e = git(dir, "worktree", "add", "--detach", temp, sha); e != nil {
		return nil, false, errors.New("cannot stage check checkout")
	}
	defer git(dir, "worktree", "remove", "--force", temp)
	return c.Run(ctx, temp, until)
}

// Do not propagate the plugin database or common provider credentials into tests.
func checkEnv() []string {
	var env []string
	for _, item := range os.Environ() {
		k, _, _ := strings.Cut(item, "=")
		switch strings.ToUpper(k) {
		case "ORVEX_RESULT", "ORVEX_PLUGIN_DATABASE_URL", "ORVEX_TEST_DB", "DATABASE_URL", "GH_TOKEN", "GITHUB_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "OPENAI_API_KEY":
			continue
		}
		env = append(env, item)
	}
	return env
}
