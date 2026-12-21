package verify

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/bpmn"
)

type Assertion struct {
	Elements []string `json:"elements,omitempty"`
	Expr     string   `json:"expr"`
	Pass     bool     `json:"pass"`
	Actual   string   `json:"actual"`
	Version  string   `json:"version"`
}

func evaluateAssertions(ctx context.Context, r *Result, b, a Program, c Case) error {
	for _, side := range []struct {
		name  string
		m     Program
		t     *Trace
		tests []string
	}{{"before", b, &r.Before, c.AssertBefore}, {"after", a, &r.After, c.Assert}} {
		if len(side.tests) == 0 {
			continue
		}
		x := observations{side.m, side.t, c.Now}
		env, err := x.environment()
		if err != nil {
			return err
		}
		for _, expr := range side.tests {
			item, err := x.eval(ctx, env, expr)
			if err != nil {
				return fmt.Errorf("%s assert %q: %w", side.name, expr, err)
			}
			item.Version = side.name
			r.Asserts = append(r.Asserts, item)
			if !item.Pass {
				r.After.Missing = append(r.After.Missing, side.name+" assert "+expr+" ("+item.Actual+")")
			}
		}
	}
	return nil
}

type observations struct {
	m     Program
	t     *Trace
	start int64
}

var functions = map[string]int{
	"isNodeExecuted": 1, "isNodeSkipped": 1, "isNodeNotReached": 1, "nodeExecCount": 1, "isFlowTaken": 1, "pathContains": 1, "executedBefore": 2, "endedAt": 1, "isCompleted": 0, "isWaitingAt": 1, "varAt": 2, "input": 1, "output": 1, "decisionResult": 1, "decisionRule": 1, "tokenLiveTime": 1, "elapsed": 2, "totalDuration": 0, "timerFired": 1, "messageCorrelated": 1, "errorCaught": 1,
}

