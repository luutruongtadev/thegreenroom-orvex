package cast

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestLiterals(t *testing.T) {
	js := `async()=>{const a=await fs.read_file({path:"a.json"}),b=/x"y/g.test('q\'z'),c=` + "`t ${n+1}`" + `,d=1.5e+3,e=0x1F,f=x/2/y;return{n:a.name,s:` + "`plain`" + `,k:"k"}}`
	lits, err := literals(js)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range lits {
		got = append(got, string(l.kind)+l.key+"="+js[l.start:l.end])
	}
	// The regular expression and the template with a substitution are not
	// literals; the division is not a regular expression.
	want := `Spath="a.json" S='q\'z' Nd=1.5e+3 Ne=0x1F N=2 Ss=` + "`plain`" + ` Sk="k"`
	if strings.Join(got, " ") != want {
		t.Fatalf("%s\n%s", strings.Join(got, " "), want)
	}
}

const readName = `async () => {
  const pkg = await fs.read_file({ path: %q });
  const n = (await fs.count({})).n;
  return { name: pkg.name, deps: pkg.deps.length, n, limit: %d };
}`

func runs(t *testing.T, c *Castwork, code string, args ...[]any) {
	t.Helper()
	for _, a := range args {
		code := fmtCode(code, a...)
		if o := c.Codemode(context.Background(), code); o.Status != "completed" {
			t.Fatalf("%+v", o)
		}
	}
}

func fmtCode(code string, a ...any) string {
	for _, v := range a {
		b, _ := json.Marshal(v)
		i := strings.IndexAny(code, "%")
		code = code[:i] + string(b) + code[i+2:]
	}
	return code
}

// The same code with other values, run three times, becomes a candidate
// that replays against each run; approved, code calls it with cast.run.
func TestSnippetMining(t *testing.T) {
	c, log := fakeLogged(t, nil)
	ctx := context.Background()
	runs(t, c, readName, []any{"a.json", 5}, []any{"b.json", 5})
	if s, _ := c.Store.Snippets(); len(s) != 0 {
		t.Fatal(s)
	}
	o := c.Codemode(ctx, fmtCode(readName, "a.json", 5))
	if o.Status != "completed" || !strings.Contains(strings.Join(o.Logs, "\n"), "snippet candidate") {
		t.Fatalf("%+v", o)
	}
	all, err := c.Store.Snippets()
	if err != nil || len(all) != 1 {
		t.Fatal(all, err)
	}
	s := all[0]
	// path differs between the runs; the limit does not.
	if s.Status != "candidate" || len(s.Params) != 1 || s.Params[0].Name != "path" || s.Params[0].Type != "string" || len(s.Tests) != 3 ||
		strings.Join(s.Tools, " ") != "fs.count fs.read_file" || !strings.Contains(s.Code, "__in.path") || !strings.Contains(s.Code, "limit: 5") {
		t.Fatalf("%+v", s)
	}
	for _, tc := range s.Tests {
		if !tc.Passed {
			t.Fatal(tc)
		}
	}
	before := len(served(t, log))
	if err := c.Store.ApproveSnippet(s.ID, "Bad Name", ""); err == nil {
		t.Fatal("accepted a bad name")
	}
	if err := c.Store.ApproveSnippet(s.ID, "package-info", "Read a package file and count files"); err != nil {
		t.Fatal(err)
	}
	o = c.Codemode(ctx, `async () => ({
  found: (await cast.search("package")).map((m: any) => m.path),
  decl: await cast.describe("snippet.package-info"),
  out: await cast.run("package-info", { path: "b.json" }),
  bad: await cast.run("package-info", {}).catch((e: any) => e.message),
})`)
	var got struct {
		Found []string
		Decl  string
		Out   map[string]any
		Bad   string
	}
	if o.Status != "completed" || json.Unmarshal(o.Result, &got) != nil {
		t.Fatalf("%+v", o)
	}
	if got.Found[0] != "snippet.package-info" || got.Decl != "/** Read a package file and count files */\ncast.run(\"package-info\", input: { path: string }): Promise<unknown>" ||
		got.Out["name"] != "b" || got.Out["limit"] != float64(5) || !strings.Contains(got.Bad, "needs input.path, a string") {
		t.Fatalf("%+v", got)
	}
	// The snippet's calls are real calls, made once each.
	if n := len(served(t, log)); n != before+6 { // two calls, three fields each
		t.Fatal(n, before)
	}
	if err := c.Store.RejectSnippet("package-info"); err != nil {
		t.Fatal(err)
	}
	if o := c.Codemode(ctx, `async () => cast.run("package-info", { path: "a.json" })`); o.Status != "error" || !strings.Contains(o.Error, "no snippet") {
		t.Fatalf("%+v", o)
	}
	// A rejected shape is not proposed again.
	if more, err := c.Mine(ctx); err != nil || len(more) != 0 {
		t.Fatal(more, err)
	}
}

// Code whose result does not follow from its calls and values fails its
// replay tests and is not offered.
func TestSnippetNeedsPassingReplays(t *testing.T) {
	c, _ := fakeLogged(t, nil)
	code := `async () => ({ file: await fs.read_file({ path: %q }), at: Math.random() })`
	runs(t, c, code, []any{"a.json"}, []any{"b.json"}, []any{"notes.txt"})
	all, _ := c.Store.Snippets()
	if len(all) != 1 || all[0].Status != "failed" || all[0].Tests[0].Passed || !strings.Contains(all[0].Tests[0].Error, "result differs") {
		t.Fatalf("%+v", all)
	}
	if err := c.Store.ApproveSnippet(all[0].ID, "random", ""); err == nil {
		t.Fatal("approved a failing snippet")
	}
}

// One run, its parameters named by hand, becomes a candidate too.
func TestProposeSnippet(t *testing.T) {
	c, _ := fakeLogged(t, nil)
	ctx := context.Background()
	o := c.Codemode(ctx, fmtCode(readName, "b.json", 7))
	s, err := c.Propose(ctx, o.ExecutionID, "pkg", "Read one package", map[string]string{"file": "b.json", "limit": "7"})
	if err != nil || s.Status != "candidate" || len(s.Params) != 2 || s.Params[0].Name != "file" || s.Params[1].Type != "number" || !s.Tests[0].Passed {
		t.Fatalf("%+v %v", s, err)
	}
	if _, err := c.Propose(ctx, o.ExecutionID, "pkg", "", map[string]string{"file": "nope.json"}); err == nil || !strings.Contains(err.Error(), `no literal "nope.json"`) {
		t.Fatal(err)
	}
	if err := c.Store.ApproveSnippet(s.ID, "pkg", ""); err != nil {
		t.Fatal(err)
	}
	o = c.Codemode(ctx, `async () => cast.run("pkg", { file: "a.json", limit: 2 })`)
	if o.Status != "completed" || string(o.Result) != `{"name":"a","deps":1,"n":3,"limit":2}` {
		t.Fatalf("%+v", o)
	}
}
