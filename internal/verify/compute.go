package verify

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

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
	for x, what := range map[string]string{s.At: "date", s.After: "duration"} {
		if !strings.HasPrefix(x, "=") {
			if x != "" && what == "duration" {
				return fmt.Errorf("invalid timer duration %q", x)
			}
			if x != "" {
				if _, err := feel.ParseTime(x); err != nil {
					return err
				}
			}
			continue
		}
		e, err := feel.Compile(x, types)
		if err != nil {
			return fmt.Errorf("timer: %w", err)
		}
		allowed := map[string][]string{"date": {"any", "string", "date", "datetime"}, "duration": {"any", "string", "duration", "number"}}[what]
		if !slices.Contains(allowed, e.Type()) {
			return fmt.Errorf("timer: the expression gives %s, not a %s", e.Type(), what)
		}
		m.exprs[timerKey+x] = e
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

// timerKey keeps timers apart from mappings with the same source: a
// mapping that is a plain path is not run as an expression.
const timerKey = "timer "

// maxDelay is a hundred years, which also fits a time.Duration.
const maxDelay = 100 * 366 * 86400

// Delay is how many seconds a timer waits from now. A date in the past
// fires at once.
func (m Program) Delay(s *ir.Step, vars map[string]any, now int64) (int64, error) {
	if s.At == "" && s.After == "" {
		return s.Seconds, nil
	}
	env := maps.Clone(vars)
	if env == nil {
		env = map[string]any{}
	}
	env["now"] = now
	var seconds int64
	var err error
	if s.After != "" {
		seconds, err = m.exprs[timerKey+s.After].Seconds(context.Background(), env)
	} else {
		var at time.Time
		if e := m.exprs[timerKey+s.At]; e != nil {
			at, err = e.Time(context.Background(), env)
		} else {
			at, err = feel.ParseTime(s.At)
		}
		seconds = at.Unix() - now
	}
	if err != nil {
		return 0, fmt.Errorf("%s: %w", s.ID, err)
	}
	return max(0, min(seconds, maxDelay)), nil
}
