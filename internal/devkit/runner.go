package devkit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/api/workerpb"
	"github.com/luutruongtadev/thegreenroom-orvex/worker"
)

const (
	defaultTimeout = 30 * time.Minute
	captureLimit   = 32 << 10
)

// StateDir is where a project keeps worktrees and logs.
const StateDir = ".orvex"

// Runner handles the jobs of one project.
type Runner struct {
	Root string // the project directory
	Logf func(format string, args ...any)
	// Hook is the command Claude Code runs before each tool call of a step
	// with gate on; see HookCommand.
	Hook string

	mu        sync.Mutex
	worktrees map[string]string
}

// LogPath is the log of one step of one run.
func LogPath(root, run, step string) string {
	return filepath.Join(root, StateDir, "runs", run, step+".log")
}

var unsafe = regexp.MustCompile(`[^A-Za-z0-9_.-]`)

func envName(name string) string {
	return strings.ToUpper(regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(name, "_"))
}

// Handle runs the command bound to the job's step.
func (r *Runner) Handle(ctx context.Context, job *workerpb.Job) (map[string]any, error) {
	cfg, err := Load(r.Root)
	if err != nil {
		return nil, err
	}
	step, ok := cfg.Steps[job.Step]
	if !ok {
		return nil, fmt.Errorf("no command for step %q: add it under steps in %s", job.Step, ConfigFile)
	}
	run := unsafe.ReplaceAllString(job.InstanceId, "_")
	dir, err := r.workdir(cfg, run, step.Worktree)
	if err != nil {
		return nil, err
	}
	logPath := LogPath(r.Root, run, unsafe.ReplaceAllString(job.Step, "_"))
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return nil, err
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	defer logFile.Close()
	what := step.Run
	kind := worker.Tool
	if step.Agent != "" {
		what, kind = step.Agent+": "+step.Prompt, worker.Subagent
	}
	fmt.Fprintf(logFile, "--- %s attempt %d: %s\n", time.Now().Format(time.RFC3339), job.Failures+1, what)

	call, span := worker.Start(ctx, kind, job.Step)
	span.Set("command", firstLine(what)).Set("dir", dir)
	timeout := step.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	out := map[string]any{}
	if len(step.Merge) > 0 {
		conflict, err := r.merge(cfg, run, step.Worktree, step.Merge)
		if err != nil {
			span.End(err)
			return nil, err
		}
		if conflict != "" {
			fmt.Fprintln(logFile, conflict)
			span.Set("conflict", true).End(nil)
			if step.Ok == "" {
				return nil, fmt.Errorf("%s: %s", job.Step, firstLine(conflict))
			}
			out[step.Ok] = false
			if step.Capture != "" {
				out[step.Capture] = conflict
			}
			return out, nil
		}
	}
	if step.Promote != "" {
		if err := r.promote(run, step.Promote); err != nil {
			span.End(err)
			return nil, err
		}
		fmt.Fprintf(logFile, "--- promoted %s\n", step.Promote)
	}
	var gate *gateServer
	var tools toolIndex
	settings := ""
	if step.Gate {
		if r.Hook == "" {
			err := fmt.Errorf("%s: gate needs the orvex binary as Claude Code's hook", job.Step)
			span.End(err)
			return nil, err
		}
		if gate, err = startGate(call, tools.at(call)); err != nil {
			span.End(err)
			return nil, err
		}
		defer gate.close()
		settings = claudeSettings(r.Hook, timeout)
	}
	rounds := max(1, step.Rounds)
	passed, feedback := step.Until == "", ""
	tail := &tailBuffer{limit: captureLimit}
	var exit, ran int
	for round := 1; round <= rounds; round++ {
		ran = round
		tail.buf.Reset()
		env := append(r.environment(job, run, dir, step), "ORVEX_ROUND="+fmt.Sprint(round), "ORVEX_FEEDBACK="+feedback)
		fmt.Fprintf(logFile, "--- round %d\n", round)
		switch {
		case step.Agent != "":
			vars := map[string]string{"round": fmt.Sprint(round), "feedback": feedback, "step": job.Step, "worktree": dir}
			for k, v := range job.Variables.AsMap() {
				vars[k] = text(v)
			}
			prompt := expandPrompt(step.Prompt, vars)
			if feedback != "" && !strings.Contains(step.Prompt, "${feedback}") {
				prompt += "\n\nThe check `" + step.Until + "` failed after your last change. Its output:\n" + feedback
			}
			if gate != nil {
				env = append(env, gate.env()...)
			}
			res, err := runAgent(call, step, prompt, settings, dir, env, logFile, &tools, func(cmd *exec.Cmd) (int, error) {
				return executeCmd(call, timeout, cmd)
			})
			if err != nil {
				span.End(err)
				return nil, err
			}
			exit = res.exit
			if exit == 0 && res.failed {
				exit = 1
			}
			tail.Write([]byte(res.text))
			span.Set("exit", exit)
		case step.Run != "":
			exit, err = execute(call, timeout, dir, step.Run, env, io.MultiWriter(logFile, tail))
			span.Set("exit", exit)
			if err != nil {
				span.End(err)
				return nil, err
			}
		}
		if step.Until == "" {
			break
		}
		if exit != 0 {
			err = fmt.Errorf("%s exited with %d (see %s)", job.Step, exit, logPath)
			span.End(err)
			return nil, err
		}
		fmt.Fprintf(logFile, "--- check: %s\n", step.Until)
		check := &tailBuffer{limit: captureLimit}
		code, err := execute(call, timeout, dir, step.Until, env, io.MultiWriter(logFile, check))
		if err != nil {
			span.End(err)
			return nil, err
		}
		if passed = code == 0; passed {
			break
		}
		feedback = check.String()
		if strings.TrimSpace(feedback) == "" {
			feedback = fmt.Sprintf("(it exited with %d and printed nothing)", code)
		}
	}
	if step.Worktree != "" && len(step.Merge) == 0 {
		if err := commitAll(dir, "orvex "+job.Step); err != nil {
			span.End(err)
			return nil, err
		}
	}
	span.Set("rounds", ran).End(nil)

	switch {
	case step.Ok != "" && step.Until != "":
		out[step.Ok] = passed
	case step.Ok != "":
		out[step.Ok] = exit == 0
	case exit != 0:
		return nil, fmt.Errorf("%s exited with %d (see %s)", job.Step, exit, logPath)
	}
	if step.Capture != "" {
		captured := strings.TrimSpace(tail.String())
		if captured == "" && !passed {
			captured = strings.TrimSpace(feedback) // the failed check, when nothing else printed
		}
		if captured == "" && !passed {
			captured = "check failed: " + step.Until
		}
		out[step.Capture] = captured
	}
	return out, nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i] + " ..."
	}
	return s
}

