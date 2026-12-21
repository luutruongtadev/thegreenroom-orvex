package expression

import (
	"github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/operators"
)

type Threshold struct {
	Variable string
	Value    int64
}

func Thresholds(c Condition) []Threshold {
	p, _ := c.(program)
	return p.thresholds
}

// Inspect the checked expression, including translated FEEL. Only direct
// comparisons have a known input boundary. Avoid guessing for arithmetic,
// functions, nested fields and identifiers bound by comprehensions.
func integerComparisons(e ast.Expr) []Threshold {
	if e.Kind() != ast.CallKind {
		return nil
	}
	call := e.AsCall()
	args := call.Args()
	switch call.FunctionName() {
	case operators.LogicalAnd, operators.LogicalOr, operators.LogicalNot:
		var result []Threshold
		for _, arg := range args {
			result = append(result, integerComparisons(arg)...)
		}
		return result
	case operators.Equals, operators.NotEquals, operators.Greater, operators.GreaterEquals, operators.Less, operators.LessEquals:
		if len(args) != 2 {
			return nil
		}
		left, right := args[0], args[1]
		if left.Kind() == ast.LiteralKind {
			left, right = right, left
		}
		if left.Kind() == ast.IdentKind && right.Kind() == ast.LiteralKind {
			if n, ok := right.AsLiteral().Value().(int64); ok {
				return []Threshold{{Variable: left.AsIdent(), Value: n}}
			}
		}
	}
	return nil
}
