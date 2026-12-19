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
			// Each call is noted, so tests can tell a replayed call from a real one.
			if log := os.Getenv("CASTWORK_FAKE_LOG"); log != "" {
				f, _ := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
				fmt.Fprintln(f, req.Params.Name, req.Params.Arguments["path"])
				f.Close()
			}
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
			case "write-file":
				p, _ := req.Params.Arguments["path"].(string)
				result = text("wrote "+p, false)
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
	c.Store = store(t)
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
	e, err := c.Store.Execution(o.ExecutionID)
	if err != nil {
		t.Fatal(err)
	}
	if e.Status != "completed" || !strings.Contains(e.Code, "list_dir") || len(e.Calls) != 5 || e.Calls[1].Method != "read_file" || string(e.Calls[1].Args) != `{"path":"a.json"}` || len(e.Logs) != 1 {
		t.Fatal(e)
	}
	// Each call's value is kept for replay.
	if got, err := c.Store.CallResult(o.ExecutionID, 2); err != nil || string(got) != `{"name":"a","deps":["b"]}` {
		t.Fatal(string(got), err)
	}
	if runs, err := c.Store.Executions(5); err != nil || len(runs) != 1 || runs[0].Stats.Calls != 5 {
		t.Fatal(runs, err)
	}
}

func store(t *testing.T) *Store {
	t.Helper()
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// A result too large to return is kept: the agent gets a preview, its
// shape and a handle, and reads it back in later code.
func TestLargeResultsComeBackThroughAHandle(t *testing.T) {
	c := fake(t)
	c.Store = store(t)
	c.MaxResult = 256
	o := c.Codemode(context.Background(), `async () => Array.from({ length: 50 }, (_, i) => ({ id: i, name: "item " + i, tags: ["a", "b"] }))`)
	if o.Status != "completed" || !o.Truncated || o.Handle != o.ExecutionID || len(o.Result) > 256 {
		t.Fatal(o)
	}
	if o.Shape != "array(50) of {id: number, name: string, tags: array(2) of string}" || !strings.Contains(string(o.Result), "cast.peek") {
		t.Fatal(o.Shape, string(o.Result))
	}
	p := c.Codemode(context.Background(), `async () => {
  const page = await cast.peek("`+o.Handle+`", { offset: 48 });
  const one = await cast.peek("`+o.Handle+`", { path: "[7].name" });
  const all = await cast.load("`+o.Handle+`");
  return { length: page.length, ids: page.items.map((x: any) => x.id), name: one.value, sum: all.reduce((s: number, x: any) => s + x.id, 0) };
}`)
	if p.Status != "completed" || string(p.Result) != `{"length":50,"ids":[48,49],"name":"item 7","sum":1225}` {
		t.Fatal(p)
	}
	q := c.Codemode(context.Background(), `async () => cast.peek("0000000000000000")`)
	if q.Status != "error" || !strings.Contains(q.Error, "did not complete") {
		t.Fatal(q)
	}
	// Without a store there is no handle, only the preview.
	c.Store = nil
	o = c.Codemode(context.Background(), `async () => "x".repeat(1000)`)
	if !o.Truncated || o.Handle != "" || !strings.Contains(string(o.Result), "return a smaller value") {
		t.Fatal(o)
	}
}

func TestPeek(t *testing.T) {
	doc := []byte(`{"b":{"list":[1,2,3,4],"text":"héllo world"},"a":true}`)
	for _, tc := range []struct {
		o    PeekOptions
		want string
	}{
		{PeekOptions{}, `{"entries":{"a":true,"b":{"list":[1,2,3,4],"text":"héllo world"}},"keys":["a","b"],"length":2,"offset":0,"path":"","type":"object"}`},
		{PeekOptions{Path: "b.list", Offset: 1, Limit: 2}, `{"items":[2,3],"length":4,"offset":1,"path":"b.list","type":"array"}`},
		{PeekOptions{Path: "b.text", Offset: 1, Limit: 4}, `{"length":11,"offset":1,"path":"b.text","type":"string","value":"éllo"}`},
		{PeekOptions{Path: "b.list[3]"}, `{"path":"b.list[3]","type":"number","value":4}`},
		{PeekOptions{Path: "b.list", Offset: 9}, `{"items":[],"length":4,"offset":4,"path":"b.list","type":"array"}`},
	} {
		got, err := Peek(doc, tc.o)
		if err != nil || got != tc.want {
			t.Errorf("%+v: %s %v", tc.o, got, err)
		}
	}
	for _, path := range []string{"c", "b.list.9", "a.x"} {
		if _, err := Peek(doc, PeekOptions{Path: path}); err == nil {
			t.Error("no error for", path)
		}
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
	o = c.Codemode(context.Background(), `async () => ({ hits: await cast.search("write"), ranked: await cast.search("Write file zzz"), every: await cast.search(""), decl: await cast.describe("fs.read_file"), all: await cast.describe("fs") })`)
	var got struct {
		Hits   []Match
		Ranked []Match
		Every  []Match
		Decl   string
		All    string
	}
	if o.Status != "completed" || json.Unmarshal(o.Result, &got) != nil {
		t.Fatal(o)
	}
	if len(got.Hits) != 1 || got.Hits[0].Path != "fs.write-file" {
		t.Fatal(got.Hits)
	}
	// Tools that match some of the words still come back, best first.
	if len(got.Ranked) != 4 || got.Ranked[0].Path != "fs.write-file" || len(got.Every) != 4 {
		t.Fatal(got.Ranked, got.Every)
	}
	if got.Decl != "/** Read a file. */\nfs.read_file(args: { path: string /* File name */ }): Promise<unknown>" {
		t.Fatal(got.Decl)
	}
	if !strings.Contains(got.All, `fs["write-file"](args: { path: string /* File name */ }): Promise<unknown> // changes data`) || !strings.Contains(got.All, "fs.count(args: Record<string, unknown>): Promise<{ n?: number }>") {
		t.Fatal(got.All)
	}
	c.MaxResult = 64
	o = c.Codemode(context.Background(), `async () => "x".repeat(1000)`)
	if o.Status != "completed" || !o.Truncated || o.Stats.ResultBytes != 1002 || o.Shape != "string(1000)" {
		t.Fatal(o)
	}
}

func TestConnectorNames(t *testing.T) {
	for _, bad := range []string{"cast", "snippet", "console", "my-server", "1fs", "__cast_x"} {
		if ValidConnector(bad) == nil {
			t.Error("accepted", bad)
		}
	}
	if err := ValidConnector("github"); err != nil {
		t.Fatal(err)
	}
}
