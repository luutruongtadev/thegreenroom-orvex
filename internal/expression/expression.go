package expression

import "context"

type Expression struct {
	Language, Source string
	Line, Column     int
}

type Provider interface {
	CompileCondition(expr Expression, variableTypes map[string]string) (Condition, error)
}

type Condition interface {
	Evaluate(ctx context.Context, variables map[string]any) (bool, error)
}
