package castcli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCastMCP(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfg, []byte(`{"mcpServers":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CASTWORK_CONFIG", cfg)
	t.Setenv("CASTWORK_HOME", dir)
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"codemode","arguments":{"code":"async () => { console.log('hi'); return [1, 2].map((x: number) => x * 2) }"}}}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"codemode","arguments":{"code":"async () => { throw new Error('bad') }"}}}
`)
	var out bytes.Buffer
	if err := testRun([]string{"mcp"}, in, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], `"name":"codemode"`) || !strings.Contains(lines[0], "Namespaces: none configured") || !strings.Contains(lines[0], `"name":"approve"`) || !strings.Contains(lines[0], `"name":"reject"`) {
		t.Fatal(lines)
	}
	var call struct {
		Result struct {
			Content []struct{ Text string }
			IsError bool
		}
	}
	if err := json.Unmarshal([]byte(lines[1]), &call); err != nil || call.Result.IsError || !strings.Contains(call.Result.Content[0].Text, `"result":[2,4]`) || !strings.Contains(call.Result.Content[0].Text, `"logs":["hi"]`) {
		t.Fatal(lines[1])
	}
	if err := json.Unmarshal([]byte(lines[2]), &call); err != nil || !call.Result.IsError || !strings.Contains(call.Result.Content[0].Text, "bad") {
		t.Fatal(lines[2])
	}
	out.Reset()
	if err := testRun([]string{"log"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	runs := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(runs) != 2 || !strings.Contains(runs[0], "error") || !strings.Contains(runs[0], "bad") || !strings.Contains(runs[1], "completed") {
		t.Fatal(out.String())
	}
	id := strings.Fields(runs[1])[0]
	out.Reset()
	if err := testRun([]string{"show", id}, nil, &out); err != nil || !strings.Contains(out.String(), `"code": "async () => { console.log('hi')`) {
		t.Fatal(out.String(), err)
	}
	out.Reset()
	if err := testRun([]string{"show", id, "--result"}, nil, &out); err != nil || strings.TrimSpace(out.String()) != "[2,4]" {
		t.Fatal(out.String(), err)
	}
	out.Reset()
	if err := testRun([]string{"snippets", "mine"}, nil, &out); err != nil || !strings.Contains(out.String(), "no code has run 3 times") {
		t.Fatal(out.String(), err)
	}
	if err := testRun([]string{"snippets", "approve", "nope", "x"}, nil, &out); err == nil || !strings.Contains(err.Error(), `no snippet "nope"`) {
		t.Fatal(err)
	}
}

func TestCastInit(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CASTWORK_HOME", filepath.Join(dir, "castwork"))
	t.Setenv("CASTWORK_CONFIG", "")
	t.Setenv("CODEX_HOME", filepath.Join(dir, "codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(dir, "claude"))
	if err := os.MkdirAll(filepath.Join(dir, "claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "claude", "settings.json"), []byte(`{"model":"x","permissions":{"allow":["mcp__castwork__*"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir) // neither claude nor codex
	wd, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(wd) })
	if err := os.WriteFile(".mcp.json", []byte(`{"mcpServers":{"my-db":{"command":"db-mcp","args":["x"]},"web":{"type":"http","url":"https://example.com/mcp"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("AGENTS.md", []byte("# Project\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	for i := 0; i < 2; i++ {
		out.Reset()
		if err := testRun([]string{"init", "--client", "all", "--import", ".mcp.json"}, nil, &out); err != nil {
			t.Fatal(err)
		}
	}
	// The second init changes nothing.
	if !strings.Contains(out.String(), "keep connector my_db") || !strings.Contains(out.String(), "keep castwork in") || !strings.Contains(out.String(), "keep the Castwork section of AGENTS.md") || !strings.Contains(out.String(), "claude mcp add --scope user castwork -- ") {
		t.Fatal(out.String())
	}
	if !strings.Contains(out.String(), "keep mcp__castwork__approve and mcp__castwork__approve_snippet in permissions.ask") {
		t.Fatal(out.String())
	}
	settings, err := os.ReadFile(filepath.Join(dir, "claude", "settings.json"))
	if err != nil || !strings.Contains(string(settings), `"ask": [
      "mcp__castwork__approve",
      "mcp__castwork__approve_snippet"
    ]`) || !strings.Contains(string(settings), `"model": "x"`) || !strings.Contains(string(settings), `"mcp__castwork__*"`) {
		t.Fatal(string(settings), err)
	}
	cfg, err := os.ReadFile(filepath.Join(dir, "castwork", "config.json"))
	if err != nil || !strings.Contains(string(cfg), `"my_db"`) || strings.Contains(string(cfg), "web") {
		t.Fatal(string(cfg), err)
	}
	toml, err := os.ReadFile(filepath.Join(dir, "codex", "config.toml"))
	if err != nil || strings.Count(string(toml), "[mcp_servers.castwork]") != 1 || !strings.Contains(string(toml), `args = ["cast", "mcp"]`) {
		t.Fatal(string(toml), err)
	}
	for _, name := range []string{"AGENTS.md", "CLAUDE.md"} {
		data, err := os.ReadFile(name)
		if err != nil || strings.Count(string(data), "<!-- castwork:begin -->") != 1 || !strings.Contains(string(data), "cast.peek") {
			t.Fatal(name, string(data), err)
		}
	}
	if data, _ := os.ReadFile("AGENTS.md"); !strings.HasPrefix(string(data), "# Project\n\n<!-- castwork:begin -->") {
		t.Fatal(string(data))
	}
}

// testRun runs Castwork as orvex cast.
func testRun(args []string, in io.Reader, out io.Writer) error {
	return Run(Program{Name: "orvex cast", MCP: []string{"cast", "mcp"}, Version: "test"}, args, in, out)
}
