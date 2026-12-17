package expression

import (
	"context"
	"testing"
)

func TestIntegerFEEL(t *testing.T) {
	schema := map[string]string{"amount": "int"}
	for op, expected := range map[string][3]bool{
		"=": {false, true, false}, "!=": {true, false, true},
		">": {false, false, true}, ">=": {false, true, true},
		"<": {true, false, false}, "<=": {true, true, false},
	} {
		guard, err := (Compiler{}).CompileCondition(Expression{Language: "feel", Source: "=amount " + op + " 10"}, schema)
		if err != nil {
			t.Fatal(err)
		}
		for i, want := range expected {
			got, err := guard.Evaluate(context.Background(), map[string]any{"amount": int64(i + 9)})
			if err != nil || got != want {
				t.Fatalf("%d %s 10: %v %v", i+9, op, got, err)
			}
		}
	}
}

func TestRejectInvalidCEL(t *testing.T) {
	for _, src := range []string{"unknown > 0", "amount + 1", "amount > '10'"} {
		if _, err := (Compiler{}).CompileCondition(Expression{Language: "cel", Source: src}, map[string]string{"amount": "int"}); err == nil {
			t.Fatal(src)
		}
	}
}

func TestCombinedFEEL(t *testing.T) {
	schema := map[string]string{"status": "string", "approved": "bool", "amount": "int"}
	for _, tc := range []struct {
		src  string
		want bool
	}{
		{`=status = "ready and checked" and approved`, true},
		{`status = "ready or checked" or approved = false`, false},
		{`false or approved and amount >= 10`, true},
		{`(false or approved) and amount < 10`, false},
		{`status != "rework" and approved != false`, true},
	} {
		p, err := (Compiler{}).CompileCondition(Expression{Language: "feel", Source: tc.src}, schema)
		if err != nil {
			t.Fatal(tc.src, err)
		}
		got, err := p.Evaluate(context.Background(), map[string]any{"status": "ready and checked", "approved": true, "amount": int64(10)})
		if err != nil || got != tc.want {
			t.Fatal(tc.src, got, err)
		}
	}
	for _, src := range []string{`status > "ready"`, "amount = true", "unknown", "approved && true", "approved()", "false and", "approved or (false", "amount = 1and true", "amount = 1.5", "amount = 1 or date(now)"} {
		if _, err := (Compiler{}).CompileCondition(Expression{Language: "feel", Source: src}, schema); err == nil {
			t.Fatalf("accepted %q", src)
		}
	}
}
