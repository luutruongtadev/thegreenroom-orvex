package verify

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/expression"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
)

// Decisions an action rule can make.
const (
	ActionAllow   = "allow"
	ActionDeny    = "deny"
	ActionApprove = "approve"
)

type actionRule struct {
	ir.ActionRule
	test expression.Condition
}

// Verdict is the outcome of the action rules of a step for one request.
type Verdict struct {
	// Rule is the index of the deciding rule, or -1 when none matched.
	Rule            int
	Decision        string
	CandidateGroups []string `json:",omitempty"`
	CandidateUsers  []string `json:",omitempty"`
	Reason          string
}

// compileActions checks the action rules of a job and compiles their
// conditions. Conditions see the process variables and args, an object.
func (m *Program) compileActions(s *ir.Step, types map[string]string) error {
	if len(s.Actions) == 0 {
		return nil
	}
	if s.Kind != "serviceTask" {
		return fmt.Errorf("%s: actions require a job", s.ID)
	}
	if _, clash := types["args"]; clash {
		return fmt.Errorf("%s: a variable named args hides the action arguments", s.ID)
	}
	schema := map[string]string{"args": "object"}
	for k, v := range types {
		schema[k] = v
	}
	if m.actions == nil {
		m.actions = map[string][]actionRule{}
	}
	for i, a := range s.Actions {
		where := fmt.Sprintf("%s.actions[%d]", s.ID, i)
		if a.Tool == "" || strings.Contains(strings.TrimSuffix(a.Tool, "*"), "*") {
			return fmt.Errorf("%s: tool must be a name, or a prefix ending in *", where)
		}
		switch a.Decision {
		case ActionAllow, ActionDeny:
			if len(a.CandidateGroups)+len(a.CandidateUsers) > 0 {
				return fmt.Errorf("%s: only approve takes candidates", where)
			}
		case ActionApprove:
			if len(a.CandidateGroups)+len(a.CandidateUsers) == 0 {
				return fmt.Errorf("%s: approve needs candidateGroups or candidateUsers", where)
			}
		default:
			return fmt.Errorf("%s: decision must be allow, deny or approve", where)
		}
		for k, t := range a.Args {
			if k == "" || strings.Contains(k, ".") || !Type(t) {
				return fmt.Errorf("%s: invalid argument declaration %s", where, k)
			}
		}
		r := actionRule{ActionRule: a}
		if x := a.When; x != nil {
			var err error
			if r.test, err = (expression.Compiler{}).CompileCondition(*x, schema); err != nil {
				return fmt.Errorf("%s at %d:%d (%s): %w", where, x.Line, x.Column, x.Language, err)
			}
		}
		m.actions[s.ID] = append(m.actions[s.ID], r)
	}
	return nil
}

func (r actionRule) matches(tool string) bool {
	if prefix, wild := strings.CutSuffix(r.Tool, "*"); wild {
		return strings.HasPrefix(tool, prefix)
	}
	return r.Tool == tool
}

// Action decides whether an agent working on step may call tool with args.
// vars are the instance variables. The first matching rule decides. A
// rule whose declared arguments are missing or of another type, or whose
// condition fails to evaluate, denies: the gate fails closed.
func (m Program) Action(ctx context.Context, step, tool string, args, vars map[string]any) (Verdict, error) {
	m = m.owner(step)
	rules := m.actions[step]
	if m.nodes[step] == nil {
		return Verdict{}, fmt.Errorf("unknown step %s", step)
	}
	if len(rules) == 0 {
		return Verdict{Rule: -1, Decision: ActionDeny, Reason: "step " + step + " declares no actions"}, nil
	}
	normalized := map[string]any{}
	for k, v := range args {
		n, err := Normalize(v)
		if err != nil {
			return Verdict{Rule: -1, Decision: ActionDeny, Reason: fmt.Sprintf("args.%s: %v", k, err)}, nil
		}
		normalized[k] = n
	}
	env := map[string]any{}
	for k, v := range vars {
		env[k] = v
	}
	env["args"] = normalized
	for i, r := range rules {
		if !r.matches(tool) {
			continue
		}
		deny := func(reason string) (Verdict, error) {
			return Verdict{Rule: i, Decision: ActionDeny, Reason: reason}, nil
		}
		for k, t := range r.Args {
			v, ok := normalized[k]
			if !ok || !matches(v, t) {
				return deny(fmt.Sprintf("rule %d needs args.%s of type %s", i, k, t))
			}
		}
		if r.test != nil {
			hit, err := r.test.Evaluate(ctx, env)
			if err != nil {
				if ctx.Err() != nil {
					return Verdict{}, ctx.Err()
				}
				return deny(fmt.Sprintf("rule %d could not be evaluated: %v", i, err))
			}
			if !hit {
				continue
			}
		}
		reason := fmt.Sprintf("rule %d (%s)", i, r.Tool)
		if r.When != nil {
			reason += " when " + strings.TrimSpace(r.When.Source)
		}
		return Verdict{Rule: i, Decision: r.Decision, CandidateGroups: r.CandidateGroups, CandidateUsers: r.CandidateUsers, Reason: reason}, nil
	}
	return Verdict{Rule: -1, Decision: ActionDeny, Reason: "no rule matches " + tool}, nil
}

// ActionRules returns the action rules of every job as canonical JSON, so
// two versions can be compared for a change in what agents may do.
func (m Program) ActionRules() string {
	out := map[string][]ir.ActionRule{}
	for _, m := range m.All() {
		for step, rules := range m.actions {
			for _, r := range rules {
				out[step] = append(out[step], r.ActionRule)
			}
		}
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// checkBudget validates the budget of a step.
func checkBudget(s *ir.Step) error {
	b := s.Budget
	if b == nil {
		return nil
	}
	if s.Kind != "serviceTask" {
		return fmt.Errorf("%s: a budget requires a job", s.ID)
	}
	if b.Tokens < 0 || b.CostMicros < 0 || b.ToolCalls < 0 || b.Seconds < 0 || *b == (ir.Budget{}) {
		return fmt.Errorf("%s: budget needs at least one positive limit and no negative one", s.ID)
	}
	return nil
}

// Budget returns the budget of a job step, nil when it has none.
func (m Program) Budget(step string) *ir.Budget {
	if s := m.owner(step).nodes[step]; s != nil {
		return s.Budget
	}
	return nil
}
