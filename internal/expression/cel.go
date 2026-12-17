package expression

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/cel-go/cel"
)

type Compiler struct{}
type program struct {
	cel.Program
	thresholds []Threshold
}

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
		var err error
		src, err = translateFEEL(src, schema)
		if err != nil {
			return nil, err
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
	return program{p, integerComparisons(ast.NativeRep().Expr())}, nil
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
