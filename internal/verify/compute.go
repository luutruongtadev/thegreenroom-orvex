package verify

import (
	"context"
	"fmt"
	"maps"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/feel"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
)

// computed reports whether a mapping source is an expression to run, not a
// plain path: "= price * quantity" but not "= order.total".
func computed(x string) bool {
	x = strings.TrimSpace(x)
	return strings.HasPrefix(x, "=") && !validPath(source(x))
}

func (m Program) compile(x string, types map[string]string) (*feel.Expr, error) {
	e, err := feel.Compile(x, types)
	if err == nil {
		m.exprs[x] = e
	}
	return e, err
}

// At sets the clock that now() and today() read in mappings.
func (m Program) At(now int64) Program {
	m.now = now
	return m
}

// value reads a mapping source: a path, or an expression compiled with its
// step. It reports false when a path leads nowhere.
func (m Program) value(x string, vars map[string]any) (any, bool, error) {
	e := m.exprs[x]
	if e == nil {
		v, ok := lookup(vars, source(x))
		return v, ok, nil
	}
	env := maps.Clone(vars)
	if env == nil {
		env = map[string]any{}
	}
	env["now"] = m.now
	v, err := e.Eval(context.Background(), env)
	if err != nil {
		return nil, false, err
	}
	v, err = Normalize(v)
	return v, true, err
}

// stored is the variable type that keeps what an expression returns.
func stored(kind string) string {
	switch kind {
	case "date", "datetime", "duration", "months":
		return "string"
	}
	return kind
}

// compute compiles the expressions of a step's mappings and checks what
// they return as far as their source tells.
func (m Program) compute(s *ir.Step, types map[string]string) error {
	for target, x := range s.Inputs {
		if !computed(x) {
			continue
		}
		schema := maps.Clone(types)
		schema["loopCounter"] = "int"
		if _, err := m.compile(x, schema); err != nil {
			return fmt.Errorf("input %s: %w", target, err)
		}
	}
	schema := maps.Clone(types)
	maps.Copy(schema, s.Results)
	maps.Copy(schema, s.Form)
	for target, x := range s.Outputs {
		if !computed(x) {
			continue
		}
		e, err := m.compile(x, schema)
		if err != nil {
			return fmt.Errorf("output %s: %w", target, err)
		}
		want := types[target]
		if want == "int" {
			want = "number" // whole or not shows when it runs
		}
		if got := stored(e.Type()); got != "any" && got != want {
			return fmt.Errorf("output %s: the expression gives %s, the variable is %s", target, got, types[target])
		}
	}
	for what, x := range map[string]string{"assignee": s.Assignee, "correlation key": s.Correlation} {
		if !computed(x) {
			continue
		}
		e, err := m.compile(x, types)
		if err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		if t := e.Type(); t != "string" && t != "any" && !(t == "number" && what != "assignee") {
			return fmt.Errorf("%s: the expression gives %s", what, t)
		}
	}
	return nil
}
