package castcli

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/cast"
)

// castGuide is what init writes into CLAUDE.md or AGENTS.md, between
// markers so a second init replaces it.
const castGuide = `<!-- castwork:begin -->
## Castwork

The ` + "`codemode`" + ` tool (MCP server ` + "`castwork`" + `) runs TypeScript that calls MCP tools in a local sandbox. Prefer it to calling those tools one by one when a task takes several calls or returns large data:

- Do the work inside the code (loop, filter, join, write) and return only the answer.
- Find tools with ` + "`cast.search(\"words\")`" + ` and read their types with ` + "`cast.describe(\"ns.tool\")`" + `.
- A result too large to return comes with a handle: read parts of it with ` + "`cast.peek(handle, { path, offset, limit })`" + `.
<!-- castwork:end -->
`

// castInit adds Castwork to Claude Code and Codex: the connector config,
// the MCP server entry, and a few lines of guidance in the project.
func castInit(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("cast init", flag.ContinueOnError)
	fs.SetOutput(out)
	client := fs.String("client", "claude", "claude, codex or all")
	scope := fs.String("scope", "user", "Claude Code scope: user, project or local")
	imp := fs.String("import", "", "copy the stdio servers of this mcpServers file (a .mcp.json) into Castwork's config")
	guide := fs.Bool("guide", true, "write guidance into CLAUDE.md (Claude Code) or AGENTS.md (Codex) in this directory")
	dry := fs.Bool("dry-run", false, "print what would change, change nothing")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: " + prog.Name + " init [--client claude|codex|all] [--scope user|project|local] [--import .mcp.json] [--guide=false] [--dry-run]")
	}
	var clients []string
	switch *client {
	case "claude", "codex":
		clients = []string{*client}
	case "all":
		clients = []string{"claude", "codex"}
	default:
		return fmt.Errorf("--client is claude, codex or all, not %q", *client)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	say := func(format string, a ...any) {
		if *dry {
			format = "would " + format
		}
		fmt.Fprintf(out, format+"\n", a...)
	}

	if err := castConfig(*imp, *dry, say); err != nil {
		return err
	}
	for _, cl := range clients {
		switch cl {
		case "claude":
			if err := castClaude(exe, *scope, *dry, out, say); err != nil {
				return err
			}
			if err := castClaudeAsk(*scope, *dry, say); err != nil {
				return err
			}
			if *guide {
				if err := castGuideFile("CLAUDE.md", *dry, say); err != nil {
					return err
				}
			}
		case "codex":
			if err := castCodex(exe, *dry, say); err != nil {
				return err
			}
			if *guide {
				if err := castGuideFile("AGENTS.md", *dry, say); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// castConfig makes Castwork's connector config if there is none, and adds
// the stdio servers of an mcpServers file to it.
func castConfig(imp string, dry bool, say func(string, ...any)) error {
	path := os.Getenv("CASTWORK_CONFIG")
	if path == "" {
		home, err := cast.Home()
		if err != nil {
			return err
		}
		path = filepath.Join(home, "config.json")
	}
	cfg := map[string]any{}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &cfg); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	servers, _ := cfg["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	changed := err != nil
	if imp != "" {
		raw, err := os.ReadFile(imp)
		if err != nil {
			return err
		}
		var from struct {
			MCPServers map[string]json.RawMessage `json:"mcpServers"`
		}
		if err := json.Unmarshal(raw, &from); err != nil {
			return fmt.Errorf("%s: %w", imp, err)
		}
		names := make([]string, 0, len(from.MCPServers))
		for n := range from.MCPServers {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			var s cast.Server
			if json.Unmarshal(from.MCPServers[n], &s) != nil || s.Command == "" {
				say("skip %s from %s: Castwork runs stdio servers only", n, imp)
				continue
			}
			ns := n
			if cast.ValidConnector(ns) != nil {
				ns = connectorName(n)
			}
			if cast.ValidConnector(ns) != nil || n == "castwork" {
				say("skip %s from %s: not usable as a namespace", n, imp)
				continue
			}
			if _, ok := servers[ns]; ok {
				say("keep connector %s already in %s", ns, path)
				continue
			}
			servers[ns] = s
			changed = true
			say("add connector %s (%s) to %s", ns, s.Command, path)
		}
	}
	if !changed {
		return nil
	}
	cfg["mcpServers"] = servers
	if dry {
		say("write %s", path)
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, _ = json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		return err
	}
	say("write %s (%d connectors)", path, len(servers))
	return nil
}

// connectorName turns a server name like "my-db" into my_db.
func connectorName(n string) string {
	b := []byte(n)
	for i, c := range b {
		if !(c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && c >= '0' && c <= '9') {
			b[i] = '_'
		}
	}
	return string(b)
}

// castClaude registers the server with Claude Code's own command, so
// Claude Code keeps its config the way it wants.
func castClaude(exe, scope string, dry bool, out io.Writer, say func(string, ...any)) error {
	switch scope {
	case "user", "project", "local":
	default:
		return fmt.Errorf("--scope is user, project or local, not %q", scope)
	}
	args := append([]string{"mcp", "add", "--scope", scope, "castwork", "--", exe}, prog.MCP...)
	claude, err := exec.LookPath("claude")
	if err != nil {
		fmt.Fprintf(out, "Claude Code is not on PATH; to add Castwork run:\n  claude %s\n", shellJoin(args))
		return nil
	}
	if dry {
		say("run claude %s", shellJoin(args))
		return nil
	}
	var buf bytes.Buffer
	get := exec.Command(claude, "mcp", "get", "castwork")
	get.Stdout, get.Stderr = &buf, &buf
	if get.Run() == nil {
		say("keep Claude Code's castwork server (remove it with: claude mcp remove castwork)")
		return nil
	}
	cmd := exec.Command(claude, args...)
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("claude %s: %w", shellJoin(args), err)
	}
	say("add castwork to Claude Code (%s scope)", scope)
	return nil
}

// castClaudeAsk makes Claude Code ask the person before the agent calls
// approve, whatever other rules allow: approving is the person's call.
func castClaudeAsk(scope string, dry bool, say func(string, ...any)) error {
	var path string
	switch scope {
	case "user":
		dir := os.Getenv("CLAUDE_CONFIG_DIR")
		if dir == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			dir = filepath.Join(home, ".claude")
		}
		path = filepath.Join(dir, "settings.json")
	case "project":
		path = filepath.Join(".claude", "settings.json")
	default:
		path = filepath.Join(".claude", "settings.local.json")
	}
	rules := []string{"mcp__castwork__approve", "mcp__castwork__approve_snippet"}
	settings := map[string]any{}
	data, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(data, &settings); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	perms, _ := settings["permissions"].(map[string]any)
	if perms == nil {
		perms = map[string]any{}
	}
	ask, _ := perms["ask"].([]any)
	var missing []string
	for _, rule := range rules {
		if !slices.Contains(ask, any(rule)) {
			missing = append(missing, rule)
			ask = append(ask, rule)
		}
	}
	rule := strings.Join(rules, " and ")
	if len(missing) == 0 {
		say("keep %s in permissions.ask of %s", rule, path)
		return nil
	}
	perms["ask"], settings["permissions"] = ask, perms
	if dry {
		say("add %s to permissions.ask of %s", rule, path)
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, _ = json.MarshalIndent(settings, "", "  ")
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		return err
	}
	say("add %s to permissions.ask of %s, so Claude Code asks you before a paused call runs", rule, path)
	return nil
}

// castCodex adds an [mcp_servers.castwork] table to Codex's config.toml.
func castCodex(exe string, dry bool, say func(string, ...any)) error {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		u, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		home = filepath.Join(u, ".codex")
	}
	path := filepath.Join(home, "config.toml")
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if t := strings.TrimSpace(line); t == "[mcp_servers.castwork]" || t == `[mcp_servers."castwork"]` {
			say("keep castwork in %s", path)
			return nil
		}
	}
	quote := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	quoted := make([]string, len(prog.MCP))
	for i, a := range prog.MCP {
		quoted[i] = quote(a)
	}
	block := fmt.Sprintf("[mcp_servers.castwork]\ncommand = %s\nargs = [%s]\n", quote(exe), strings.Join(quoted, ", "))
	if len(data) > 0 {
		sep := "\n"
		if !bytes.HasSuffix(data, []byte("\n")) {
			sep = "\n\n"
		}
		block = sep + block
	}
	if dry {
		say("add castwork to %s", path)
		return nil
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(block); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	say("add castwork to %s", path)
	return nil
}

// castGuideFile writes castGuide into name in the current directory,
// replacing an earlier copy between the markers.
func castGuideFile(name string, dry bool, say func(string, ...any)) error {
	data, err := os.ReadFile(name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	text := string(data)
	begin, end := strings.Index(text, "<!-- castwork:begin -->"), strings.Index(text, "<!-- castwork:end -->")
	var next string
	switch {
	case begin >= 0 && end > begin:
		rest := text[end+len("<!-- castwork:end -->"):]
		rest = strings.TrimPrefix(rest, "\n")
		next = text[:begin] + castGuide + rest
	case text == "":
		next = castGuide
	default:
		next = strings.TrimRight(text, "\n") + "\n\n" + castGuide
	}
	if next == text {
		say("keep the Castwork section of %s", name)
		return nil
	}
	if dry {
		say("write the Castwork section of %s", name)
		return nil
	}
	if err := os.WriteFile(name, []byte(next), 0o644); err != nil {
		return err
	}
	say("write the Castwork section of %s", name)
	return nil
}

// shellJoin quotes args for a POSIX shell where they need it.
func shellJoin(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		if a != "" && strings.Trim(a, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./=:@") == "" {
			q[i] = a
		} else {
			q[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
	}
	return strings.Join(q, " ")
}
