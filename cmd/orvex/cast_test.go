package main

import (
	"bytes"
	"encoding/json"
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
	if err := castCLI([]string{"mcp"}, in, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], `"name":"codemode"`) || !strings.Contains(lines[0], "Namespaces: none configured") {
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
	data, err := os.ReadFile(filepath.Join(dir, "executions.jsonl"))
	if err != nil || strings.Count(string(data), "\n") != 2 {
		t.Fatal(string(data), err)
	}
}
