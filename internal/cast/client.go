package cast

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"
)

// Server is how to start one MCP server, as in Claude Code's mcpServers.
type Server struct {
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Cwd     string            `json:"cwd,omitempty"`
}

// Tool is one tool an MCP server offers.
type Tool struct {
	Name         string          `json:"name"`
	Description  string          `json:"description,omitempty"`
	InputSchema  json.RawMessage `json:"inputSchema,omitempty"`
	OutputSchema json.RawMessage `json:"outputSchema,omitempty"`
	Annotations  map[string]any  `json:"annotations,omitempty"`
}

// Client speaks MCP over stdio to one server it started. Calls run one at
// a time.
type Client struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    *bufio.Reader
	stderr *tail
	next   int
	done   chan struct{}
}

// tail keeps the end of a server's stderr for error messages.
type tail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 4096 {
		t.buf = t.buf[len(t.buf)-4096:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(bytes.TrimSpace(t.buf))
}

// Start runs the server and completes the MCP handshake.
func Start(ctx context.Context, s Server) (*Client, error) {
	if s.Command == "" {
		return nil, errors.New("server has no command")
	}
	cmd := exec.Command(s.Command, s.Args...)
	cmd.Dir = s.Cwd
	cmd.Env = os.Environ()
	for k, v := range s.Env {
		cmd.Env = append(cmd.Env, k+"="+os.ExpandEnv(v))
	}
	c := &Client{cmd: cmd, stderr: &tail{}, done: make(chan struct{})}
	cmd.Stderr = c.stderr
	var err error
	if c.in, err = cmd.StdinPipe(); err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	c.out = bufio.NewReaderSize(stdout, 1<<16)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go func() { _ = cmd.Wait(); close(c.done) }()
	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if err := c.request(ctx, "initialize", map[string]any{
		"protocolVersion": "2025-06-18",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "castwork", "version": "0.1.0"},
	}, &init); err != nil {
		c.Close()
		return nil, err
	}
	if err := c.notify("notifications/initialized"); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// Tools lists every tool of the server, following pages.
func (c *Client) Tools(ctx context.Context) ([]Tool, error) {
	var all []Tool
	cursor := ""
	for page := 0; page < 100; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var r struct {
			Tools      []Tool `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := c.request(ctx, "tools/list", params, &r); err != nil {
			return nil, err
		}
		all = append(all, r.Tools...)
		if r.NextCursor == "" {
			return all, nil
		}
		cursor = r.NextCursor
	}
	return all, nil
}

// Result is what tools/call returns.
type Result struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text,omitempty"`
	} `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent,omitempty"`
	IsError           bool            `json:"isError,omitempty"`
}

// Call runs one tool.
func (c *Client) Call(ctx context.Context, name string, args json.RawMessage) (Result, error) {
	var r Result
	err := c.request(ctx, "tools/call", map[string]any{"name": name, "arguments": args}, &r)
	return r, err
}

// Close stops the server.
func (c *Client) Close() {
	_ = c.in.Close()
	select {
	case <-c.done:
	case <-time.After(2 * time.Second):
		_ = c.cmd.Process.Kill()
		<-c.done
	}
}

func (c *Client) notify(method string) error {
	line, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method})
	_, err := c.in.Write(append(line, '\n'))
	return err
}

// request sends one request and reads until its answer. Requests the
// server sends meanwhile get an empty answer to ping and an error to
// anything else; notifications are skipped.
func (c *Client) request(ctx context.Context, method string, params any, out any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.next++
	id := c.next
	line, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return err
	}
	if _, err := c.in.Write(append(line, '\n')); err != nil {
		return c.failed(err)
	}
	type answer struct {
		line []byte
		err  error
	}
	for {
		got := make(chan answer, 1)
		go func() {
			l, err := c.out.ReadBytes('\n')
			got <- answer{l, err}
		}()
		var a answer
		select {
		case a = <-got:
		case <-ctx.Done():
			// The reader is left blocked; the server is now out of step.
			_ = c.cmd.Process.Kill()
			return ctx.Err()
		}
		if a.err != nil {
			return c.failed(a.err)
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(a.line, &msg) != nil {
			continue // a server printing logs to stdout
		}
		if msg.Method != "" {
			if len(msg.ID) > 0 {
				reply := map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}}
				if msg.Method != "ping" {
					delete(reply, "result")
					reply["error"] = map[string]any{"code": -32601, "message": "not supported by castwork"}
				}
				l, _ := json.Marshal(reply)
				_, _ = c.in.Write(append(l, '\n'))
			}
			continue
		}
		if string(msg.ID) != fmt.Sprint(id) {
			continue
		}
		if msg.Error != nil {
			return fmt.Errorf("%s: %s", method, msg.Error.Message)
		}
		if out != nil {
			return json.Unmarshal(msg.Result, out)
		}
		return nil
	}
}

func (c *Client) failed(err error) error {
	if s := c.stderr.String(); s != "" {
		return fmt.Errorf("%w: %s", err, s)
	}
	return err
}