func (r *Runner) environment(job *workerpb.Job, run, dir string, s Step) []string {
	env := append(os.Environ(), "ORVEX_RUN="+run, "ORVEX_STEP="+job.Step, "ORVEX_WORKTREE="+dir, "ORVEX_PROJECT="+r.Root)
	vars := job.Variables.AsMap()
	names := make([]string, 0, len(vars))
	for k := range vars {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		env = append(env, "ORVEX_VAR_"+envName(k)+"="+text(vars[k]))
	}
	keys := make([]string, 0, len(s.Env))
	for k := range s.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		env = append(env, k+"="+s.Env[k])
	}
	return env
}

func text(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		if v == float64(int64(v)) {
			return fmt.Sprint(int64(v))
		}
	}
	return fmt.Sprint(v)
}

// execute runs a shell command and everything it starts, and returns its exit
// code. A command that cannot start, or is stopped by the timeout or the
// context, returns an error.
func execute(ctx context.Context, timeout time.Duration, dir, command string, env []string, out io.Writer) (int, error) {
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = dir, env, out, out
	return executeCmd(ctx, timeout, cmd)
}

// executeCmd runs cmd and everything it starts, and returns its exit code.
func executeCmd(ctx context.Context, timeout time.Duration, cmd *exec.Cmd) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		return -1, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), nil
		}
		return 0, err
	case <-ctx.Done():
		syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			<-done
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return -1, fmt.Errorf("stopped after %s", timeout)
		}
		return -1, ctx.Err()
	}
}

// tailBuffer keeps the last limit bytes written to it.
type tailBuffer struct {
	limit int
	buf   bytes.Buffer
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.buf.Write(p)
	if over := t.buf.Len() - t.limit; over > 0 {
		t.buf.Next(over)
	}
	return len(p), nil
}
func (t *tailBuffer) String() string { return t.buf.String() }
