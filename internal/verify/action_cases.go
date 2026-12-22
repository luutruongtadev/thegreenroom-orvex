package verify

import (
	"context"
	"fmt"
	"maps"
	"slices"
)

// ActionCase asks what the action gate decides when an agent working on a
// job step calls a tool, under the Before rules and the After rules.
//
// Hand-written cases assert with Expect. Cases built from production
// record what the gate actually decided in Was, so the report shows every
// recorded call the new rules would treat differently.
type ActionCase struct {
	ID   string
	Step string
	Tool string
	Args map[string]any `json:",omitempty"`
	// Variables are the process variables the rules may read.
	Variables map[string]any `json:",omitempty"`
	Now       int64          `json:",omitempty"`
	// Expect is allow, deny or approve. The case is a violation when the
	// After rules decide otherwise.
	Expect string `json:"expect,omitempty"`
	// Was is the decision recorded in production, in the same words. It
	// replaces the Before rules as the thing After is compared with.
	Was string `json:"was,omitempty"`
	// Count is how many recorded calls this case stands for.
	Count int `json:"count,omitempty"`
}

// ActionResult reports one ActionCase.
type ActionResult struct {
	ID, Step, Tool string
	Args           map[string]any `json:",omitempty"`
	Count          int
	// Before and After are the decisions: allow, deny, approve, or absent
	// when the step does not exist in that version.
	Before, After  Verdict
	BeforeDecision string
	AfterDecision  string
	Expect, Was    string `json:",omitempty"`
	Pass           bool
	Changed        bool
	// Direction is looser when the new rules permit more than the old ones
	// did, and tighter when they permit less. Empty when nothing changed.
	Direction string `json:",omitempty"`
}

const decisionAbsent = "absent"

// strictness orders decisions by how much they permit.
func strictness(d string) int {
	switch d {
	case ActionAllow:
		return 2
	case ActionApprove:
		return 1
	}
	return 0
}

func validDecision(d string) bool {
	return d == "" || d == ActionAllow || d == ActionDeny || d == ActionApprove
}

func (m Program) decideAction(ctx context.Context, c ActionCase, raw map[string]any) (Verdict, string, error) {
	if m.owner(c.Step).nodes[c.Step] == nil {
		return Verdict{Rule: -1, Reason: "step " + c.Step + " does not exist"}, decisionAbsent, nil
	}
	vars, err := Values(raw, m.Types)
	if err != nil {
		return Verdict{}, "", fmt.Errorf("%s: %w", c.ID, err)
	}
	vars["now"] = c.Now
	v, err := m.Action(ctx, c.Step, c.Tool, c.Args, vars)
	return v, v.Decision, err
}

// actionCases runs the suite's action cases against both programs.
func (r *Report) actionCases(ctx context.Context, suite Suite, before, after Program) error {
	seen := map[string]bool{}
	for _, c := range suite.ActionCases {
		if err := ctx.Err(); err != nil {
			return err
		}
		if c.ID == "" || seen[c.ID] {
			return fmt.Errorf("missing or duplicate action case id %q", c.ID)
		}
		seen[c.ID] = true
		if c.Step == "" || c.Tool == "" || !validDecision(c.Expect) || !validDecision(c.Was) {
			return fmt.Errorf("%s: step, tool and an expect or was of allow, deny or approve required", c.ID)
		}
		raw, _ := defaults(suite, Case{Variables: c.Variables})
		res := ActionResult{ID: c.ID, Step: c.Step, Tool: c.Tool, Args: maps.Clone(c.Args), Count: max(c.Count, 1), Expect: c.Expect, Was: c.Was}
		var err error
		if res.Before, res.BeforeDecision, err = before.decideAction(ctx, c, raw); err != nil {
			return fmt.Errorf("%s before: %w", c.ID, err)
		}
		if res.After, res.AfterDecision, err = after.decideAction(ctx, c, raw); err != nil {
			return fmt.Errorf("%s after: %w", c.ID, err)
		}
		was := res.BeforeDecision
		if c.Was != "" {
			was = c.Was
		}
		res.Pass = c.Expect == "" || res.AfterDecision == c.Expect
		// Candidates are part of the decision: a different group approves.
		res.Changed = res.AfterDecision != was ||
			c.Was == "" && !slices.Equal(res.Before.CandidateGroups, res.After.CandidateGroups) ||
			c.Was == "" && !slices.Equal(res.Before.CandidateUsers, res.After.CandidateUsers)
		if res.Changed {
			switch a, b := strictness(res.AfterDecision), strictness(was); {
			case a > b:
				res.Direction = "looser"
			case a < b:
				res.Direction = "tighter"
			default:
				res.Direction = "reassigned"
			}
			r.ActionChanges += res.Count
			if res.Direction == "looser" {
				r.ActionLoosened += res.Count
			}
		}
		if !res.Pass || res.Changed && suite.FailOnActionChange {
			r.Violations++
		}
		r.Actions = append(r.Actions, res)
	}
	r.Changed += r.ActionChanges
	return nil
}
