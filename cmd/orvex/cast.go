package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/cast"
)

// castCLI is Castwork: code mode over MCP tools, see docs/castwork.md.
func castCLI(args []string, in io.Reader, out io.Writer) error {
	usage := errors.New("usage: orvex cast mcp | orvex cast run FILE|-  (connectors in ~/.castwork/config.json)")
	if len(args) == 0 {
		return usage
	}
	cfg, err := cast.LoadConfig()
	if err != nil {
		return err
	}
	c := cast.New(cfg)
	defer c.Close()
	if logf, err := castLog(); err == nil {
		c.Log = logf
	}
	switch args[0] {
	case "mcp":
		if len(args) != 1 {
			return usage
		}
		return mcpLoop(in, out, []agentTool{codemodeTool(c.Namespaces())}, func(ctx context.Context, name string, raw json.RawMessage) (any, error) {
			if name != "codemode" {
				return nil, fmt.Errorf("unknown tool %s", name)
			}
			var a struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(raw, &a); err != nil || strings.TrimSpace(a.Code) == "" {
				return nil, errors.New("codemode takes {code: \"async () => { ... }\"}")
			}
			o := c.Codemode(ctx, a.Code)
			if o.Status == "error" {
				// The agent sees the outcome as an error, logs and all.
				raw, _ := json.Marshal(o)
				return nil, errors.New(string(raw))
			}
			return o, nil
		}, c.Limits.Timeout+3*time.Minute)
	case "run":
		if len(args) != 2 {
			return usage
		}
		var code []byte
		if args[1] == "-" {
			code, err = io.ReadAll(in)
		} else {
			code, err = os.ReadFile(args[1])
		}
		if err != nil {
			return err
		}
		o := c.Codemode(context.Background(), string(code))
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(o); err != nil {
			return err
		}
		if o.Status != "completed" {
			return errors.New(o.Error)
		}
		return nil
	}
	return usage
}

// codemodeTool is the one tool the agent sees. Its description names the
// namespaces only; types come from cast.describe when the code needs them.
func codemodeTool(namespaces []string) agentTool {
	ns := "none configured"
	if len(namespaces) > 0 {
		ns = strings.Join(namespaces, ", ")
	}
	return agentTool{
		Name: "codemode",
		Description: "Run TypeScript in a local sandbox that calls MCP tools, so several steps take one call and large intermediate data stays out of your context. " +
			"Namespaces: " + ns + ". " +
			"Pass code as an async function expression: `async () => { ... }`. Do the work inside the code (filter, join, count, write) and return only the answer: a small JSON value. " +
			"To learn the shape of a result, return a sample (the first item, Object.keys, a slice), never the whole data. " +
			"Call a tool as `await ns.tool({ ...args })`; it returns the tool's result, parsed when it is JSON, and throws on error. " +
			"Find tools with `await cast.search(\"words\")`, which returns paths and one-line descriptions, and read the types of the tools you use with `await cast.describe(\"ns.tool\")`. " +
			"console.log lines come back in logs. The sandbox has no network and no files except through these tools.",
		Schema: object{"type": "object", "additionalProperties": false, "required": []string{"code"},
			"properties": object{"code": object{"type": "string", "description": "async () => { ... } in TypeScript"}}},
	}
}

// castLog appends one JSON line per run to executions.jsonl in Castwork's
// home, readable by the user only.
func castLog() (func(cast.Record), error) {
	home, err := cast.Home()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(home, "executions.jsonl")
	var mu sync.Mutex
	return func(r cast.Record) {
		mu.Lock()
		defer mu.Unlock()
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		defer f.Close()
		_ = json.NewEncoder(f).Encode(r)
	}, nil
}
