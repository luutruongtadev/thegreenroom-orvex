package devkit

import (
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
	Contract    Contract `yaml:"contract"`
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
			if n := nodes[name]; n != nil {
				fields := map[string]bool{}
				for _, binding := range [][2]string{{s.Ok, "bool"}, {s.Attempt, "int"}, {s.Outcome, "string"}, {s.Capture, "string"}} {
					k := binding[0]
					if k != "" && (fields[k] || n.Results[k] != binding[1]) {
						return fmt.Errorf("%s: invalid generated field %s", name, k)
					}
					fields[k] = true
				}
				if s.Ok != "" && s.Until == "" && len(s.Contract.Checks) == 0 {
					return fmt.Errorf("%s: ok needs checks or until", name)
				}
				if s.Outcome != "" && len(s.Merge) == 0 || s.Promote != "" && s.Contract.Enabled() || len(s.Merge) > 0 && s.Until == "" {
					return fmt.Errorf("%s: configure outcome and until on integration only", name)
				}
			}
			continue
		}
		n := nodes[name]
		if n == nil || (n.Worker != "claude-session" && n.Worker != Worker) {
			return fmt.Errorf("%s: agents require a session job", name)
		}
		if s.Execution == "" {
			s.Execution = "sequential"
		}
		if s.Completion == "" {
			s.Completion = "all"
		}
		vote := s.Completion != "all"
		if s.Execution != "parallel" && s.Execution != "sequential" || vote && s.Execution != "parallel" {
			return fmt.Errorf("%s: invalid execution", name)
		}
		switch s.Completion {
		case "all", "any", "competitive", "quorum", "first-success":
		default:
			return fmt.Errorf("%s: invalid completion", name)
		}
		if s.Completion == "quorum" && (s.Quorum <= len(s.Agents)/2 || s.Quorum > len(s.Agents)) || s.Completion != "quorum" && s.Quorum != 0 {
			return fmt.Errorf("%s: quorum requires a strict majority", name)
		}
		if (s.Completion == "first-success" || s.Completion == "competitive") != (strings.TrimSpace(s.Judge) != "") {
			return fmt.Errorf("%s: judge required only for first-success and competitive", name)
		}
		if s.Contract.Enabled() || s.Outcome != "" {
			return fmt.Errorf("%s: use per-role contracts", name)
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
			if err := a.Contract.Validate(); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			if vote {
				if a.Worktree != "" || a.Until != "" || a.Ok != "" || a.Contract.Enabled() {
					return fmt.Errorf("%s: alternate completion is for read-only roles with common results", name)
				}
				a.Contract.ReadOnly = true
				outputs = map[string]bool{}
			}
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
			if a.Ok != "" && (strings.TrimSpace(a.Until) == "" && len(a.Contract.Checks) == 0 || n.Results[a.Ok] != "bool") {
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
			if vote {
				for key := range n.Results {
					if !outputs[strings.Split(key, ".")[0]] {
						return fmt.Errorf("%s: each voting role must return the full schema", name)
					}
				}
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
