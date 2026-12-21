package verify

import (
	"context"
	"strings"
	"testing"
)

func TestActionCases(t *testing.T) {
	ctx := context.Background()
	before := Source{Format: ".yaml", Source: gated}
	after := Source{Format: ".yaml", Source: strings.Replace(gated, "args.amount > limit", "args.amount > 10000000", 1)}
	lim := map[string]any{"limit": int64(20_000_000)}
	suite := Suite{ActionCases: []ActionCase{
		{ID: "small", Step: "Agent", Tool: "transfer_money", Args: map[string]any{"amount": int64(5_000_000)}, Variables: lim, Expect: ActionAllow},
		{ID: "middle", Step: "Agent", Tool: "transfer_money", Args: map[string]any{"amount": int64(15_000_000)}, Variables: lim, Expect: ActionAllow},
		{ID: "delete", Step: "Agent", Tool: "delete_invoice", Variables: lim, Expect: ActionDeny},
		// Production let this through; the new rules would ask for approval.
		{ID: "seen", Step: "Agent", Tool: "transfer_money", Args: map[string]any{"amount": int64(15_000_000)}, Variables: lim, Was: ActionAllow, Count: 132},
	}}
	r, err := Compare(ctx, Request{before, after, suite})
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]ActionResult{}
	for _, a := range r.Actions {
		by[a.ID] = a
	}
	// Only the "middle" case violates its expectation: before it was allowed,
	// and the new threshold makes it wait for approval.
	if r.Status != Fail || r.Violations != 1 || by["middle"].Pass || !by["small"].Pass || !by["delete"].Pass {
		t.Fatalf("%+v", r)
	}
	if !by["middle"].Changed || by["middle"].Direction != "tighter" || by["middle"].AfterDecision != ActionApprove {
		t.Fatalf("%+v", by["middle"])
	}
	if by["small"].Changed || by["delete"].Changed {
		t.Fatal("unchanged cases reported as changed")
	}
	if r.ActionChanges != 1+132 || r.Changed != r.ActionChanges || r.ActionLoosened != 0 || by["seen"].Count != 132 {
		t.Fatalf("%d %d %d", r.ActionChanges, r.Changed, r.ActionLoosened)
	}
	if got := by["middle"].After.CandidateGroups; len(got) != 1 || got[0] != "accounting" {
		t.Fatal(got)
	}
	// Action cases run next to ordinary cases.
	mixed := suite
	mixed.Variables = map[string]Declaration{"limit": {Type: "int", Default: int64(20_000_000)}}
	mixed.Cases = []Case{{ID: "run", Mocks: map[string]Mock{"agent": {}}}}
	if r, err = Compare(ctx, Request{before, after, mixed}); err != nil || len(r.Cases) != 1 || len(r.Actions) != 4 || r.Violations != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	// Loosening is flagged: what was blocked now goes through.
	loose := strings.Replace(gated, "delete_*, decision: deny", "delete_*, decision: allow", 1)
	r, err = Compare(ctx, Request{before, Source{Format: ".yaml", Source: loose}, Suite{ActionCases: []ActionCase{
		{ID: "del", Step: "Agent", Tool: "delete_invoice", Variables: lim},
	}}})
	if err != nil || r.ActionLoosened != 1 || r.Actions[0].Direction != "looser" || r.Status != Pass {
		t.Fatalf("%+v %v", r, err)
	}
	// A suite may demand that no decision changes.
	r, _ = Compare(ctx, Request{before, Source{Format: ".yaml", Source: loose}, Suite{FailOnActionChange: true, ActionCases: []ActionCase{
		{ID: "del", Step: "Agent", Tool: "delete_invoice", Variables: lim},
	}}})
	if r.Status != Fail {
		t.Fatalf("%+v", r)
	}
	// A step that exists only after is reported as absent before.
	moved := strings.ReplaceAll(gated, "Agent", "Bot")
	r, err = Compare(ctx, Request{before, Source{Format: ".yaml", Source: moved}, Suite{ActionCases: []ActionCase{
		{ID: "x", Step: "Bot", Tool: "delete_invoice", Variables: lim},
	}}})
	if err != nil || r.Actions[0].BeforeDecision != decisionAbsent || r.Actions[0].AfterDecision != ActionDeny {
		t.Fatalf("%+v %v", r, err)
	}
	for _, bad := range []ActionCase{
		{ID: "a", Step: "Agent", Tool: "x", Expect: "maybe"},
		{ID: "", Step: "Agent", Tool: "x"},
		{ID: "a", Tool: "x"},
		{ID: "a", Step: "Agent", Tool: "x", Variables: map[string]any{"nope": int64(1)}},
	} {
		if _, err := Compare(ctx, Request{before, before, Suite{ActionCases: []ActionCase{bad}}}); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	// Duplicate ids.
	if _, err := Compare(ctx, Request{before, before, Suite{ActionCases: []ActionCase{
		{ID: "a", Step: "Agent", Tool: "x"}, {ID: "a", Step: "Agent", Tool: "y"}}}}); err == nil {
		t.Error("duplicate id accepted")
	}
}
