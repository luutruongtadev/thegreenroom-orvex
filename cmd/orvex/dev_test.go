package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalTools(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "starter")
	if err := initCLI([]string{dir}); err != nil {
		t.Fatal(err)
	}
	if err := initCLI([]string{dir}); err == nil {
		t.Fatal("overwrote starter")
	}
	if err := runCLI([]string{filepath.Join(dir, "process.yaml"), filepath.Join(dir, "suite.json")}); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "invoice")
	bpmn := "../../examples/payment.bpmn"
	if err := migrateCLI([]string{bpmn, out}); err != nil {
		t.Fatal(err)
	}
	if err := verifyCLI([]string{bpmn, filepath.Join(out, "process.json"), filepath.Join(out, "suite.json")}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "review.json")); err != nil {
		t.Fatal(err)
	}
}

func TestMCPProtocol(t *testing.T) {
	t.Setenv("ORVEX_URL", "")
	var output bytes.Buffer
	input := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"orvex_list_processes"}}
{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"orvex_validate_bpmn","arguments":{"definition":{"Format":".yaml","Source":"apiVersion: orvex/v1\nkind: Workflow\nmetadata: {id: Test}\nspec: {start: Done, steps: {Done: {type: end}}}"}}}}
`
	if err := serveMCP(strings.NewReader(input), &output); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 4 || !strings.Contains(lines[0], "protocolVersion") || strings.Contains(lines[1], "inspect_instance") || !strings.Contains(lines[2], `"isError":true`) || !strings.Contains(lines[3], `"isError":false`) {
		t.Fatal(lines)
	}
}

func TestMCPReadOnly(t *testing.T) {
	t.Setenv("ORVEX_MCP_FIXTURES", "0")
	t.Setenv("ORVEX_TOKEN", "test-only")
	t.Setenv("ORVEX_TENANT", "demo")
	id := strings.Repeat("a", 32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/v1/tenants/demo/instances/"+id || r.Header.Get("Authorization") != "Bearer test-only" {
			t.Error("unexpected request")
			w.WriteHeader(403)
			return
		}
		_, _ = w.Write([]byte(`{"Variables":{"password":"private"},"Status":"incident","Waits":[{"Status":"incident","Step":"Pay","Failure":"offline"}]}`))
	}))
	defer server.Close()
	t.Setenv("ORVEX_URL", server.URL)
	base, err := agentBase()
	if err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(object{"id": id})
	for _, name := range []string{"inspect_instance", "explain_incident"} {
		result, err := callTool(context.Background(), base, "orvex_"+name, args)
		b, _ := json.Marshal(result)
		if err != nil || bytes.Contains(b, []byte("private")) || name == "explain_incident" && !bytes.Contains(b, []byte("offline")) {
			t.Fatal(result, err)
		}
	}
	for _, name := range []string{"generate_test", "deploy", "cancel"} {
		if _, err := callTool(context.Background(), base, "orvex_"+name, args); err == nil {
			t.Fatal(name)
		}
	}
	t.Setenv("ORVEX_URL", "http://example.com")
	if _, err := agentBase(); err == nil {
		t.Fatal("accepted cleartext remote")
	}
}
