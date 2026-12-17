// Package devkit runs the steps of a coding workflow as commands in a git
// worktree. A flow names its job steps; orvex.dev.yaml says what to run for
// each one.
package devkit

import (
	"fmt"
	"os"
	"path/filepath"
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
	// Worktree gives every run its own git worktree and branch. It defaults
	// to true inside a git repository.
	Worktree *bool `yaml:"worktree"`
	// Steps maps a step name of the flow to what runs for it.
	Steps map[string]Step `yaml:"steps"`
}

// Step is what runs for one flow step.
type Step struct {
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
	// Capture names a string result that receives the end of the output.
	Capture string `yaml:"capture"`
}

// Load reads the configuration in dir.
func Load(dir string) (*Config, error) {
	data, err := os.ReadFile(filepath.Join(dir, ConfigFile))
	if err != nil {
		return nil, err
	}
	var c Config
	dec := yaml.NewDecoder(bytesReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("%s: %w", ConfigFile, err)
	}
	if c.Tenant == "" {
		c.Tenant = "dev"
	}
	for name, s := range c.Steps {
		if s.Run == "" {
			return nil, fmt.Errorf("%s: step %s has no run", ConfigFile, name)
		}
		if s.Rounds < 0 || s.Rounds > 20 || (s.Rounds > 1 && s.Until == "") {
			return nil, fmt.Errorf("%s: step %s: rounds needs until and must be 1 to 20", ConfigFile, name)
		}
	}
	return &c, nil
}
