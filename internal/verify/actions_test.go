package verify

import (
	"context"
	"strings"
	"testing"
)

const gated = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Gated}
spec:
  variables: {limit: int}
  start: Agent
  steps:
    Agent:
      type: job
      worker: agent
      actions:
        - {tool: delete_*, decision: deny}
        - tool: transfer_money
          args: {amount: int}
          when: "args.amount > limit"
          decision: approve
          candidateGroups: [accounting]
        - {tool: transfer_money, args: {amount: int}, decision: allow}
        - {tool: "lookup_*", decision: allow}
      next: Done
    Done: {type: end}`

func TestActionRules(t *testing.T) {
	p, err := Compile(Source{Format: ".yaml", Source: gated}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	vars := map[string]any{"limit": int64(20_000_000)}
	for _, c := range []struct {
		tool     string
		args     map[string]any
		decision string
		rule     int
	}{
		{"delete_invoice", nil, ActionDeny, 0},
		{"transfer_money", map[string]any{"amount": int64(25_000_000)}, ActionApprove, 1},
		{"transfer_money", map[string]any{"amount": int64(5_000_000)}, ActionAllow, 2},
		{"transfer_money", map[string]any{"amount": 1.5}, ActionDeny, -1},
		// A string amount fails closed instead of skipping the approval rule.
		{"transfer_money", map[string]any{"amount": "25000000"}, ActionDeny, 1},
		{"transfer_money", nil, ActionDeny, 1},
		{"lookup_po", nil, ActionAllow, 3},
		{"send_email", nil, ActionDeny, -1},
	} {
		v, err := p.Action(ctx, "Agent", c.tool, c.args, vars)
		if err != nil || v.Decision != c.decision || v.Rule != c.rule {
			t.Errorf("%s %v: got %+v %v, want %s by rule %d", c.tool, c.args, v, err, c.decision, c.rule)
		}
	}
	if v, _ := p.Action(ctx, "Agent", "transfer_money", map[string]any{"amount": int64(25_000_000)}, vars); v.CandidateGroups[0] != "accounting" {
		t.Fatal(v)
	}
	if _, err := p.Action(ctx, "Missing", "x", nil, vars); err == nil {
		t.Fatal("unknown step accepted")
	}
	for _, bad := range []string{
		strings.Replace(gated, "decision: approve\n", "decision: maybe\n", 1),
		strings.Replace(gated, "candidateGroups: [accounting]", "", 1),
		strings.Replace(gated, `"args.amount > limit"`, `"args.amount +"`, 1),
		strings.Replace(gated, "delete_*", "de*lete", 1),
	} {
		if _, err := Compile(Source{Format: ".yaml", Source: bad}, nil); err == nil {
			t.Errorf("accepted invalid rules:\n%s", bad)
		}
	}
}
