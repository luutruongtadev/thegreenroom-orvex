package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

func TestV2ExitCodes(t *testing.T) {
	d := "../../examples/verify/"
	tmp := t.TempDir()
	check := func(code int, suite string, flags ...string) {
		t.Helper()
		args := append([]string{"verify", d + "before.yaml", d + "after.yaml", suite}, flags...)
		if err := run(args); exitCode(err) != code {
			t.Fatalf("%v: %v exit %d want %d", args, err, exitCode(err), code)
		}
	}
	check(0, d+"v2.json", "--summary", "--min-node", "100")
	check(1, d+"suite.json", "--summary")
	for _, tc := range []struct {
		expr string
		code int
	}{{"false", 1}, {"isNodeExecuted('ghost')", 2}} {
		p := filepath.Join(tmp, "suite.json")
		if err := os.WriteFile(p, []byte(`{"types":{"amount":"int"},"mocks":{"pay":{}},"cases":[{"id":"x","variables":{"amount":2},"assert":["`+tc.expr+`"]}]}`), 0600); err != nil {
			t.Fatal(err)
		}
		check(tc.code, p, "--summary")
	}
	check(2, d+"v2.json", "--min-flow", "101")
	check(3, d+"v2.json", "--summary", "--min-branch", "80")
	check(3, d+"v2.json", "--summary", "--min-flow", "99")
	p := filepath.Join(tmp, "suggest.json")
	check(0, d+"v2.json", "--generate", p)
	check(2, d+"v2.json", "--generate", p)
	b, err := os.ReadFile(p)
	var v verify.Suggestions
	if err != nil || json.Unmarshal(b, &v) != nil || len(v.Cases) == 0 || !v.Cases[0].Generated {
		t.Fatal(err, string(b))
	}
}
