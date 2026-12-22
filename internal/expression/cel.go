package expression

import (
	"context"
	"fmt"
	"maps"
	"strings"

	"github.com/google/cel-go/cel"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/feel"
)

type Compiler struct{}
type program struct {
	cel.Program
	thresholds []Threshold
	// decimals are the declared paths of type number. A whole one is stored
	// as an integer, which CEL would not mix with its doubles.
	decimals []string
}

func (Compiler) CompileCondition(x Expression, schema map[string]string) (Condition, error) {
	opts := []cel.EnvOption{cel.ParserExpressionSizeLimit(4096)}
	for k, v := range schema {
		if strings.Contains(k, ".") {
			continue
		}
		t := map[string]*cel.Type{"object": cel.MapType(cel.StringType, cel.DynType), "array": cel.ListType(cel.DynType), "int": cel.IntType, "number": cel.DoubleType, "bool": cel.BoolType, "string": cel.StringType}[v]
		if t == nil {
			return nil, fmt.Errorf("unsupported type %s for %s", v, k)
		}
		opts = append(opts, cel.Variable(k, t))
	}
	src := strings.TrimSpace(x.Source)
	switch strings.ToLower(x.Language) {
	case "cel":
	case "feel":
		var err error
		// The simplest conditions compile to CEL, where Verify can also see
		// their thresholds. Everything else runs as FEEL.
		if src, err = translateFEEL(src, schema); err != nil {
			return compileFEEL(x.Source, schema)
		}
	default:
		return nil, fmt.Errorf("unsupported language %q", x.Language)
	}
	env, err := cel.NewEnv(opts...)
	if err != nil {
		return nil, err
	}
	ast, issues := env.Compile(src)
	if issues.Err() != nil {
		return nil, issues.Err()
	}
	if ast.OutputType() != cel.BoolType {
		return nil, fmt.Errorf("condition must return bool")
	}
	p, err := env.Program(ast, cel.CostLimit(10000), cel.InterruptCheckFrequency(50))
	if err != nil {
		return nil, err
	}
	c := program{Program: p, thresholds: integerComparisons(ast.NativeRep().Expr())}
	for k, v := range schema {
		if v == "number" {
			c.decimals = append(c.decimals, k)
		}
	}
	return c, nil
}

func (p program) Evaluate(ctx context.Context, vars map[string]any) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if len(p.decimals) > 0 {
		vars = maps.Clone(vars)
		for _, k := range p.decimals {
			widen(vars, k)
		}
	}
	v, _, err := p.ContextEval(ctx, vars)
	if err != nil {
		return false, err
	}
	b, ok := v.Value().(bool)
	if !ok {
		return false, fmt.Errorf("expected boolean result")
	}
	return b, nil
}

// widen makes the value at a path a double, copying the objects around it.
func widen(vars map[string]any, path string) {
	head, rest, nested := strings.Cut(path, ".")
	if !nested {
		if n, ok := vars[head].(int64); ok {
			vars[head] = float64(n)
		}
		return
	}
	if obj, ok := vars[head].(map[string]any); ok {
		obj = maps.Clone(obj)
		vars[head] = obj
		widen(obj, rest)
	}
}

type feelCondition struct{ *feel.Expr }

func compileFEEL(src string, schema map[string]string) (Condition, error) {
	x, err := feel.Compile(src, schema)
	if err != nil {
		return nil, err
	}
	if t := x.Type(); t != "bool" && t != "any" {
		return nil, fmt.Errorf("FEEL: a condition must be true or false, this is %s", t)
	}
	return feelCondition{x}, nil
}

func (c feelCondition) Evaluate(ctx context.Context, vars map[string]any) (bool, error) {
	v, err := c.Eval(ctx, vars)
	if err != nil {
		return false, err
	}
	b, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("FEEL: the condition is %v, not true or false", v)
	}
	return b, nil
}
