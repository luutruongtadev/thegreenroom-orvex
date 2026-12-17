package expression

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/cel-go/cel"
)

// The supported FEEL subset is deliberately confined to exact integer comparisons.
var comparison = regexp.MustCompile(`^([a-zA-Z_][a-zA-Z_0-9]*)\s*(>=|<=|>|<|=|!=)\s*(-?[0-9]+)$`)

type Compiler struct{}
type program struct{ cel.Program }

func (Compiler) CompileCondition(x Expression, schema map[string]string) (Condition, error) {
	opts := []cel.EnvOption{cel.ParserExpressionSizeLimit(4096)}
	for k, v := range schema {
		if strings.Contains(k, ".") {
			continue
		}
		t := map[string]*cel.Type{"object": cel.MapType(cel.StringType, cel.DynType), "array": cel.ListType(cel.DynType), "int": cel.IntType, "bool": cel.BoolType, "string": cel.StringType}[v]
		if t == nil {
			return nil, fmt.Errorf("unsupported type %s for %s", v, k)
		}
		opts = append(opts, cel.Variable(k, t))
	}
	src := strings.TrimSpace(x.Source)
	switch strings.ToLower(x.Language) {
	case "cel":
	case "feel":
		m := comparison.FindStringSubmatch(strings.TrimSpace(strings.TrimPrefix(src, "=")))
		if m == nil || schema[m[1]] != "int" {
			return nil, fmt.Errorf("unsupported FEEL: expected integer comparison")
		}
		if m[2] == "=" {
			m[2] = "=="
		}
		src = m[1] + " " + m[2] + " " + m[3]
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
	return program{p}, nil
}

func (p program) Evaluate(ctx context.Context, vars map[string]any) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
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
