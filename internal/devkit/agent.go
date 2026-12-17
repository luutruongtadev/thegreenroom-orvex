package devkit

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/luutruongtadev/thegreenroom-orvex/worker"
)

// Agents this kit knows how to drive and read.
const (
	Claude = "claude"
	Codex  = "codex"
)

// agentRun is the outcome of one agent invocation.
type agentRun struct {
	exit   int
	text   string // the agent's final answer
	failed bool   // the agent itself reported an error
}

// expandPrompt fills ${name} in a prompt with flow variables and the kit's
// own values (round, feedback, step, worktree). The prompt reaches the agent
// as one argument, never through a shell.
func expandPrompt(prompt string, vars map[string]string) string {
	return os.Expand(prompt, func(name string) string { return vars[name] })
}

// agentCommand builds the command line of an agent step.
func agentCommand(s Step, prompt, settings string) (string, []string) {
	bin := s.Agent
	if s.Bin != "" {
		bin = s.Bin
	}
	var args []string
	switch s.Agent {
	case Claude:
		args = []string{"-p", prompt, "--output-format", "stream-json", "--verbose"}
		if s.Model != "" {
			args = append(args, "--model", s.Model)
		}
		if settings != "" {
			args = append(args, "--settings", settings)
		}
		if !hasFlag(s.Args, "--permission-mode") && !hasFlag(s.Args, "--dangerously-skip-permissions") && settings == "" {
			// Edits stay inside the worktree; other tools need allowing.
			args = append(args, "--permission-mode", "acceptEdits")
		}
		args = append(args, s.Args...)
	case Codex:
		args = []string{"exec", "--json"}
		if s.Model != "" {
			args = append(args, "--model", s.Model)
		}
		if !hasFlag(s.Args, "--sandbox") && !hasFlag(s.Args, "-s") {
			args = append(args, "--sandbox", "workspace-write")
		}
		args = append(args, s.Args...)
		args = append(args, prompt)
	}
	return bin, args
}

func hasFlag(args []string, flag string) bool {
	for _, a := range args {
		if a == flag || strings.HasPrefix(a, flag+"=") {
			return true
		}
	}
	return false
}

// runAgent runs an agent, turns its event stream into activities under ctx
// (model calls with tokens, tool calls, cost) and writes a readable log.
func runAgent(ctx context.Context, s Step, prompt, settings, dir string, env []string, log io.Writer, tools *toolIndex, run func(*exec.Cmd) (int, error)) (agentRun, error) {
	bin, args := agentCommand(s, prompt, settings)
	cmd := exec.Command(bin, args...)
	cmd.Dir, cmd.Env = dir, env
	var parser streamParser
	switch s.Agent {
	case Claude:
		parser = &claudeParser{ctx: ctx, log: log, open: tools}
	default:
		parser = &codexParser{ctx: ctx, log: log, open: tools}
	}
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = log
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64<<10), 16<<20)
		for sc.Scan() {
			line := sc.Bytes()
			if len(line) == 0 || line[0] != '{' {
				fmt.Fprintf(log, "%s\n", line)
				continue
			}
			parser.event(line)
		}
		io.Copy(io.Discard, pr)
	}()
	exit, err := run(cmd)
	pw.Close()
	wg.Wait()
	res := parser.done()
	res.exit = exit
	return res, err
}

type streamParser interface {
	event(line []byte)
	done() agentRun
}

type openTool struct {
	ctx  context.Context
	span *worker.Span
}

// toolIndex holds the tool calls an agent started and has no result for
// yet. The gate reads it to place a decision under its tool call.
type toolIndex struct {
	mu   sync.Mutex
	open map[string]openTool
}

func (t *toolIndex) put(id string, o openTool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.open == nil {
		t.open = map[string]openTool{}
	}
	t.open[id] = o
}

func (t *toolIndex) take(id string) (openTool, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	o, ok := t.open[id]
	if ok {
		delete(t.open, id)
	}
	return o, ok
}

func (t *toolIndex) get(id string) (openTool, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	o, ok := t.open[id]
	return o, ok
}

