package cast

import (
	"context"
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
	// Rules decide which tool calls run, wait for a person, or are
	// refused. Without a matching rule, tools the server marks
	// destructive wait for a person.
	Rules []Rule `json:"rules,omitempty"`
	// Limits, when set, replace the default budget of one run.
	Limits *Budget `json:"limits,omitempty"`
}

// Budget bounds one run. A field left at zero keeps its default.
type Budget struct {
	// Calls is the most tool calls and cast.step calls of one run.
	Calls int `json:"calls,omitempty"`
	// Seconds is how long the code may run.
	Seconds int `json:"seconds,omitempty"`
	// MemoryMB bounds the JavaScript heap.
	MemoryMB int `json:"memoryMB,omitempty"`
	// Tools bounds the calls of one run to the tools a pattern names:
	// "connector.tool", or a prefix ending in "*", as in rules.
	Tools map[string]int `json:"tools,omitempty"`
}

func (b *Budget) check() error {
	if b == nil {
		return nil
	}
	switch {
	case b.Calls < 0:
		return errors.New("limits.calls must not be negative")
	case b.Seconds < 0 || b.Seconds > 3600:
		return errors.New("limits.seconds must be between 0 and 3600")
	case b.MemoryMB < 0 || b.MemoryMB > 4096:
		return errors.New("limits.memoryMB must be between 0 and 4096")
	}
	for p, n := range b.Tools {
		if !validPattern(p) {
			return fmt.Errorf("limits.tools: %q must be connector.tool, or a prefix ending in *", p)
		}
		if n < 0 {
			return fmt.Errorf("limits.tools[%q] must not be negative", p)
		}
	}
	return nil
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
		// No connectors yet: codemode says where to add them.
		return Config{}, nil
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
	if _, err := CompilePolicy(c.Rules); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	if err := c.Limits.check(); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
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
	// ToolCalls bounds the calls of one run to the tools a pattern names.
	ToolCalls map[string]int
	// MaxResult is the most bytes of a result handed back to the agent.
	MaxResult int
	// Store, when set, logs each run and keeps results behind handles.
	Store *Store

	policy    Policy
	policyErr error

	mu      sync.Mutex
	clients map[string]*Client
	tools   map[string][]Tool
}

// New makes a Castwork with the default sandbox and limits.
func New(cfg Config) *Castwork {
	c := &Castwork{
		Config:    cfg,
		Executor:  QuickJS{Prelude: Prelude(namespaces(cfg))},
		Limits:    DefaultLimits,
		MaxCalls:  200,
		MaxResult: 16 << 10,
	}
	if b := cfg.Limits; b != nil {
		if b.Calls > 0 {
			c.MaxCalls = b.Calls
		}
		if b.Seconds > 0 {
			c.Limits.Timeout = time.Duration(b.Seconds) * time.Second
		}
		if b.MemoryMB > 0 {
			c.Limits.Memory = b.MemoryMB << 20
		}
		c.ToolCalls = b.Tools
	}
	c.policy, c.policyErr = CompilePolicy(cfg.Rules)
	if c.policyErr == nil {
		c.policyErr = cfg.Limits.check()
	}
	return c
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

func (c *Castwork) result(handle string) ([]byte, error) {
	if c.Store == nil {
		return nil, errors.New("no result store: results are not kept")
	}
	return c.Store.Result(handle)
}

// Match is one search hit.
type Match struct {
	Path        string `json:"path"`
	Description string `json:"description,omitempty"`
}

// search ranks tools by how many words of q their path and description
// hold, so a query of many words still finds the tools that match some.
// A word that names a connector matches all of its tools; an empty query
// lists every tool.
func (c *Castwork) search(ctx context.Context, q string) (string, error) {
	words := strings.Fields(strings.ToLower(q))
	type hit struct {
		Match
		score int
	}
	var hits []hit
	// Approved snippets come first among equals: they are tested code.
	for _, s := range c.snippets() {
		text := strings.ToLower("snippet." + s.Name + " " + s.Description + " " + strings.Join(s.Tools, " "))
		score := 0
		for _, w := range words {
			if strings.Contains(text, w) {
				score++
			}
		}
		if score > 0 || len(words) == 0 {
			hits = append(hits, hit{Match{Path: "snippet." + s.Name, Description: firstLine(s.Description, 120) + ` (call with cast.run)`}, score})
		}
	}
	for _, ns := range c.Namespaces() {
		_, tools, err := c.connect(ctx, ns)
		if err != nil {
			return "", err
		}
		for _, t := range tools {
			text := strings.ToLower(ns + "." + t.Name + " " + t.Description)
			score := 0
			for _, w := range words {
				if strings.Contains(text, w) {
					score++
				}
			}
			if score > 0 || len(words) == 0 {
				hits = append(hits, hit{Match{Path: ns + "." + t.Name, Description: firstLine(t.Description, 120)}, score})
			}
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	out := make([]Match, 0, min(len(hits), 30))
	for i := 0; i < len(hits) && i < 30; i++ {
		out = append(out, hits[i].Match)
	}
	raw, err := json.Marshal(out)
	return string(raw), err
}

func (c *Castwork) describe(ctx context.Context, path string) (string, error) {
	ns, name, _ := strings.Cut(path, ".")
	if ns == "snippet" {
		for _, s := range c.snippets() {
			if s.Name == name {
				out, err := json.Marshal(s.Declaration())
				return string(out), err
			}
		}
		return "", fmt.Errorf("no approved snippet %s: find one with cast.search", name)
	}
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
