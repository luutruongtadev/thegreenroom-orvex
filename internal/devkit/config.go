// Package devkit runs the steps of a coding workflow as commands in a git
// worktree. A flow names its job steps; orvex.dev.yaml says what to run for
// each one.
package devkit

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// ConfigFile is the name of the file that binds flow steps to commands.
const ConfigFile = "orvex.dev.yaml"

// Worker is the worker name flows give to the steps this package runs.
const Worker = "agent-cmd"

// Config binds the steps of the flows in a project to commands.
type Config struct {
	// Tenant is the engine workspace; "dev" when empty.
	Tenant string `yaml:"tenant"`
	// Workers are the worker names (the Type of a service task) this kit runs.
	// Default: agent-cmd.
	Workers []string `yaml:"workers"`
	// Worktree gives every run its own git worktree and branch. It defaults
	// to true inside a git repository.
	Worktree *bool `yaml:"worktree"`
	// Steps maps a step name of the flow to what runs for it.
	Steps map[string]Step `yaml:"steps"`
}

// Step is what runs for one flow step.
type Step struct {
	Contract   Contract       `yaml:"contract"`
	Quorum     int            `yaml:"quorum"`
	Judge      string         `yaml:"judge"`
	Outcome    string         `yaml:"outcome"`
	Agents     []SessionAgent `yaml:"agents"`
	Execution  string         `yaml:"execution"`
	Completion string         `yaml:"completion"`
	// Worktree names the git worktree the step works in, so steps that run
	// side by side do not share files. Empty means the run's own worktree.
	// Each name is a branch orvex/<run>-<name> cut from the project's HEAD.
	// What the step leaves in a named worktree is committed for it when it
	// ends, so the branch carries the work. The run's own worktree is left to
	// your commands (the Commit step of the solo flow).
	Worktree string `yaml:"worktree"`
	// Merge lists worktree names whose branches are merged, one after the
	// other, into this step's worktree before anything runs. A conflict is
	// not an error: the step answers false (see Ok) and Capture receives the
	// conflicting files.
	Merge []string `yaml:"merge"`
	// Promote names a worktree whose branch is fast-forwarded into the branch
	// checked out in the project directory. It is the only step that touches
	// the main branch: put it after the approval.
	Promote string `yaml:"promote"`
	// Agent runs a coding agent, claude or codex, instead of Run: its tool
	// calls, tokens and cost appear as activities and count against the
	// step's budget. Prompt is what it is asked, with ${name} replaced by the
	// flow variable name and by ${round}, ${feedback}, ${step}, ${worktree}.
	Agent  string `yaml:"agent"`
	Prompt string `yaml:"prompt"`
	// Model, Args (extra command-line arguments) and Bin (the program, when
	// not on the PATH as claude or codex) tune the agent.
	Model string   `yaml:"model"`
	Args  []string `yaml:"args"`
	Bin   string   `yaml:"bin"`
	// Gate sends every tool call of a claude agent through the action rules
	// of the flow step (actions in YAML, orvex.actions in BPMN) before it
	// runs: allowed, denied, or held until a person approves.
	Gate bool `yaml:"gate"`
	// Run is a shell command. It sees ORVEX_RUN, ORVEX_STEP, ORVEX_WORKTREE
	// and every flow variable as ORVEX_VAR_<NAME>. Values reach the command
	// as environment variables only, never spliced into the command text.
	Run string `yaml:"run"`
	// Timeout stops the command and everything it started. Default 30m.
	Timeout time.Duration `yaml:"timeout"`
	// Env adds fixed environment variables.
	Env map[string]string `yaml:"env"`
	// Until is a check command, such as the test suite. When it fails, Run
	// is run again, up to Rounds times in all, with ORVEX_ROUND set and the
	// check's output in ORVEX_FEEDBACK, so an agent can fix what failed.
	Until  string `yaml:"until"`
	Rounds int    `yaml:"rounds"`
	// Ok names a bool result. With Until it tells whether the check passed.
	// Without, it is true when Run exits 0, and a failing exit is then an
	// answer for the flow to route on instead of an error of the job.
	Ok string `yaml:"ok"`
	// Attempt opts a session merge gate into routing clean test failures.
	// It names the integer output for this visit, counted by the engine.
	Attempt string `yaml:"attempt"`
	// Capture names a string result that receives the end of the output.
	Capture string `yaml:"capture"`
}