// at returns where a decision for a tool call belongs: under its span when
// the call is known, else under the step.
func (t *toolIndex) at(base context.Context) func(string) context.Context {
	return func(id string) context.Context {
		if o, ok := t.get(id); ok && id != "" {
			return o.ctx
		}
		return base
	}
}

// endAll closes calls that never got a result.
func (t *toolIndex) endAll() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for id, o := range t.open {
		o.span.End(fmt.Errorf("no result"))
		delete(t.open, id)
	}
}

func micros(usd float64) int64 { return int64(math.Round(usd * 1e6)) }

// claudeParser reads `claude -p --output-format stream-json --verbose`.
type claudeParser struct {
	ctx  context.Context
	log  io.Writer
	open *toolIndex // tool calls waiting for their result
	run  agentRun
	// seen holds the messages already counted: Claude Code sends one event per
	// content block, each with the usage of the whole message.
	seen   map[string]bool
	tokens int64
}

type claudeEvent struct {
	Type, Subtype   string
	Model           string
	ParentToolUseID string `json:"parent_tool_use_id"`
	Message         struct {
		ID      string
		Model   string
		Content json.RawMessage
		Usage   struct {
			InputTokens         int64 `json:"input_tokens"`
			OutputTokens        int64 `json:"output_tokens"`
			CacheCreationTokens int64 `json:"cache_creation_input_tokens"`
			CacheReadTokens     int64 `json:"cache_read_input_tokens"`
		}
	}
	IsError      bool    `json:"is_error"`
	Result       string  `json:"result"`
	TotalCostUSD float64 `json:"total_cost_usd"`
	NumTurns     int     `json:"num_turns"`
}

type claudeBlock struct {
	Type, Text, ID, Name string
	Input                map[string]any
	ToolUseID            string          `json:"tool_use_id"`
	IsError              bool            `json:"is_error"`
	Content              json.RawMessage `json:"content"`
}

// parent is where an event belongs: under the tool call that started a
// subagent, or at the top of the step.
func (p *claudeParser) parent(id string) context.Context {
	if t, ok := p.open.get(id); ok && id != "" {
		return t.ctx
	}
	return p.ctx
}

func (p *claudeParser) event(line []byte) {
	var e claudeEvent
	if json.Unmarshal(line, &e) != nil {
		return
	}
	switch e.Type {
	case "system":
		if e.Subtype == "init" {
			fmt.Fprintf(p.log, "[claude] model %s\n", e.Model)
		}
	case "assistant":
		var blocks []claudeBlock
		json.Unmarshal(e.Message.Content, &blocks)
		parent := p.parent(e.ParentToolUseID)
		u := e.Message.Usage
		var text []string
		for _, b := range blocks {
			if b.Type == "text" && b.Text != "" {
				text = append(text, b.Text)
				fmt.Fprintf(p.log, "[text] %s\n", b.Text)
			}
		}
		if p.seen == nil {
			p.seen = map[string]bool{}
		}
		if id := e.Message.ID; id == "" || !p.seen[id] {
			p.seen[id] = id != ""
			in := u.InputTokens + u.CacheCreationTokens + u.CacheReadTokens
			p.tokens += in + u.OutputTokens
			_, model := worker.Start(parent, worker.Model, e.Message.Model)
			model.Usage(in, u.OutputTokens, 0).Record(nil, strings.Join(text, "\n")).End(nil)
		}
		for _, b := range blocks {
			if b.Type != "tool_use" {
				continue
			}
			fmt.Fprintf(p.log, "[tool] %s %s\n", b.Name, brief(b.Input))
			ctx, span := worker.Start(parent, worker.Tool, b.Name)
			span.Record(b.Input, nil)
			p.open.put(b.ID, openTool{ctx: ctx, span: span})
		}
	case "user":
		var blocks []claudeBlock
		json.Unmarshal(e.Message.Content, &blocks)
		for _, b := range blocks {
			if b.Type != "tool_result" {
				continue
			}
			t, ok := p.open.take(b.ToolUseID)
			if !ok {
				continue
			}
			var err error
			if b.IsError {
				err = fmt.Errorf("%s", brief(b.Content))
				fmt.Fprintf(p.log, "[tool error] %s\n", brief(b.Content))
			}
			t.span.End(err)
		}
	case "result":
		p.run.text, p.run.failed = e.Result, e.IsError
		// Claude reports the cost once, for the whole session.
		_, cost := worker.Start(p.ctx, worker.Note, "cost")
		cost.Usage(0, 0, micros(e.TotalCostUSD)).Set("turns", e.NumTurns).End(nil)
		fmt.Fprintf(p.log, "[result] %s after %d turns, cost %.4f\n", e.Subtype, e.NumTurns, e.TotalCostUSD)
	}
}

