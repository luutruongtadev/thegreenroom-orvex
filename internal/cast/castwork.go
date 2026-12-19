package cast

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Config names the MCP servers Castwork gathers, one namespace each.
type Config struct {
	MCPServers map[string]Server `json:"mcpServers"`
}

// Home is where Castwork keeps its configuration and log: CASTWORK_HOME
// or ~/.castwork.
func Home() (string, error) {
	if h := os.Getenv("CASTWORK_HOME"); h != "" {
		return h, nil
	}
	u, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(u, ".castwork"), nil
}

// LoadConfig reads CASTWORK_CONFIG, or config.json in Home.
func LoadConfig() (Config, error) {
	path := os.Getenv("CASTWORK_CONFIG")
	if path == "" {
		home, err := Home()
		if err != nil {
			return Config{}, err
		}
		path = filepath.Join(home, "config.json")
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("no connectors: write %s with mcpServers, as in Claude Code", path)
	}
	if err != nil {
		return Config{}, err
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	for name := range c.MCPServers {
		if err := ValidConnector(name); err != nil {
			return Config{}, fmt.Errorf("%s: %w", path, err)
		}
	}
	return c, nil
}

// Castwork runs agent code against the tools of its connectors.
type Castwork struct {
	Config   Config
	Executor Executor
	Limits   Limits
	// MaxCalls bounds the tool calls of one run.
	MaxCalls int
	// MaxResult is the most bytes of a result handed back to the agent.
	MaxResult int
	// Log, when set, receives one JSON line per run.
	Log func(Record)

	mu      sync.Mutex
	clients map[string]*Client
	tools   map[string][]Tool
}

// New makes a Castwork with the default sandbox and limits.
func New(cfg Config) *Castwork {
	return &Castwork{
		Config:    cfg,
		Executor:  QuickJS{Prelude: Prelude(namespaces(cfg))},
		Limits:    DefaultLimits,
		MaxCalls:  200,
		MaxResult: 16 << 10,
	}
}

func namespaces(cfg Config) []string {
	names := make([]string, 0, len(cfg.MCPServers))
	for n := range cfg.MCPServers {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Namespaces lists the connectors code can call.
func (c *Castwork) Namespaces() []string { return namespaces(c.Config) }

// Close stops the servers Castwork started.
func (c *Castwork) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, cl := range c.clients {
		cl.Close()
	}
	c.clients = nil
}

// connect starts a connector on first use and lists its tools.
func (c *Castwork) connect(ctx context.Context, name string) (*Client, []Tool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cl := c.clients[name]; cl != nil {
		return cl, c.tools[name], nil
	}
	s, ok := c.Config.MCPServers[name]
	if !ok {
		return nil, nil, fmt.Errorf("no connector %q; connectors: %s", name, strings.Join(c.Namespaces(), ", "))
	}
	start, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cl, err := Start(start, s)
	if err != nil {
		return nil, nil, fmt.Errorf("start %s: %w", name, err)
	}
	tools, err := cl.Tools(start)
	if err != nil {
		cl.Close()
		return nil, nil, fmt.Errorf("list tools of %s: %w", name, err)
	}
	if c.clients == nil {
		c.clients, c.tools = map[string]*Client{}, map[string][]Tool{}
	}
	c.clients[name], c.tools[name] = cl, tools
	return cl, tools, nil
}

// CallRecord is one tool call of a run.
type CallRecord struct {
	Seq       int             `json:"seq"`
	Connector string          `json:"connector"`
	Method    string          `json:"method"`
	Args      json.RawMessage `json:"args"`
	Bytes     int             `json:"bytes"`
	Millis    int64           `json:"ms"`
	Error     string          `json:"error,omitempty"`
}

// Stats sum up a run: how much the tools returned against how much the
// agent got back.
type Stats struct {
	Calls       int   `json:"calls"`
	ToolBytes   int   `json:"toolBytes"`
	ResultBytes int   `json:"resultBytes"`
	Millis      int64 `json:"ms"`
}

// Outcome is what codemode returns to the agent.
type Outcome struct {
	Status      string          `json:"status"`
	ExecutionID string          `json:"executionId"`
	Result      json.RawMessage `json:"result,omitempty"`
	Truncated   bool            `json:"truncated,omitempty"`
	Error       string          `json:"error,omitempty"`
	Logs        []string        `json:"logs,omitempty"`
	Stats       Stats           `json:"stats"`
}

// Record is the log line of one run.
type Record struct {
	Outcome
	Time  time.Time    `json:"time"`
	Code  string       `json:"code"`
	Calls []CallRecord `json:"calls"`
}

// Codemode runs code, an async function expression in TypeScript.
func (c *Castwork) Codemode(ctx context.Context, code string) Outcome {
	began := time.Now()
	id := make([]byte, 8)
	_, _ = rand.Read(id)
	r := &run{c: c}
	o := Outcome{ExecutionID: hex.EncodeToString(id)}
	out, err := c.Executor.Run(ctx, code, r, c.Limits)
	o.Logs = r.logs
	o.Stats = Stats{Calls: len(r.calls), ToolBytes: r.bytes, Millis: time.Since(began).Milliseconds()}
	if err != nil {
		o.Status, o.Error = "error", err.Error()
	} else {
		o.Status = "completed"
		o.Stats.ResultBytes = len(out)
		if len(out) > c.MaxResult {
			// Return a preview; P1 keeps the whole result behind a handle.
			preview, _ := json.Marshal(fmt.Sprintf("%s… (%d bytes in all: return a smaller value)", out[:c.MaxResult/4], len(out)))
			out, o.Truncated = string(preview), true
		}
		o.Result = json.RawMessage(out)
	}
	if c.Log != nil {
		c.Log(Record{Outcome: o, Time: began.UTC(), Code: code, Calls: r.calls})
	}
	return o
}

// run is the host side of one execution.
type run struct {
	c     *Castwork
	calls []CallRecord
	logs  []string
	bytes int
	size  int
}

func (r *run) Log(line string) {
	if r.size > 64<<10 {
		return
	}
	r.size += len(line)
	if r.size > 64<<10 {
		line = "… more output dropped"
	}
	r.logs = append(r.logs, line)
}

func (r *run) Call(ctx context.Context, connector, method, args string) (string, error) {
	if len(r.calls) >= r.c.MaxCalls {
		return "", fmt.Errorf("more than %d tool calls in one run", r.c.MaxCalls)
	}
	rec := CallRecord{Seq: len(r.calls) + 1, Connector: connector, Method: method, Args: json.RawMessage(args)}
	began := time.Now()
	out, err := r.call(ctx, connector, method, args)
	rec.Millis, rec.Bytes = time.Since(began).Milliseconds(), len(out)
	if err != nil {
		rec.Error = err.Error()
	}
	r.calls = append(r.calls, rec)
	r.bytes += len(out)
	return out, err
}

func (r *run) call(ctx context.Context, connector, method, args string) (string, error) {
	cl, tools, err := r.c.connect(ctx, connector)
	if err != nil {
		return "", err
	}
	if !hasTool(tools, method) {
		return "", fmt.Errorf("%s has no tool %q: find one with cast.search(%q)", connector, method, method)
	}
	res, err := cl.Call(ctx, method, json.RawMessage(args))
	if err != nil {
		return "", fmt.Errorf("%s.%s: %w", connector, method, err)
	}
	return value(connector+"."+method, res)
}

func hasTool(tools []Tool, name string) bool {
	for _, t := range tools {
		if t.Name == name {
			return true
		}
	}
	return false
}

// value turns a tool result into the JSON code receives: the structured
// content, else the text parsed as JSON when it is JSON, else the text.
func value(path string, r Result) (string, error) {
	var texts []string
	for _, c := range r.Content {
		if c.Type == "text" {
			texts = append(texts, c.Text)
		} else {
			texts = append(texts, "["+c.Type+" content]")
		}
	}
	if r.IsError {
		return "", fmt.Errorf("%s: %s", path, strings.Join(texts, "\n"))
	}
	if len(r.StructuredContent) > 0 && string(r.StructuredContent) != "null" {
		return string(r.StructuredContent), nil
	}
	one := func(t string) json.RawMessage {
		if json.Valid([]byte(t)) {
			return json.RawMessage(t)
		}
		s, _ := json.Marshal(t)
		return s
	}
	if len(texts) == 1 {
		return string(one(texts[0])), nil
	}
	all := make([]json.RawMessage, len(texts))
	for i, t := range texts {
		all[i] = one(t)
	}
	out, err := json.Marshal(all)
	return string(out), err
}

// Meta answers cast.search and cast.describe.
func (r *run) Meta(ctx context.Context, op, arg string) (string, error) {
	switch op {
	case "search":
		return r.c.search(ctx, arg)
	case "describe":
		return r.c.describe(ctx, arg)
	}
	return "", fmt.Errorf("unknown cast.%s", op)
}

// Match is one search hit.
type Match struct {
	Path        string `json:"path"`
	Description string `json:"description,omitempty"`
}

func (c *Castwork) search(ctx context.Context, q string) (string, error) {
	words := strings.Fields(strings.ToLower(q))
	var hits []Match
	for _, ns := range c.Namespaces() {
		_, tools, err := c.connect(ctx, ns)
		if err != nil {
			return "", err
		}
		for _, t := range tools {
			text := strings.ToLower(ns + "." + t.Name + " " + t.Description)
			ok := true
			for _, w := range words {
				ok = ok && strings.Contains(text, w)
			}
			if ok {
				hits = append(hits, Match{Path: ns + "." + t.Name, Description: firstLine(t.Description, 120)})
			}
		}
	}
	if len(hits) > 30 {
		hits = hits[:30]
	}
	out, err := json.Marshal(hits)
	return string(out), err
}

func (c *Castwork) describe(ctx context.Context, path string) (string, error) {
	ns, name, _ := strings.Cut(path, ".")
	_, tools, err := c.connect(ctx, ns)
	if err != nil {
		return "", err
	}
	var decls []string
	for _, t := range tools {
		if name == "" || t.Name == name {
			decls = append(decls, Declaration(ns, t))
		}
	}
	if len(decls) == 0 {
		return "", fmt.Errorf("no tool %s: find one with cast.search", path)
	}
	out, err := json.Marshal(strings.Join(decls, "\n\n"))
	return string(out), err
}
