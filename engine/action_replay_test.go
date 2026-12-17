package engine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

// An agent asks the gate for three transfers. A candidate that lowers the
// approval threshold is replayed against what really happened, and a
// production release with changed action rules needs a run that tested them.
func TestActionReplayAndReleaseGate(t *testing.T) {
	t.Setenv("ORVEX_REQUIRE_VERIFY", "1")
	e := testRuntime(t)
	tenant := uuid.NewString()
	author := WithActor(context.Background(), "author")
	reviewer := WithActor(context.Background(), "reviewer")
	types := map[string]string{"limit": "int"}
	// The workflow declares its own variables: no external types.
	dep, err := e.Deploy(author, tenant, Definition{Format: ".yaml", Source: gatedFlow})
	if err != nil {
		t.Fatal(err)
	}
	for n, amount := range []int64{5_000_000, 15_000_000, 15_000_000, 30_000_000} {
		i, err := e.Start(author, tenant, StartRequest{Deployment: dep, BusinessKey: "r" + string(rune('a'+n)), Variables: map[string]any{"limit": int64(20_000_000)}})
		if err != nil {
			t.Fatal(err)
		}
		claims, err := e.Activate(author, tenant, "agent", 1, 0, 30*time.Second)
		if err != nil || len(claims) != 1 {
			t.Fatal(claims, err)
		}
		cmd := Command{Step: claims[0].Step, Revision: claims[0].Revision, Lease: claims[0].Lease}
		if _, err := e.RequestAction(author, tenant, i.ID, cmd, ActionRequest{Key: "k", Tool: "transfer_money", Args: map[string]any{"amount": amount}}); err != nil {
			t.Fatal(err)
		}
	}
	rp, err := e.ProductionActionReplay(author, tenant, ActionReplayQuery{Process: "Gated"})
	if err != nil {
		t.Fatal(err)
	}
	// The two identical 15M calls are one case standing for two.
	if rp.Calls != 4 || len(rp.Suite.ActionCases) != 3 || rp.Suite.ActionCases[0].Count != 2 || rp.Suite.ActionCases[0].ID != "call-1" {
		t.Fatalf("%+v", rp)
	}
	if rp.Suite.ActionCases[0].Was != verify.ActionAllow {
		t.Fatalf("%+v", rp.Suite.ActionCases[0])
	}
	candidate := strings.Replace(gatedFlow, "args.amount > limit", "args.amount > 10000000", 1)
	req := verify.Request{
		Before: verify.Source{Format: ".yaml", Source: gatedFlow},
		After:  verify.Source{Format: ".yaml", Source: candidate},
		Suite:  rp.Suite,
	}
	id, err := e.SaveVerification(author, tenant, "", VerificationInput{Name: "agent rules", Request: req})
	if err != nil {
		t.Fatal(err)
	}
	v, err := e.Verification(author, tenant, id)
	if err != nil || v.Changed != 2 || v.Violations != 0 {
		t.Fatalf("%+v %v", v.VerificationSummary, err)
	}
	// Lowering the threshold is tighter, never looser.
	if !strings.Contains(string(v.Report), `"Direction": "tighter"`) || strings.Contains(string(v.Report), `"ActionLoosened"`) {
		t.Fatal(string(v.Report))
	}
	if _, err := e.ProductionActionReplay(author, tenant, ActionReplayQuery{Process: "Nope"}); err == nil {
		t.Fatal("unknown process replayed")
	}

	// The release gate. v1 ships with an ordinary run; v2 changes the rules.
	v1, err := e.Deploy(author, tenant, Definition{Format: ".yaml", Source: gatedFlow, Types: types})
	if err != nil {
		t.Fatal(err)
	}
	v2, err := e.Deploy(author, tenant, Definition{Format: ".yaml", Source: candidate, Types: types})
	if err != nil {
		t.Fatal(err)
	}
	pub := func(env string, version int64) error {
		rev := int64(0)
		rs, _ := e.Releases(author, tenant, "Gated")
		for _, r := range rs {
			if r.Environment == env {
				rev = max(rev, r.Revision)
			}
		}
		_, err := e.Publish(author, tenant, env, ReleaseRequest{Process: "Gated", Version: version, ExpectedRevision: rev, Reason: "test"})
		return err
	}
	approve := func(before, after string, suite verify.Suite) {
		t.Helper()
		suite.Types = types
		id, err := e.SaveVerification(author, tenant, "", VerificationInput{Name: "gate", Request: verify.Request{
			Before: verify.Source{Format: ".yaml", Source: before}, After: verify.Source{Format: ".yaml", Source: after}, Suite: suite}})
		if err != nil {
			t.Fatal(err)
		}
		yes := true
		if _, err := e.ReviewVerification(reviewer, tenant, id, VerificationReview{Approved: &yes, Reason: "ok"}); err != nil {
			t.Fatal(err)
		}
	}
	lim := map[string]any{"limit": int64(20_000_000)}
	ordinary := verify.Suite{Cases: []verify.Case{{ID: "c", Variables: lim, Mocks: map[string]verify.Mock{"agent": {}}}}}
	for _, env := range []string{"dev", "staging"} {
		if err := pub(env, v1.Version); err != nil {
			t.Fatal(err)
		}
	}
	// First production release: the rules are new, so they need action cases.
	approve(gatedFlow, gatedFlow, ordinary)
	if err := pub("production", v1.Version); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "action cases") {
		t.Fatal("new rules shipped without being tested", err)
	}
	approve(gatedFlow, gatedFlow, verify.Suite{ActionCases: []verify.ActionCase{{ID: "a", Step: "Agent", Tool: "delete_x", Variables: lim, Expect: verify.ActionDeny}}})
	if err := pub("production", v1.Version); err != nil {
		t.Fatal(err)
	}
	for _, env := range []string{"dev", "staging"} {
		if err := pub(env, v2.Version); err != nil {
			t.Fatal(env, err)
		}
	}
	// Changed rules: an ordinary run is not enough, the replay is.
	approve(gatedFlow, candidate, ordinary)
	if err := pub("production", v2.Version); !errors.Is(err, ErrConflict) {
		t.Fatal("changed rules shipped without action cases", err)
	}
	approve(gatedFlow, candidate, rp.Suite)
	if err := pub("production", v2.Version); err != nil {
		t.Fatal(err)
	}
}