func (p *claudeParser) done() agentRun {
	p.open.endAll()
	return p.run
}

// codexParser reads `codex exec --json`: thread, turn and item events.
type codexParser struct {
	ctx  context.Context
	log  io.Writer
	open *toolIndex
	run  agentRun
}

type codexEvent struct {
	Type string
	Item struct {
		ID, Type, Text, Command, Status string
		AggregatedOutput                string `json:"aggregated_output"`
		ExitCode                        *int   `json:"exit_code"`
		Server, Tool                    string
		Changes                         []struct{ Path, Kind string }
	}
	Usage struct {
		InputTokens       int64 `json:"input_tokens"`
		CachedInputTokens int64 `json:"cached_input_tokens"`
		OutputTokens      int64 `json:"output_tokens"`
	}
	Error   struct{ Message string }
	Message string
}

func (p *codexParser) toolName(e codexEvent) string {
	switch e.Item.Type {
	case "command_execution":
		return "shell"
	case "file_change":
		return "apply_patch"
	case "mcp_tool_call":
		return e.Item.Server + "." + e.Item.Tool
	case "web_search":
		return "web_search"
	}
	return ""
}

func (p *codexParser) event(line []byte) {
	var e codexEvent
	if json.Unmarshal(line, &e) != nil {
		return
	}
	switch e.Type {
	case "item.started", "item.completed":
		name := p.toolName(e)
		if e.Item.Type == "agent_message" && e.Type == "item.completed" {
			p.run.text = e.Item.Text
			fmt.Fprintf(p.log, "[text] %s\n", e.Item.Text)
			return
		}
		if name == "" {
			return
		}
		t, ok := p.open.get(e.Item.ID)
		if !ok {
			ctx, span := worker.Start(p.ctx, worker.Tool, name)
			span.Record(map[string]any{"command": e.Item.Command, "changes": e.Item.Changes}, nil)
			t = openTool{ctx: ctx, span: span}
			p.open.put(e.Item.ID, t)
			fmt.Fprintf(p.log, "[tool] %s %s\n", name, e.Item.Command)
		}
		if e.Type == "item.completed" {
			p.open.take(e.Item.ID)
			var err error
			if e.Item.Status == "failed" || (e.Item.ExitCode != nil && *e.Item.ExitCode != 0) {
				err = fmt.Errorf("%s failed", name)
			}
			t.span.Record(nil, e.Item.AggregatedOutput).End(err)
		}
	case "turn.completed":
		_, model := worker.Start(p.ctx, worker.Model, "codex")
		model.Usage(e.Usage.InputTokens, e.Usage.OutputTokens, 0).Set("cachedInputTokens", e.Usage.CachedInputTokens).End(nil)
	case "turn.failed", "error":
		msg := e.Error.Message
		if msg == "" {
			msg = e.Message
		}
		p.run.failed = true
		fmt.Fprintf(p.log, "[error] %s\n", msg)
	}
}

func (p *codexParser) done() agentRun {
	p.open.endAll()
	return p.run
}

// brief is a short one-line view of a value for the log.
func brief(v any) string {
	var s string
	switch x := v.(type) {
	case json.RawMessage:
		var any any
		if json.Unmarshal(x, &any) == nil {
			if str, ok := any.(string); ok {
				s = str
				break
			}
		}
		s = string(x)
	default:
		data, _ := json.Marshal(v)
		s = string(data)
	}
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}
