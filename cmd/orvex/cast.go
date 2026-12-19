package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/cast"
)

// castCLI is Castwork: code mode over MCP tools, see docs/castwork.md.
func castCLI(args []string, in io.Reader, out io.Writer) error {
	usage := errors.New("usage: orvex cast init [flags] | mcp | run FILE|- | log [N] | show EXECUTION_ID [--result]  (connectors in ~/.castwork/config.json)")
	if len(args) == 0 {
		return usage
	}
	switch args[0] {
	case "init":
		return castInit(args[1:], out)
	case "log", "show":
		return castShow(args, out, usage)
	}
	cfg, err := cast.LoadConfig()
	if err != nil {
		return err
	}
	c := cast.New(cfg)
	defer c.Close()
	if s, err := castStore(); err == nil {
		c.Store = s
		defer s.Close()
	} else {
		fmt.Fprintln(os.Stderr, "castwork: execution log off:", err)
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

// castStore opens the execution log in Castwork's home.
func castStore() (*cast.Store, error) {
	home, err := cast.Home()
	if err != nil {
		return nil, err
	}
	return cast.OpenStore(home)
}

// castShow prints the latest runs, or one run with its calls.
func castShow(args []string, out io.Writer, usage error) error {
	s, err := castStore()
	if err != nil {
		return err
	}
	defer s.Close()
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if args[0] == "log" {
		n := 20
		if len(args) > 2 {
			return usage
		}
		if len(args) == 2 {
			if n, err = strconv.Atoi(args[1]); err != nil || n < 1 {
				return usage
			}
		}
		runs, err := s.Executions(n)
		if err != nil {
			return err
		}
		for _, e := range runs {
			line := fmt.Sprintf("%s  %s  %-9s %3d calls  %7d tool bytes  %6d result bytes  %5dms",
				e.ID, e.Started.Local().Format("2006-01-02 15:04:05"), e.Status, e.Stats.Calls, e.Stats.ToolBytes, e.Stats.ResultBytes, e.Stats.Millis)
			if e.Error != "" {
				line += "  " + strings.SplitN(e.Error, "\n", 2)[0]
			}
			fmt.Fprintln(out, line)
		}
		return nil
	}
	if len(args) < 2 || len(args) > 3 || (len(args) == 3 && args[2] != "--result") {
		return usage
	}
	if len(args) == 3 {
		data, err := s.Result(args[1])
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, string(data))
		return err
	}
	e, err := s.Execution(args[1])
	if err != nil {
		return err
	}
	return enc.Encode(e)
}
