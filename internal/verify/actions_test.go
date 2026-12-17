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

func TestBudgetDeclaration(t *testing.T) {
	flow := func(budget string) string {
		return strings.Replace(gated, "      actions:", "      budget: "+budget+"\n      actions:", 1)
	}
	p, err := Compile(Source{Format: ".yaml", Source: flow("{cost: 2.5, tokens: 100000, toolCalls: 50, seconds: 600}")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	b := p.Budget("Agent")
	if b == nil || b.CostMicros != 2_500_000 || b.Tokens != 100000 || b.ToolCalls != 50 || b.Seconds != 600 {
		t.Fatalf("%+v", b)
	}
	if p.Budget("Done") != nil || p.Budget("Missing") != nil {
		t.Fatal("budget on a step without one")
	}
	for _, bad := range []string{"{}", "{cost: 0}", "{cost: -1}", "{tokens: 1.5}", "{toolCalls: many}", "{retries: 3}", "{seconds: -5}", "7"} {
		if _, err := Compile(Source{Format: ".yaml", Source: flow(bad)}, nil); err == nil {
			t.Errorf("accepted budget %s", bad)
		}
	}
	// Only jobs have budgets.
	end := strings.Replace(gated, "    Done: {type: end}", "    Done: {type: end, budget: {tokens: 1}}", 1)
	if _, err := Compile(Source{Format: ".yaml", Source: end}, nil); err == nil {
		t.Error("budget on an end event accepted")
	}
	bpmn := `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:zeebe="http://camunda.org/schema/zeebe/1.0">
 <process id="p"><startEvent id="s"/><serviceTask id="agent"><extensionElements><zeebe:taskDefinition type="agent"/>
 <zeebe:properties><zeebe:property name="orvex.budget" value='{"costMicros":1500000,"toolCalls":9}'/></zeebe:properties></extensionElements></serviceTask><endEvent id="e"/>
 <sequenceFlow id="a" sourceRef="s" targetRef="agent"/><sequenceFlow id="b" sourceRef="agent" targetRef="e"/></process></definitions>`
	p, err = Compile(Source{Format: ".bpmn", Source: bpmn}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b := p.Budget("agent"); b == nil || b.CostMicros != 1_500_000 || b.ToolCalls != 9 {
		t.Fatalf("%+v", b)
	}
}
