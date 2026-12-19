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
	usage := errors.New("usage: orvex cast init [flags] | mcp | run FILE|- | log [N] | show EXECUTION_ID [--result] | approve EXECUTION_ID [NOTE] | reject EXECUTION_ID REASON | snippets [mine | show ID | propose EXECUTION_ID NAME PARAM=VALUE... | approve ID NAME [DESCRIPTION] | reject ID]  (connectors in ~/.castwork/config.json)")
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
		return mcpLoop(in, out, castTools(c.Namespaces()), func(ctx context.Context, name string, raw json.RawMessage) (any, error) {
			var a struct {
				Code        string            `json:"code"`
				ExecutionID string            `json:"executionId"`
				Note        string            `json:"note"`
				Reason      string            `json:"reason"`
				Name        string            `json:"name"`
				Description string            `json:"description"`
				Params      map[string]string `json:"params"`
			}
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			var o cast.Outcome
			switch name {
			case "propose_snippet":
				s, err := c.Propose(ctx, a.ExecutionID, a.Name, a.Description, a.Params)
				if err != nil {
					return nil, err
				}
				return map[string]any{"snippet": s, "next": fmt.Sprintf("Tell the person: they review it with orvex cast snippets show %s and approve it with orvex cast snippets approve %s %s", s.ID, s.ID, a.Name)}, nil
			case "codemode":
				if strings.TrimSpace(a.Code) == "" {
					return nil, errors.New("codemode takes {code: \"async () => { ... }\"}")
				}
				o = c.Codemode(ctx, a.Code)
			case "approve":
				o = c.Resume(ctx, a.ExecutionID, true, a.Note)
			case "reject":
				if strings.TrimSpace(a.Reason) == "" {
					return nil, errors.New("reject takes the person's reason")
				}
				o = c.Resume(ctx, a.ExecutionID, false, a.Reason)
			default:
				return nil, fmt.Errorf("unknown tool %s", name)
			}
			if o.Status == "error" {
				// The agent sees the outcome as an error, logs and all.
				raw, _ := json.Marshal(o)
				return nil, errors.New(string(raw))
			}
			return o, nil
		}, c.Limits.Timeout+3*time.Minute)
	case "snippets":
		return castSnippets(c, args[1:], out, usage)
	case "approve", "reject":
		if len(args) < 2 || len(args) > 3 || args[0] == "reject" && len(args) != 3 {
			return usage
		}
		note := ""
		if len(args) == 3 {
			note = args[2]
		}
		return castPrint(out, c.Resume(context.Background(), args[1], args[0] == "approve", note))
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
		return castPrint(out, c.Codemode(context.Background(), string(code)))
	}
	return usage
}

// castSnippets lists, mines and decides snippets.
func castSnippets(c *cast.Castwork, args []string, out io.Writer, usage error) error {
	if c.Store == nil {
		return errors.New("no execution log: snippets come from it")
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	list := func(all []cast.Snippet) {
		for _, s := range all {
			name := s.Name
			if name == "" {
				name = "-"
			}
			passed := 0
			for _, t := range s.Tests {
				if t.Passed {
					passed++
				}
			}
			var params []string
			for _, p := range s.Params {
				params = append(params, p.Name+": "+p.Type)
			}
			fmt.Fprintf(out, "%s  %-9s %-20s %d/%d replays pass  (%s)  %s\n", s.ID, s.Status, name, passed, len(s.Tests), strings.Join(params, ", "), s.Description)
		}
	}
	switch {
	case len(args) == 0:
		all, err := c.Store.Snippets()
		if err != nil {
			return err
		}
		list(all)
		return nil
	case args[0] == "mine" && len(args) == 1:
		found, err := c.Mine(context.Background())
		if err != nil {
			return err
		}
		if len(found) == 0 {
			fmt.Fprintf(out, "no code has run %d times with other values since the last mining\n", cast.MinRuns)
		}
		list(found)
		return nil
	case args[0] == "show" && len(args) == 2:
		s, err := c.Store.Snippet(args[1])
		if err != nil {
			return err
		}
		return enc.Encode(s)
	case args[0] == "approve" && (len(args) == 3 || len(args) == 4):
		description := ""
		if len(args) == 4 {
			description = args[3]
		}
		if err := c.Store.ApproveSnippet(args[1], args[2], description); err != nil {
			return err
		}
		fmt.Fprintf(out, "approved: code finds it with cast.search and calls cast.run(%q, input)\n", args[2])
		return nil
	case args[0] == "reject" && len(args) == 2:
		return c.Store.RejectSnippet(args[1])
	case args[0] == "propose" && len(args) >= 3:
		params := map[string]string{}
		for _, kv := range args[3:] {
			k, v, ok := strings.Cut(kv, "=")
			if !ok {
				return usage
			}
			params[k] = v
		}
		s, err := c.Propose(context.Background(), args[1], args[2], "", params)
		if err != nil {
			return err
		}
		return enc.Encode(s)
	}
	return usage
}

// castPrint prints an outcome; a run that did not complete is an error.
func castPrint(out io.Writer, o cast.Outcome) error {
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(o); err != nil {
		return err
	}
	switch o.Status {
	case "completed":
		return nil
	case "paused":
		return fmt.Errorf("paused: %s.%s waits for approval (orvex cast approve %s)", o.Pending.Connector, o.Pending.Method, o.ExecutionID)
	}
	return errors.New(o.Error)
}

// castTools are codemode, and approve and reject for a run paused on a
// call that waits for a person.
func castTools(namespaces []string) []agentTool {
	id := object{"type": "string", "description": "executionId of the paused run"}
	return []agentTool{
		codemodeTool(namespaces),
		{
			Name: "approve",
			Description: "Approve the tool call a paused codemode run waits on, once the person has agreed to it, and run the code again: earlier calls answer from the log, the approved call runs. " +
				"Never approve on your own judgment.",
			Schema: object{"type": "object", "additionalProperties": false, "required": []string{"executionId"},
				"properties": object{"executionId": id, "note": object{"type": "string", "description": "what the person said"}}},
		},
		{
			Name: "propose_snippet",
			Description: "Propose the code of a completed codemode run as a reusable snippet: params maps each parameter name to the value in the code it replaces. " +
				"Castwork replays it against the run; a person approves it before cast.run can call it.",
			Schema: object{"type": "object", "additionalProperties": false, "required": []string{"executionId", "name", "params"},
				"properties": object{"executionId": object{"type": "string"}, "name": object{"type": "string", "description": "lower-case-name"},
					"description": object{"type": "string"}, "params": object{"type": "object", "additionalProperties": object{"type": "string"}}}},
		},
		{
			Name:        "reject",
			Description: "Reject the tool call a paused codemode run waits on and run the code again; the call throws, with the reason, where the code made it.",
			Schema: object{"type": "object", "additionalProperties": false, "required": []string{"executionId", "reason"},
				"properties": object{"executionId": id, "reason": object{"type": "string"}}},
		},
	}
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
			"Search also finds tested snippets (snippet.name): prefer them, and call one with `await cast.run(\"name\", input)`. " +
			"console.log lines come back in logs. The sandbox has no network and no files except through these tools. " +
			"A call that changes data may pause the run for a person's approval; follow the outcome's next.",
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