var validWorktree = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,30}$`)

// Load reads orvex.dev.yaml in dir, and adds the steps of every
// flows/*.dev.yaml next to it and those drawn into flows/*.bpmn as an orvex.dev
// property. A step name may be defined once.
func Load(dir string) (*Config, error) {
	c, err := readConfig(filepath.Join(dir, ConfigFile))
	if err != nil {
		return nil, err
	}
	extra, _ := filepath.Glob(filepath.Join(dir, "flows", "*.dev.yaml"))
	for _, path := range extra {
		more, err := readConfig(path)
		if err != nil {
			return nil, err
		}
		for name, step := range more.Steps {
			if _, dup := c.Steps[name]; dup {
				return nil, fmt.Errorf("%s: step %s is already defined", path, name)
			}
			if c.Steps == nil {
				c.Steps = map[string]Step{}
			}
			c.Steps[name] = step
		}
	}
	drawn, _ := filepath.Glob(filepath.Join(dir, "flows", "*.bpmn"))
	for _, path := range drawn {
		more, err := bpmnSteps(path)
		if err != nil {
			return nil, err
		}
		for name, step := range more {
			if _, dup := c.Steps[name]; dup {
				return nil, fmt.Errorf("%s: step %s is already defined", path, name)
			}
			if c.Steps == nil {
				c.Steps = map[string]Step{}
			}
			c.Steps[name] = step
		}
	}
	if c.Tenant == "" {
		c.Tenant = "dev"
	}
	if len(c.Workers) == 0 {
		c.Workers = []string{Worker}
	}
	return c, nil
}

func readConfig(path string) (*Config, error) { return readBindings(path, false) }
func readBindings(path string, session bool) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	dec := yaml.NewDecoder(bytesReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil && err != io.EOF {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for name, step := range c.Steps {
		if err := validateBinding(path, name, step, session); err != nil {
			return nil, err
		}
	}
	return &c, nil
}

func validateBinding(path, name string, s Step, session bool) error {
	if !session && (s.Contract.Enabled() || s.Outcome != "" || s.Judge != "" || s.Quorum != 0) {
		return fmt.Errorf("%s requires plugin mode", name)
	}
	if err := s.Contract.Validate(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if s.Agents != nil || s.Quorum != 0 || s.Judge != "" || s.Execution != "" || s.Completion != "" {
		if !session || len(s.Agents) == 0 {
			return fmt.Errorf("%s: %s requires nonempty agents in plugin mode", path, name)
		}
		return nil
	}
	if session && s.Contract.Enabled() && s.Run == "" && len(s.Merge) == 0 && s.Promote == "" {
		s.Run = "false"
	}
	if session && len(s.Merge) == 0 && s.Attempt != "" && s.Ok != "" && (s.Until != "" || len(s.Contract.Checks) > 0) {
		s.Attempt = ""
	}
	return validateStep(path, name, s)
}

func validateStep(where, name string, s Step) error {
	switch s.Agent {
	case "":
		if s.Run == "" && len(s.Merge) == 0 && s.Promote == "" {
			return fmt.Errorf("%s: step %s has no run", where, name)
		}
		if s.Prompt != "" || s.Gate || s.Model != "" || len(s.Args) > 0 || s.Bin != "" {
			return fmt.Errorf("%s: step %s: prompt, gate, model, args and bin need agent", where, name)
		}
	case Claude, Codex:
		if s.Prompt == "" || s.Run != "" {
			return fmt.Errorf("%s: step %s: an agent step has a prompt and no run", where, name)
		}
		if s.Gate && s.Agent != Claude {
			return fmt.Errorf("%s: step %s: gate needs claude, which asks before each tool call; codex has no such hook", where, name)
		}
	default:
		return fmt.Errorf("%s: step %s: agent is claude or codex, got %q", where, name, s.Agent)
	}
	for _, w := range append([]string{s.Worktree, s.Promote}, s.Merge...) {
		if w != "" && w != "*" && !validWorktree.MatchString(w) {
			return fmt.Errorf("%s: step %s: worktree names use a-z, 0-9 and -, got %q", where, name, w)
		}
	}
	if s.Promote == "*" {
		return fmt.Errorf("%s: step %s: promote needs one worktree name", where, name)
	}
	if len(s.Merge) > 0 && s.Worktree == "" {
		return fmt.Errorf("%s: step %s: merge needs a worktree of its own to merge into", where, name)
	}
	if s.Attempt != "" && (len(s.Merge) == 0 || s.Until == "" || s.Ok == "" || s.Attempt == s.Ok || s.Attempt == s.Capture) {
		return fmt.Errorf("%s: step %s: attempt requires merge, until, ok and a distinct output", where, name)
	}
	if s.Rounds < 0 || s.Rounds > 20 || (s.Rounds > 1 && s.Until == "") {
		return fmt.Errorf("%s: step %s: rounds needs until and must be 1 to 20", where, name)
	}
	return nil
}

// bpmnSteps reads the commands drawn into a BPMN file: the property
// orvex.dev on a service task holds its Step, as YAML or JSON.
func bpmnSteps(path string) (map[string]Step, error) { return embeddedSteps(path, false) }
func embeddedSteps(path string, session bool) (map[string]Step, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	steps := map[string]Step{}
	d := xml.NewDecoder(bytes.NewReader(data))
	task := ""
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return steps, nil
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "serviceTask":
				task = ""
				for _, a := range t.Attr {
					if a.Name.Local == "id" {
						task = a.Value
					}
				}
			case "property":
				var name, value string
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "name":
						name = a.Value
					case "value":
						value = a.Value
					}
				}
				if name != "orvex.dev" || task == "" {
					continue
				}
				var step Step
				dec := yaml.NewDecoder(strings.NewReader(value))
				dec.KnownFields(true)
				if err := dec.Decode(&step); err != nil {
					return nil, fmt.Errorf("%s: step %s: orvex.dev: %w", path, task, err)
				}
				if err := validateBinding(path, task, step, session); err != nil {
					return nil, err
				}
				if _, dup := steps[task]; dup {
					return nil, fmt.Errorf("%s: step %s has two orvex.dev properties", path, task)
				}
				steps[task] = step
			}
		case xml.EndElement:
			if t.Name.Local == "serviceTask" {
				task = ""
			}
		}
	}
}
