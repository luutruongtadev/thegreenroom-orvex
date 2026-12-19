package cast

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeLogged is a Castwork over the fake server that notes every call it
// gets in the returned file.
func fakeLogged(t *testing.T, rules []Rule) (*Castwork, string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "calls.txt")
	c := New(Config{
		MCPServers: map[string]Server{"fs": {Command: exe, Env: map[string]string{"CASTWORK_FAKE_SERVER": "1", "CASTWORK_FAKE_LOG": log}}},
		Rules:      rules,
	})
	c.Store = store(t)
	t.Cleanup(c.Close)
	return c, log
}

func served(t *testing.T, log string) []string {
	t.Helper()
	data, _ := os.ReadFile(log)
	return strings.Fields(strings.ReplaceAll(string(data), "\n", " | "))
}

const writeBoth = `async () => {
  const a = await fs.read_file({ path: "a.json" });
  const stamp = await cast.step("stamp", async () => Math.random());
  const w = await fs["write-file"]({ path: "out-" + a.name });
  let second = "";
  try { second = await fs["write-file"]({ path: "again" }); } catch (e) { second = String(e); }
  return { w, second, stamp: typeof stamp };
}`

// A call the server marks destructive pauses the run; approving runs it
// once, and the calls before answer from the log.
func TestApprovePausesAndResumes(t *testing.T) {
	c, log := fakeLogged(t, nil)
	ctx := context.Background()
	o := c.Codemode(ctx, writeBoth)
	if o.Status != "paused" || o.Pending == nil || o.Pending.Seq != 3 || o.Pending.Method != "write-file" || string(o.Pending.Args) != `{"path":"out-a"}` ||
		!strings.Contains(o.Pending.Reason, "destructiveHint") || !strings.Contains(o.Next, o.ExecutionID) {
		t.Fatalf("%+v", o)
	}
	if got := served(t, log); strings.Join(got, " ") != "read_file a.json |" {
		t.Fatal(got)
	}
	// The second write pauses again: one approval covers one call.
	o = c.Resume(ctx, o.ExecutionID, true, "ok")
	if o.Status != "paused" || o.Pending.Seq != 4 || o.Stats.Replayed != 2 {
		t.Fatalf("%+v", o)
	}
	o = c.Resume(ctx, o.ExecutionID, false, "not twice")
	if o.Status != "completed" || string(o.Result) != `{"w":"wrote out-a","second":"Error: fs.write-file rejected by a person: not twice","stamp":"number"}` {
		t.Fatalf("%+v", o)
	}
	// Each tool ran once in all: the read, then the approved write.
	if got := served(t, log); strings.Join(got, " ") != "read_file a.json | write-file out-a |" {
		t.Fatal(got)
	}
	e, err := c.Store.Execution(o.ExecutionID)
	if err != nil {
		t.Fatal(err)
	}
	if e.Status != "completed" || len(e.Calls) != 4 || e.Calls[1].Method != "step" || e.Calls[2].Decision != "approved" || e.Calls[2].Note != "ok" || e.Calls[3].Decision != "rejected" {
		t.Fatalf("%+v", e.Calls)
	}
	// A run that is not paused cannot be decided again.
	if o := c.Resume(ctx, o.ExecutionID, true, ""); o.Status != "error" || !strings.Contains(o.Error, "completed, not paused") {
		t.Fatalf("%+v", o)
	}
}

// Code that makes other calls when it runs again stops, rather than act
// on a different course.
func TestReplayDivergence(t *testing.T) {
	c, _ := fakeLogged(t, nil)
	ctx := context.Background()
	o := c.Codemode(ctx, `async () => {
  const path = Math.random() < 2 ? "a.json" : "b.json";
  await fs.read_file({ path: Date.now() % 2 === 0 ? path : path });
  await fs.read_file({ path: String(Date.now()) }).catch(() => null);
  return fs["write-file"]({ path: "x" });
}`)
	if o.Status != "paused" {
		t.Fatalf("%+v", o)
	}
	o = c.Resume(ctx, o.ExecutionID, true, "")
	if o.Status != "error" || !strings.Contains(o.Error, "replay diverged at call 2") || !strings.Contains(o.Error, "cast.step") {
		t.Fatalf("%+v", o)
	}
}

func TestRules(t *testing.T) {
	c, log := fakeLogged(t, []Rule{
		{Tool: "fs.read_file", When: `args.path.endsWith(".txt")`, Decision: Deny},
		{Tool: "fs.write-file", When: `args.path.startsWith("tmp/")`, Decision: Allow},
		{Tool: "fs.list*", Decision: Approve},
	})
	ctx := context.Background()
	o := c.Codemode(ctx, `async () => {
  const errors = [];
  try { await fs.read_file({ path: "notes.txt" }) } catch (e) { errors.push(String(e)) }
  const a = await fs.read_file({ path: "a.json" });
  const w = await fs["write-file"]({ path: "tmp/x" });
  return { errors, a: a.name, w, list: await fs.list_dir({}) };
}`)
	if o.Status != "paused" || o.Pending.Method != "list_dir" || !strings.Contains(o.Pending.Reason, "rule 2 (fs.list*)") {
		t.Fatalf("%+v", o)
	}
	o = c.Resume(ctx, o.ExecutionID, true, "")
	if o.Status != "completed" || !strings.Contains(string(o.Result), `fs.read_file denied: rule 0 (fs.read_file) when args.path.endsWith(\".txt\")`) || !strings.Contains(string(o.Result), `"w":"wrote tmp/x"`) {
		t.Fatalf("%+v %s", o, o.Result)
	}
	if got := served(t, log); strings.Join(got, " ") != "read_file a.json | write-file tmp/x | list_dir <nil> |" {
		t.Fatal(got)
	}
	if _, err := CompilePolicy([]Rule{{Tool: "a*b", Decision: Allow}}); err == nil {
		t.Fatal("accepted a * inside the tool")
	}
	if _, err := CompilePolicy([]Rule{{Tool: "fs.x", When: "args.", Decision: Allow}}); err == nil {
		t.Fatal("accepted a bad condition")
	}
}

// Without an execution log a run cannot pause, so a call that needs
// approval is refused.
func TestApprovalNeedsTheLog(t *testing.T) {
	c, _ := fakeLogged(t, nil)
	c.Store = nil
	o := c.Codemode(context.Background(), `async () => fs["write-file"]({ path: "x" })`)
	if o.Status != "error" || !strings.Contains(o.Error, "without an execution log") {
		t.Fatalf("%+v", o)
	}
}

// A step that ran is not run again; one that failed fails the same way.
func TestStepReplay(t *testing.T) {
	c, _ := fakeLogged(t, nil)
	ctx := context.Background()
	o := c.Codemode(ctx, `async () => {
  const n = await cast.step("count", async () => (await fs.count({})).n * 10);
  const bad = await cast.step("bad", async () => { throw new Error("boom") }).catch((e: any) => e.message);
  await fs["write-file"]({ path: "n" + n });
  return { n, bad, again: await cast.step("count2", () => 7) };
}`)
	if o.Status != "paused" || o.Pending.Seq != 4 {
		t.Fatalf("%+v", o)
	}
	o = c.Resume(ctx, o.ExecutionID, true, "")
	if o.Status != "completed" || string(o.Result) != `{"n":30,"bad":"boom","again":7}` || o.Stats.Replayed != 3 {
		t.Fatalf("%+v %s", o, o.Result)
	}
}
