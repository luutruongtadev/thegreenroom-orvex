package castcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/mcpserve"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/cast"
)

// Program is how Castwork is started: as orvex cast, or as castwork.
type Program struct {
	// Name is the command line before the subcommand, in usage and hints.
	Name string
	// MCP are the arguments after the executable that start the MCP server.
	MCP []string
	// Version goes in the MCP server's serverInfo.
	Version string
}

// prog is the Program of the current Run.
var prog = Program{Name: "castwork", MCP: []string{"mcp"}, Version: "dev"}

type object = map[string]any

// Run is Castwork: code mode over MCP tools, see docs/castwork.md.
func Run(p Program, args []string, in io.Reader, out io.Writer) error {
	prog = p
	usage := errors.New("usage: " + prog.Name + " init [flags] | mcp | run FILE|- | log [N] | show EXECUTION_ID [--result] | approve EXECUTION_ID [NOTE] | reject EXECUTION_ID REASON | snippets [mine | show ID | propose EXECUTION_ID NAME PARAM=VALUE... | approve ID NAME [DESCRIPTION] | reject ID]  (connectors in ~/.castwork/config.json)")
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
		return castLoop(in, out, castTools(c.Namespaces()), func(ctx context.Context, name string, raw json.RawMessage) (any, error) {
			var a struct {
				Code        string            `json:"code"`
				ExecutionID string            `json:"executionId"`
				Note        string            `json:"note"`
				Reason      string            `json:"reason"`
				Name        string            `json:"name"`
				Description string            `json:"description"`
				Params      map[string]string `json:"params"`
				ID          string            `json:"id"`
			}
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			var o cast.Outcome
			if name == "codemode" || name == "approve" || name == "reject" {
				if g := FlowGate(ctx); g != nil {
					ctx = cast.WithFlowGate(ctx, g)
				}
			}
			switch name {
			case "snippets":
				return castSnippetTool(ctx, c, raw)
			case "approve_snippet":
				if c.Store == nil {
					return nil, errors.New("no execution log: snippets come from it")
				}
				if err := c.Store.ApproveSnippet(a.ID, a.Name, a.Description); err != nil {
					return nil, err
				}
				return map[string]string{"approved": a.Name, "next": fmt.Sprintf("Code finds it with cast.search and calls cast.run(%q, input).", a.Name)}, nil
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
		})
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

// castSnippetTool answers the snippets tool.
func castSnippetTool(ctx context.Context, c *cast.Castwork, raw json.RawMessage) (any, error) {
	if c.Store == nil {
		return nil, errors.New("no execution log: snippets come from it")
	}
	var a struct {
		Action, ID, ExecutionID, Name, Description string
		Params                                     map[string]string
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, err
	}
	brief := func(all []cast.Snippet) []map[string]any {
		out := []map[string]any{}
		for _, s := range all {
			passed := 0
			for _, t := range s.Tests {
				if t.Passed {
					passed++
				}
			}
			out = append(out, map[string]any{"id": s.ID, "name": s.Name, "status": s.Status, "description": s.Description, "params": s.Params, "replays": fmt.Sprintf("%d/%d pass", passed, len(s.Tests))})
		}
		return out
	}
	switch a.Action {
	case "list":
		all, err := c.Store.Snippets()
		return brief(all), err
	case "mine":
		found, err := c.Mine(ctx)
		return brief(found), err
	case "show":
		return c.Store.Snippet(a.ID)
	case "propose":
		s, err := c.Propose(ctx, a.ExecutionID, a.Name, a.Description, a.Params)
		if err != nil {
			return nil, err
		}
		return map[string]any{"snippet": s, "next": "Show the person its code and tests. If they agree, call approve_snippet with its id and a name."}, nil
	case "reject":
		return map[string]string{"rejected": a.ID}, c.Store.RejectSnippet(a.ID)
	}
	return nil, fmt.Errorf("unknown action %q", a.Action)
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
		return fmt.Errorf("paused: %s.%s waits for approval (%s approve %s)", o.Pending.Connector, o.Pending.Method, prog.Name, o.ExecutionID)
	}
	return errors.New(o.Error)
}

// castTools are codemode, and approve and reject for a run paused on a
// call that waits for a person.
func castTools(namespaces []string) []mcpserve.Tool {
	str := object{"type": "string"}
	obj := func(required []string, props object) object {
		return object{"type": "object", "required": required, "properties": props}
	}
	return []mcpserve.Tool{
		codemodeTool(namespaces),
		{
			Name:        "approve",
			Description: "Resume a paused codemode run, running the call it waits on. Only after the person agrees.",
			Schema:      obj([]string{"executionId"}, object{"executionId": str, "note": str}),
		},
		{
			Name:        "reject",
			Description: "Resume a paused codemode run; the call it waits on throws with reason.",
			Schema:      obj([]string{"executionId", "reason"}, object{"executionId": str, "reason": str}),
		},
		{
			Name: "snippets",
			Description: "Tested code mined from repeated codemode runs. action: list, mine, show (id), reject (id), " +
				"propose (executionId, name, params: {param: the value in the code it replaces}).",
			Schema: obj([]string{"action"}, object{"action": object{"enum": []string{"list", "mine", "show", "propose", "reject"}}, "id": str,
				"executionId": str, "name": str, "description": str, "params": object{"type": "object"}}),
		},
		{
			Name:        "approve_snippet",
			Description: "Approve a snippet candidate as name. Only after the person read it and agrees.",
			Schema:      obj([]string{"id", "name"}, object{"id": str, "name": str, "description": str}),
		},
	}
}

// codemodeTool is the one tool the agent sees. Its description names the
// namespaces only; types come from cast.describe when the code needs them.
func codemodeTool(namespaces []string) mcpserve.Tool {
	ns := "none configured yet: add MCP servers under mcpServers in ~/.castwork/config.json (as in Claude Code's .mcp.json), then reconnect this server"
	if len(namespaces) > 0 {
		ns = strings.Join(namespaces, ", ")
	}
	return mcpserve.Tool{
		Name: "codemode",
		Description: "Run TypeScript in a local sandbox that calls MCP tools, so several steps take one call and large intermediate data stays out of your context. " +
			"Namespaces: " + ns + ". " +
			"Pass code as an async function expression: `async () => { ... }`. Do the work inside the code (filter, join, count, write) and return only the answer: a small JSON value. " +
			"To learn the shape of a result, return a sample (the first item, Object.keys, a slice), never the whole data. " +
			"Call a tool as `await ns.tool({ ...args })`; it returns the tool's result, parsed when it is JSON, and throws on error. " +
			"Find tools and tested snippets with `await cast.search(\"words\")`, read types with `await cast.describe(\"ns.tool\")`, call a snippet with `await cast.run(\"name\", input)`. " +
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
