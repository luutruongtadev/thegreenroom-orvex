package cast

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/expression"
)

// Decisions a rule can make about a tool call.
const (
	Allow   = "allow"
	Deny    = "deny"
	Approve = "approve"
)

// Rule decides about the calls to a tool, as Orvex's action rules do for
// an agent's step: the first rule that matches decides.
type Rule struct {
	// Tool is "connector.tool", or a prefix ending in "*"; "*" alone
	// matches every tool.
	Tool string `json:"tool"`
	// When, a CEL condition over args (the call's arguments), further
	// restricts the rule.
	When string `json:"when,omitempty"`
	// Decision is allow, deny or approve. Approve pauses the run until a
	// person approves or rejects the call.
	Decision string `json:"decision"`
}

type rule struct {
	Rule
	test expression.Condition
}

// Policy is a compiled list of rules.
type Policy struct{ rules []rule }

// CompilePolicy checks rules and compiles their conditions.
func CompilePolicy(rules []Rule) (Policy, error) {
	var p Policy
	for i, r := range rules {
		where := fmt.Sprintf("rules[%d]", i)
		if !validPattern(r.Tool) {
			return p, fmt.Errorf("%s: tool must be connector.tool, or a prefix ending in *", where)
		}
		switch r.Decision {
		case Allow, Deny, Approve:
		default:
			return p, fmt.Errorf("%s: decision must be allow, deny or approve", where)
		}
		c := rule{Rule: r}
		if strings.TrimSpace(r.When) != "" {
			var err error
			c.test, err = (expression.Compiler{}).CompileCondition(expression.Expression{Language: "cel", Source: r.When}, map[string]string{"args": "object"})
			if err != nil {
				return p, fmt.Errorf("%s: when: %w", where, err)
			}
		}
		p.rules = append(p.rules, c)
	}
	return p, nil
}

// validPattern checks a tool pattern: "connector.tool", or a prefix
// ending in "*".
func validPattern(pattern string) bool {
	return pattern != "" && !strings.Contains(strings.TrimSuffix(pattern, "*"), "*")
}

// matchTool says whether path ("connector.tool") matches pattern.
func matchTool(pattern, path string) bool {
	if prefix, wild := strings.CutSuffix(pattern, "*"); wild {
		return strings.HasPrefix(path, prefix)
	}
	return pattern == path
}

// Decide says what happens to a call of path ("connector.tool") with args,
// a JSON object, and why. Without a matching rule a tool the server marks
// destructive needs approval and any other tool is allowed. A condition
// that cannot be evaluated denies: the gate fails closed.
func (p Policy) Decide(ctx context.Context, path, args string, destructive bool) (string, string) {
	var env map[string]any
	for i, r := range p.rules {
		if !matchTool(r.Tool, path) {
			continue
		}
		reason := fmt.Sprintf("rule %d (%s)", i, r.Tool)
		if r.test != nil {
			if env == nil {
				a, err := decodeArgs(args)
				if err != nil {
					return Deny, fmt.Sprintf("%s: %v", reason, err)
				}
				env = map[string]any{"args": a}
			}
			hit, err := r.test.Evaluate(ctx, env)
			if err != nil {
				return Deny, fmt.Sprintf("%s could not be evaluated: %v", reason, err)
			}
			if !hit {
				continue
			}
			reason += " when " + strings.TrimSpace(r.When)
		}
		return r.Decision, reason
	}
	if destructive {
		return Approve, "the server marks " + path + " as changing data (destructiveHint)"
	}
	return Allow, ""
}

// decodeArgs reads call arguments for CEL: whole numbers as int, other
// numbers as double.
func decodeArgs(args string) (map[string]any, error) {
	d := json.NewDecoder(bytes.NewReader([]byte(args)))
	d.UseNumber()
	var v map[string]any
	if err := d.Decode(&v); err != nil {
		return nil, fmt.Errorf("arguments are not a JSON object: %w", err)
	}
	return numbers(v).(map[string]any), nil
}

func numbers(v any) any {
	switch x := v.(type) {
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n
		}
		f, _ := x.Float64()
		return f
	case map[string]any:
		for k, e := range x {
			x[k] = numbers(e)
		}
	case []any:
		for k, e := range x {
			x[k] = numbers(e)
		}
	}
	return v
}

// destructive reports a tool's destructiveHint. MCP's default for a tool
// that is not read-only is destructive, but most servers leave hints out;
// Castwork asks only when the server says so.
func destructive(t Tool) bool {
	b, _ := t.Annotations["destructiveHint"].(bool)
	return b
}