func (x observations) environment() (*cel.Env, error) {
	opts := []cel.EnvOption{cel.ParserExpressionSizeLimit(4096), cel.Variable("global", cel.MapType(cel.StringType, cel.DynType))}
	for name, n := range functions {
		args := make([]*cel.Type, n)
		for i := range args {
			args[i] = cel.StringType
		}
		if name == "pathContains" {
			args[0] = cel.ListType(cel.StringType)
		}
		opts = append(opts, cel.Function(name, cel.Overload("verify_"+name, args, cel.DynType, cel.FunctionBinding(func(v ...ref.Val) ref.Val { return x.call(name, v) }))))
	}
	return cel.NewEnv(opts...)
}
func (x observations) decision(id string) string {
	if n := x.m.nodes[id]; n != nil && n.Kind == "businessRuleTask" {
		return id
	}
	for i := len(x.t.Path) - 1; i >= 0; i-- {
		s := x.m.nodes[x.t.Path[i]]
		if s.Decision == id && id != "" {
			return s.ID
		}
	}
	for _, s := range x.m.plan.Steps {
		if s.Decision == id && id != "" {
			return s.ID
		}
	}
	return ""
}
func (x observations) validate(e ast.Expr, out *Assertion) error {
	if e.Kind() != ast.CallKind {
		return nil
	}
	call := e.AsCall()
	name, args := call.FunctionName(), call.Args()
	if name == "duration" && len(args) == 1 && args[0].Kind() == ast.LiteralKind {
		if s, ok := args[0].AsLiteral().Value().(string); ok && strings.HasPrefix(s, "P") {
			sec, _, err := bpmn.Timer(s, false)
			if err != nil && s != "PT0S" {
				return err
			}
			args[0].SetKindCase(ast.NewExprFactory().NewLiteral(args[0].ID(), types.String(fmt.Sprintf("%ds", sec))))
		}
	}
	if _, ok := functions[name]; !ok {
		return nil
	}
	if name == "pathContains" {
		if len(args) != 1 || args[0].Kind() != ast.ListKind {
			return fmt.Errorf("expected list of node IDs")
		}
		args = args[0].AsList().Elements()
	}
	for i, a := range args {
		if name == "varAt" && i > 0 {
			continue
		}
		if a.Kind() != ast.LiteralKind {
			return fmt.Errorf("%s requires literal IDs", name)
		}
		id, ok := a.AsLiteral().Value().(string)
		if !ok {
			return fmt.Errorf("expected string ID")
		}
		switch name {
		case "isFlowTaken":
			found := false
			for _, rs := range x.m.routes {
				for _, r := range rs {
					if r.ID == id {
						found = true
					}
				}
			}
			if !found {
				return fmt.Errorf("unknown flow %q", id)
			}
		case "decisionResult", "decisionRule":
			if x.decision(id) == "" {
				return fmt.Errorf("unknown decision %q", id)
			}
			id = x.decision(id)
		default:
			if x.m.nodes[id] == nil && x.m.scopeMap[id].ID == "" {
				return fmt.Errorf("unknown node %q", id)
			}
		}
		out.Elements = append(out.Elements, id)
	}
	return nil
}
func (x observations) eval(ctx context.Context, env *cel.Env, src string) (Assertion, error) {
	out := Assertion{Expr: src}
	tree, issues := env.Parse(src)
	if issues.Err() != nil {
		return out, issues.Err()
	}
	var err error
	ast.PostOrderVisit(tree.NativeRep().Expr(), ast.NewExprVisitor(func(e ast.Expr) {
		if err == nil {
			err = x.validate(e, &out)
		}
	}))
	if err != nil {
		return out, err
	}
	checked, issues := env.Check(tree)
	if issues.Err() != nil {
		return out, issues.Err()
	}
	if checked.OutputType() != cel.BoolType && checked.OutputType() != cel.DynType {
		return out, fmt.Errorf("assert must return bool")
	}
	prog, err := env.Program(checked, cel.CostLimit(10000), cel.EvalOptions(cel.OptTrackState))
	if err != nil {
		return out, err
	}
	value, details, err := prog.ContextEval(ctx, map[string]any{"global": x.t.Variables})
	if err != nil {
		out.Actual = err.Error()
		return out, nil
	}
	out.Pass = value == types.True
	out.Actual = fmt.Sprint(value)
	if !out.Pass && details != nil {
		root := checked.NativeRep().Expr()
		if root.Kind() == ast.CallKind {
			for _, arg := range root.AsCall().Args() {
				if arg.Kind() != ast.LiteralKind {
					if actual, ok := details.State().Value(arg.ID()); ok {
						out.Actual += fmt.Sprintf(" · %v", actual)
					}
				}
			}
		}
	}
	return out, nil
}
func (x observations) call(name string, args []ref.Val) ref.Val {
	t := x.t
	if name == "pathContains" {
		i := 0
		iter := args[0].(traits.Lister).Iterator()
		for iter.HasNext() == types.True {
			next := iter.Next().Value().(string)
			k := slices.Index(t.Path[i:], next)
			if k < 0 {
				return types.False
			}
			i += k + 1
		}
		return types.True
	}
	var a, b string
	if len(args) > 0 {
		a = args[0].Value().(string)
	}
	if len(args) > 1 {
		b = args[1].Value().(string)
	}
	val := types.DefaultTypeAdapter.NativeToValue
	dur := func(start, end int64) ref.Val {
		d := end - start
		if d > 9223372036 || d < -9223372036 {
			return types.NewErr("duration overflow")
		}
		return types.Duration{Duration: time.Duration(d) * time.Second}
	}
	completed := t.Incident == "" && len(t.Waiting) == 0 && slices.ContainsFunc(t.Path, func(id string) bool { return x.m.nodes[id].Kind == "endEvent" })
	switch name {
	case "isNodeExecuted":
		return types.Bool(t.States[a] == "executed")
	case "isNodeSkipped":
		return types.Bool(t.States[a] == "skipped")
	case "isNodeNotReached":
		return types.Bool(t.States[a] == "notReached")
	case "isFlowTaken":
		return types.Bool(slices.Contains(t.Flows, a))
	case "isCompleted":
		return types.Bool(completed)
	case "isWaitingAt":
		return types.Bool(slices.Contains(t.Waiting, x.m.entry(a)))
	case "endedAt":
		return types.Bool(completed && x.m.nodes[a] != nil && x.m.nodes[a].Kind == "endEvent" && slices.Contains(t.Path, a))
	case "totalDuration":
		return dur(x.start, t.Now)
	case "nodeExecCount":
		if s := x.m.nodes[a]; s != nil && s.MultiInstance != nil {
			n := 0
			for _, e := range t.Executions {
				if e.Step == a {
					n++
				}
			}
			return types.Int(n)
		}
		n := 0
		for _, id := range t.Path {
			if id == x.m.entry(a) {
				n++
			}
		}
		return types.Int(n)
	case "timerFired", "messageCorrelated", "errorCaught":
		s := x.m.nodes[a]
		if s == nil {
			return types.False
		}
		fired := slices.ContainsFunc(t.Executions, func(e Execution) bool { return e.Step == a && !e.Interrupted })
		return types.Bool(fired && ((name == "timerFired" && (s.Kind == "timer" || s.Kind == "boundaryTimer")) || (name == "messageCorrelated" && (s.Kind == "message" || s.Kind == "boundaryMessage")) || (name == "errorCaught" && s.Kind == "boundaryError")))
	case "input":
		if v, ok := t.Inputs[a]; ok {
			return val(v)
		}
	case "output":
		if v, ok := t.Outputs[a]; ok {
			return val(v)
		}
	case "varAt":
		if v, ok := lookup(t.Snapshots[a], b); ok {
			return val(v)
		}
	case "decisionResult", "decisionRule":
		id := x.decision(a)
		s := x.m.nodes[id]
		if name == "decisionResult" {
			if s.ResultVariable != "" {
				if v, ok := lookup(t.Snapshots[id], s.ResultVariable); ok {
					return val(v)
				}
			} else if v, ok := t.Outputs[id]; ok {
				return val(v)
			}
		} else {
			for i := len(t.Decisions) - 1; i >= 0; i-- {
				for j, r := range x.m.rules[id] {
					if t.Decisions[i] == r.ID {
						return types.String(ruleName(s, j))
					}
				}
			}
		}
	case "executedBefore", "elapsed", "tokenLiveTime":
		var first *Execution
		left, right := x.m.paths[a], x.m.paths[b]
		n := min(len(left), len(right))
		for i, e := range t.Executions {
			if name == "elapsed" && a == b && e.Step == a {
				return dur(e.Started, e.Finished)
			}
			if name == "tokenLiveTime" && e.Step == a {
				return dur(e.Started, e.Finished)
			}
			if e.Step == b && first != nil {
				if name == "elapsed" {
					return dur(first.Started, e.Finished)
				}
				if !first.Interrupted && first.Finished <= e.Started && slices.Equal(left[:n], right[:n]) {
					return types.True
				}
			}
			if e.Step == a && (first == nil || first.Interrupted) {
				first = &t.Executions[i]
			}
		}
		if name == "executedBefore" {
			return types.False
		}
	}
	return types.NewErr("%s: no observation for %s", name, a)
}
