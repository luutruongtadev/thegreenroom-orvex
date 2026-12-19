package cast

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

// The test binary doubles as a small MCP server over a fixed set of files.
func TestMain(m *testing.M) {
	if os.Getenv("CASTWORK_FAKE_SERVER") == "1" {
		fakeServer()
		return
	}
	os.Exit(m.Run())
}

var files = map[string]string{"a.json": `{"name":"a","deps":["b"]}`, "b.json": `{"name":"b","deps":[]}`, "notes.txt": "plain text"}

func fakeServer() {
	out := json.NewEncoder(os.Stdout)
	in := bufio.NewScanner(os.Stdin)
	fmt.Println("server log line that is not JSON")
	for in.Scan() {
		var req struct {
			ID     json.RawMessage
			Method string
			Params struct {
				Name      string
				Arguments map[string]any
				Cursor    string
			}
		}
		if json.Unmarshal(in.Bytes(), &req) != nil || len(req.ID) == 0 {
			continue
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "fake"}}
			// A request from the server in the middle of the exchange.
			out.Encode(map[string]any{"jsonrpc": "2.0", "id": "s1", "method": "ping"})
		case "tools/list":
			path := map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string", "description": "File name"}}, "required": []string{"path"}}
			if req.Params.Cursor == "" {
				result = map[string]any{"tools": []any{
					map[string]any{"name": "read_file", "description": "Read a file.", "inputSchema": path},
					map[string]any{"name": "list_dir", "description": "List file names.", "inputSchema": map[string]any{"type": "object"}},
				}, "nextCursor": "2"}
			} else {
				result = map[string]any{"tools": []any{
					map[string]any{"name": "write-file", "description": "Write a file.", "inputSchema": path, "annotations": map[string]any{"destructiveHint": true}},
					map[string]any{"name": "count", "description": "Count files.", "inputSchema": map[string]any{"type": "object"}, "outputSchema": map[string]any{"type": "object", "properties": map[string]any{"n": map[string]any{"type": "integer"}}}},
				}}
			}
		case "tools/call":
			text := func(s string, isErr bool) map[string]any {
				return map[string]any{"content": []any{map[string]any{"type": "text", "text": s}}, "isError": isErr}
			}
			switch req.Params.Name {
			case "read_file":
				p, _ := req.Params.Arguments["path"].(string)
				if f, ok := files[p]; ok {
					result = text(f, false)
				} else {
					result = text("no file "+p, true)
				}
			case "list_dir":
				result = text("a.json\nb.json\nnotes.txt", false)
			case "count":
				result = map[string]any{"content": []any{map[string]any{"type": "text", "text": "3 files"}}, "structuredContent": map[string]any{"n": len(files)}}
			default:
				result = text("unexpected", true)
			}
		}
		out.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}
}

func fake(t *testing.T) *Castwork {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := New(Config{MCPServers: map[string]Server{"fs": {Command: exe, Env: map[string]string{"CASTWORK_FAKE_SERVER": "1"}}}})
	t.Cleanup(c.Close)
	return c
}

// Several steps in one run: list, read each, follow a reference, and
// return only the summary.
func TestCodemodeRunsManyStepsInOneCall(t *testing.T) {
	c := fake(t)
	var logged []Record
	c.Log = func(r Record) { logged = append(logged, r) }
	o := c.Codemode(context.Background(), `async () => {
  const names = (await fs.list_dir({}) as string).split("\n").filter(n => n.endsWith(".json"));
  const pkgs = [];
  for (const path of names) pkgs.push(await fs.read_file({ path }));
  const missing = pkgs.flatMap((p: any) => p.deps).filter((d: string) => !pkgs.some((p: any) => p.name === d));
  console.log("checked", names.length);
  return { packages: pkgs.map((p: any) => p.name), missing, count: (await fs.count({})).n, text: await fs.read_file({ path: "notes.txt" }) };
}`)
	if o.Status != "completed" {
		t.Fatal(o.Error)
	}
	if string(o.Result) != `{"packages":["a","b"],"missing":[],"count":3,"text":"plain text"}` || o.Stats.Calls != 5 || len(o.Logs) != 1 {
		t.Fatal(string(o.Result), o.Stats, o.Logs)
	}
	if len(logged) != 1 || len(logged[0].Calls) != 5 || logged[0].Calls[1].Method != "read_file" || string(logged[0].Calls[1].Args) != `{"path":"a.json"}` {
		t.Fatal(logged)
	}
}

func TestCodemodeErrorsAndDiscovery(t *testing.T) {
	c := fake(t)
	o := c.Codemode(context.Background(), `async () => fs.read_file({ path: "nope" })`)
	if o.Status != "error" || !strings.Contains(o.Error, "fs.read_file: no file nope") {
		t.Fatal(o)
	}
	o = c.Codemode(context.Background(), `async () => fs.read({ path: "a.json" })`)
	if o.Status != "error" || !strings.Contains(o.Error, `cast.search("read")`) {
		t.Fatal(o)
	}
	o = c.Codemode(context.Background(), `async () => ({ hits: await cast.search("write"), decl: await cast.describe("fs.read_file"), all: await cast.describe("fs") })`)
	var got struct {
		Hits []Match
		Decl string
		All  string
	}
	if o.Status != "completed" || json.Unmarshal(o.Result, &got) != nil {
		t.Fatal(o)
	}
	if len(got.Hits) != 1 || got.Hits[0].Path != "fs.write-file" {
		t.Fatal(got.Hits)
	}
	if got.Decl != "/** Read a file. */\nfs.read_file(args: { path: string /* File name */ }): Promise<unknown>" {
		t.Fatal(got.Decl)
	}
	if !strings.Contains(got.All, `fs["write-file"](args: { path: string /* File name */ }): Promise<unknown> // changes data`) || !strings.Contains(got.All, "fs.count(args: Record<string, unknown>): Promise<{ n?: number }>") {
		t.Fatal(got.All)
	}
	c.MaxResult = 64
	o = c.Codemode(context.Background(), `async () => "x".repeat(1000)`)
	if o.Status != "completed" || !o.Truncated || o.Stats.ResultBytes != 1002 {
		t.Fatal(o)
	}
}

func TestConnectorNames(t *testing.T) {
	for _, bad := range []string{"cast", "console", "my-server", "1fs", "__cast_x"} {
		if ValidConnector(bad) == nil {
			t.Error("accepted", bad)
		}
	}
	if err := ValidConnector("github"); err != nil {
		t.Fatal(err)
	}
}
