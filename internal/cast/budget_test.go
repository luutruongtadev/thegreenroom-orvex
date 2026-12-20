package cast

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A budget from the config bounds the calls of one run, in all and per
// tool, and code cannot catch going over it.
func TestBudget(t *testing.T) {
	c, log := fakeLogged(t, []Rule{{Tool: "*", Decision: Allow}})
	c.Config.Limits = &Budget{Calls: 3, Seconds: 5, MemoryMB: 32, Tools: map[string]int{"fs.read*": 2}}
	c = New(c.Config)
	c.Store = store(t)
	t.Cleanup(c.Close)
	if c.MaxCalls != 3 || c.Limits.Timeout != 5*time.Second || c.Limits.Memory != 32<<20 {
		t.Fatalf("%d %s %d", c.MaxCalls, c.Limits.Timeout, c.Limits.Memory)
	}
	ctx := context.Background()
	o := c.Codemode(ctx, `async () => {
  const out = [];
  for (const p of ["a.json", "b.json", "c.json"]) {
    try { out.push(await fs.read_file({ path: p })); } catch (e) { out.push(String(e)); }
  }
  return out;
}`)
	if o.Status != "error" || !strings.Contains(o.Error, `limits.tools["fs.read*"]`) || o.Stats.Calls != 2 {
		t.Fatalf("%+v", o)
	}
	if got := served(t, log); strings.Join(got, " ") != "read_file a.json | read_file b.json |" {
		t.Fatal(got)
	}
	o = c.Codemode(ctx, `async () => {
  await cast.step("a", async () => 1);
  await fs.read_file({ path: "a.json" });
  await fs.read_file({ path: "b.json" });
  await cast.step("b", async () => 2);
}`)
	if o.Status != "error" || !strings.Contains(o.Error, "more than 3 calls") {
		t.Fatalf("%+v", o)
	}
}

func TestBudgetConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	t.Setenv("CASTWORK_CONFIG", path)
	for body, want := range map[string]string{
		`{"limits":{"calls":-1}}`:                     "limits.calls",
		`{"limits":{"seconds":7200}}`:                 "limits.seconds",
		`{"limits":{"tools":{"fs.*.x*":1}}}`:          "limits.tools",
		`{"limits":{"tools":{"fs.read_file":-2}}}`:    "limits.tools",
		`{"limits":{"calls":50,"tools":{"fs.*":10}}}`: "",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := LoadConfig()
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v", body, err)
		}
	}
}
