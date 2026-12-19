package cast

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// echo answers every call with its arguments and records the logs.
type echo struct {
	calls []string
	logs  []string
}

func (e *echo) Call(_ context.Context, connector, method, args string) (string, error) {
	e.calls = append(e.calls, connector+"."+method)
	if method == "fail" {
		return "", fmt.Errorf("tool failed")
	}
	return fmt.Sprintf(`{"connector":%q,"method":%q,"args":%s}`, connector, method, args), nil
}
func (e *echo) Meta(_ context.Context, op, arg string) (string, error) {
	return `"` + op + ":" + arg + `"`, nil
}
func (e *echo) Log(line string) { e.logs = append(e.logs, line) }

func runCode(t *testing.T, code string, limits Limits) (*echo, string, error) {
	t.Helper()
	h := &echo{}
	out, err := QuickJS{Prelude: Prelude([]string{"fs"})}.Run(context.Background(), code, h, limits)
	return h, out, err
}

func TestRunTypeScriptAgainstTools(t *testing.T) {
	h, out, err := runCode(t, `async () => {
  const a: any = await fs.read_file({ path: "a.txt" });
  const b = await fs["list-dir"]({ path: a.args.path });
  console.log("read", a.method, { n: 1 });
  return { first: a.method, second: b.method, desc: await cast.describe("fs.read_file") };
}`, DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(out, err)
	}
	if got["first"] != "read_file" || got["second"] != "list-dir" || got["desc"] != "describe:fs.read_file" {
		t.Fatal(got)
	}
	if strings.Join(h.calls, ",") != "fs.read_file,fs.list-dir" || len(h.logs) != 1 || h.logs[0] != `read read_file {"n":1}` {
		t.Fatal(h.calls, h.logs)
	}
}

func TestToolErrorsThrow(t *testing.T) {
	_, out, err := runCode(t, `async () => {
  try { await fs.fail({}); return "no"; } catch (e) { return String(e.message); }
}`, DefaultLimits)
	if err != nil || !strings.Contains(out, "tool failed") {
		t.Fatal(out, err)
	}
	if _, _, err := runCode(t, `async () => { await fs.fail({}) }`, DefaultLimits); err == nil || !strings.Contains(err.Error(), "tool failed") {
		t.Fatal(err)
	}
	if _, _, err := runCode(t, `async () => { const x: number = ; }`, DefaultLimits); err == nil || !strings.Contains(err.Error(), "does not compile") {
		t.Fatal(err)
	}
	if _, _, err := runCode(t, `42`, DefaultLimits); err == nil || !strings.Contains(err.Error(), "must be a function") {
		t.Fatal(err)
	}
}

func TestLimits(t *testing.T) {
	began := time.Now()
	_, _, err := runCode(t, `async () => { for (;;) {} }`, Limits{Timeout: time.Second, Memory: 64 << 20})
	if err == nil || !strings.Contains(err.Error(), "stopped after") || time.Since(began) > 10*time.Second {
		t.Fatal(err, time.Since(began))
	}
	_, _, err = runCode(t, `async () => { const a = []; for (;;) a.push(new Array(10000).fill(a.length)); }`, Limits{Timeout: 30 * time.Second, Memory: 16 << 20})
	if err == nil || !strings.Contains(err.Error(), "memory") {
		t.Fatal(err)
	}
}

// The sandbox reaches neither the network nor the files of this machine.
func TestSandboxHasNoHostAccess(t *testing.T) {
	_, out, err := runCode(t, `async () => {
  const seen: string[] = [];
  for (const name of ["fetch", "require", "process", "XMLHttpRequest", "WebSocket", "Deno", "Bun"]) {
    if (typeof (globalThis as any)[name] !== "undefined") seen.push(name);
  }
  try {
    const std: any = await import("qjs:std");
    const f = std.open("/etc/passwd", "r");
    if (f) seen.push("read /etc/passwd");
    const g = std.open("../../../../etc/passwd", "r");
    if (g) seen.push("read ../etc/passwd");
  } catch (e) {}
  try {
    const os: any = await import("qjs:os");
    const [names] = os.readdir("/");
    if (names && names.filter((n: string) => n !== "." && n !== "..").length) seen.push("non-empty root " + names);
  } catch (e) {}
  return seen;
}`, DefaultLimits)
	if err != nil || out != "[]" {
		t.Fatal(out, err)
	}
}
