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
