package engine

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
)

const tiers = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Tiers}
spec:
  variables: {amount: int, vip: bool, tier: string, limit: int}
  start: Tier
  steps:
    Tier:
      type: decision
      results: {tier: string, limit: int}
      rules:
        - {when: "vip", then: {tier: gold, limit: 50}}
        - {when: "amount > 1000", then: {tier: silver, limit: 10}}
        - {then: {tier: basic, limit: 1}}
      next: Route
    Route:
      type: choice
      routes:
        - {when: "limit >= 10", next: Merge}
        - {next: Review}
    Review: {type: human, next: Merge}
    Merge: {type: choice, next: Done}
    Done: {type: end}
`

func TestDecisionTable(t *testing.T) {
	db := os.Getenv("ORVEX_TEST_DB")
	if db == "" {
		t.Skip("ORVEX_TEST_DB required")
	}
	ctx := context.Background()
	tenant := uuid.NewString()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	e, err := Open(ctx, db)
	check(err)
	defer e.Close()
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: tiers})
	check(err)
	for key, c := range map[string]struct {
		vars   map[string]any
		tier   string
		limit  int64
		rule   string
		status string
	}{
		"vip":   {map[string]any{"amount": int64(5), "vip": true}, "gold", 50, "Tier.rules[0]", "completed"},
		"big":   {map[string]any{"amount": int64(5000), "vip": false}, "silver", 10, "Tier.rules[1]", "completed"},
		"small": {map[string]any{"amount": int64(5), "vip": false}, "basic", 1, "Tier.rules[2]", "human"},
	} {
		i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: key, Variables: c.vars})
		check(err)
		if i.Variables["tier"] != c.tier || i.Variables["limit"] != c.limit || i.Decisions[0] != c.rule || i.Status != c.status {
			t.Fatal(key, i.Variables, i.Decisions, i.Status)
		}
		if _, err := e.Replay(ctx, tenant, i.ID); err != nil {
			t.Fatal(key, err)
		}
	}
	for _, bad := range []struct{ from, to string }{
		{"{then: {tier: basic, limit: 1}}", "{when: \"true\", then: {tier: basic, limit: 1}}"},
		{"{then: {tier: basic, limit: 1}}", "{then: {tier: basic}}"},
		{"{then: {tier: basic, limit: 1}}", "{then: {tier: basic, limit: one}}"},
		{"when: \"vip\"", "when: \"missing\""},
		{"results: {tier: string, limit: int}", "results: {tier: string, limit: int, extra: int}"},
	} {
		src := tiersReplace(bad.from, bad.to)
		if _, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: src}); err == nil {
			t.Fatal("deployed", bad.to)
		}
	}
}

func tiersReplace(from, to string) string { return strings.Replace(tiers, from, to, 1) }
