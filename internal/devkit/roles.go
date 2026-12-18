package devkit

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
)

// SessionAgent is a role within one job. Only the plugin dispatches roles.
// Results are disjoint names from the BPMN task's result schema.
type SessionAgent struct {
	Role        string   `yaml:"role"`
	Skill       string   `yaml:"skill"`
	Instruction string   `yaml:"instruction"`
	Prompt      string   `yaml:"prompt"`
	Worktree    string   `yaml:"worktree"`
	Results     []string `yaml:"results"`
	Until       string   `yaml:"until"`
	Ok          string   `yaml:"ok"`
}

var roleName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// PrepareRoles freezes instructions with the run. Never resolve files relative
// to a subagent's working directory or accept a path escaping the project.
func (c *Config) PrepareRoles(root string, plan *ir.Plan) error {
	nodes := map[string]*ir.Step{}
	for _, n := range plan.Steps {
		nodes[n.ID] = n
	}
	for name, s := range c.Steps {
		if len(s.Agents) == 0 {
			continue
		}
		n := nodes[name]
		if n == nil || (n.Worker != "claude-session" && n.Worker != Worker) {
			return fmt.Errorf("%s: agents require a session job", name)
		}
		if s.Execution == "" {
			s.Execution = "sequential"
		}
		if (s.Execution != "parallel" && s.Execution != "sequential") || (s.Completion != "" && s.Completion != "all") {
			return fmt.Errorf("%s: use sequential or parallel execution and completion all", name)
		}
		if len(s.Merge) > 0 || s.Promote != "" || s.Agent != "" || s.Run != "" || s.Worktree != "" || s.Capture != "" || s.Attempt != "" || s.Prompt != "" || s.Gate || len(s.Args) > 0 || s.Model != "" || s.Bin != "" || s.Timeout != 0 || s.Rounds != 0 || len(s.Env) > 0 {
			return fmt.Errorf("%s: configure work and checks on the agents, keep integration and promotion separate", name)
		}
		if s.Until != "" || s.Ok != "" {
			if len(s.Agents) != 1 || s.Agents[0].Until != "" || s.Agents[0].Ok != "" {
				return fmt.Errorf("%s: specify until and ok per role", name)
			}
			s.Agents[0].Until, s.Agents[0].Ok = s.Until, s.Ok
			s.Until, s.Ok = "", ""
		}
		roles, outputs, trees := map[string]bool{}, map[string]bool{}, map[string]bool{}
		for k := range s.Agents {
			a := &s.Agents[k]
			if !roleName.MatchString(a.Role) || roles[a.Role] {
				return fmt.Errorf("%s: invalid or duplicate role %q", name, a.Role)
			}
			roles[a.Role] = true
			if a.Worktree != "" {
				if !validWorktree.MatchString(a.Worktree) || (s.Execution == "parallel" && trees[a.Worktree]) {
					return fmt.Errorf("%s: invalid or shared parallel worktree %q", name, a.Worktree)
				}
				trees[a.Worktree] = true
			}
			if a.Instruction != "" {
				if a.Prompt != "" || !filepath.IsLocal(a.Instruction) {
					return fmt.Errorf("%s: use a project-local instruction file or prompt", name)
				}
				text, err := instruction(root, a.Instruction)
				if err != nil {
					return fmt.Errorf("%s/%s: %w", name, a.Role, err)
				}
				a.Prompt = text
			}
			if a.Ok != "" && (strings.TrimSpace(a.Until) == "" || n.Results[a.Ok] != "bool") {
				return fmt.Errorf("%s: ok requires until and a boolean output", name)
			}
			keys := append([]string{}, a.Results...)
			if a.Ok != "" {
				keys = append(keys, a.Ok)
			}
			for _, key := range keys {
				if n.Results[key] == "" || outputs[key] || strings.Contains(key, ".") {
					return fmt.Errorf("%s: unknown or duplicate result %q", name, key)
				}
				outputs[key] = true
			}
		}
		for key := range n.Results {
			if !outputs[strings.Split(key, ".")[0]] {
				return fmt.Errorf("%s: unassigned result %q", name, key)
			}
		}
		c.Steps[name] = s
	}
	return nil
}

func instruction(dir, path string) (string, error) {
	root, e := os.OpenRoot(dir)
	if e != nil {
		return "", e
	}
	defer root.Close()
	info, e := root.Stat(path)
	if e != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("missing or unsafe instruction %s", path)
	}
	f, e := root.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 65537))
	if e != nil || len(b) > 65536 || strings.TrimSpace(string(b)) == "" {
		return "", errors.New("instruction must contain 1–65536 bytes of text")
	}
	return string(b), nil
}

// SessionCheck executes only the command captured from the reviewed binding.
// An unavailable command, timeout or changed checkout is not a negative vote.
func SessionCheck(ctx context.Context, dir, command string) (bool, error) {
	before, err := Head(dir)
	if err != nil || clean(dir) != nil {
		return false, errors.New("commit changes before the configured check")
	}
	code, err := execute(ctx, defaultTimeout, dir, command, os.Environ(), io.Discard)
	after, e := Head(dir)
	if err != nil || ctx.Err() != nil || code < 0 || code >= 126 || e != nil || before != after || clean(dir) != nil {
		return false, errors.New("check unavailable or checkout changed")
	}
	return code == 0, nil
}
