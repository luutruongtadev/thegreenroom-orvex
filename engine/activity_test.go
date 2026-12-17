package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

const agentFlow = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Agent}
spec:
  start: Read
  steps:
    Read: {type: job, worker: agent, next: Done}
    Done: {type: end}`

func TestAgentActivity(t *testing.T) {
	e := testRuntime(t)
	ctx := context.Background()
	tenant := uuid.NewString()
	dep, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: agentFlow})
	if err != nil {
		t.Fatal(err)
	}
	i, err := e.Start(ctx, tenant, StartRequest{Deployment: dep, BusinessKey: "a"})
	if err != nil {
		t.Fatal(err)
	}
	claims, err := e.Activate(ctx, tenant, "agent", 1, 0, 30*time.Second)
	if err != nil || len(claims) != 1 {
		t.Fatal(claims, err)
	}
	j := claims[0]
	cmd := Command{Step: j.Step, Revision: j.Revision, Lease: j.Lease}
	now := time.Now().UTC().Truncate(time.Millisecond)
	done := now.Add(time.Second)
	report := func(c Command, acts ...Activity) error {
		_, err := e.ReportActivity(ctx, tenant, i.ID, c, acts)
		return err
	}
	agent := Activity{ID: "a1", Kind: "subagent", Name: "tax check", Status: "running", Started: now}
	tool := Activity{ID: "a2", Parent: "a1", Kind: "tool", Name: "lookup_tax_id", Status: "running", Started: now,
		Attributes: map[string]any{"id": "0312"}, Input: map[string]any{"q": "0312"}}
	if err := report(cmd, agent, tool); err != nil {
		t.Fatal(err)
	}
	// Only the holder of the current lease may write.
	if err := report(Command{Step: j.Step, Revision: j.Revision, Lease: "stale"}, agent); !errors.Is(err, ErrConflict) {
		t.Fatal("stale lease accepted", err)
	}
	if err := report(cmd, Activity{ID: "a3", Parent: "missing", Kind: "tool", Name: "x", Status: "running", Started: now}); err == nil {
		t.Fatal("unknown parent accepted")
	}
	if err := report(cmd, Activity{ID: "a4", Kind: "shell", Name: "x", Status: "running", Started: now}); err == nil {
		t.Fatal("unknown kind accepted")
	}
	if err := report(cmd, Activity{ID: "a5", Kind: "tool", Name: "x", Status: "ok", Started: now}); err == nil {
		t.Fatal("finished activity without finish time accepted")
	}
	all, err := e.Activities(ctx, tenant, i.ID, 0)
	if err != nil || len(all) != 2 || all[1].Parent != "a1" || all[1].Input != nil || all[1].Attributes["id"] != "0312" {
		t.Fatalf("content must be dropped without capture: %+v %v", all, err)
	}
	seen := all[1].Seq
	// Finishing updates the row in place and moves it past the last seq.
	tool.Status, tool.Finished, tool.Error, tool.InputTokens = "error", &done, "timeout", 12
	tool.Attributes = map[string]any{"attempt": 2}
	if err := report(cmd, tool); err != nil {
		t.Fatal(err)
	}
	changed, err := e.Activities(ctx, tenant, i.ID, seen)
	if err != nil || len(changed) != 1 || changed[0].Status != "error" || changed[0].InputTokens != 12 ||
		changed[0].Attributes["id"] != "0312" || changed[0].Attributes["attempt"] == nil {
		t.Fatalf("%+v %v", changed, err)
	}
	if err := report(cmd, tool); !errors.Is(err, ErrConflict) {
		t.Fatal("a finished activity changed", err)
	}
	t.Setenv("ORVEX_CAPTURE_AGENT_CONTENT", "1")
	model := Activity{ID: "a6", Kind: "model", Name: "gpt", Status: "ok", Started: now, Finished: &done, Output: "answer"}
	if err := report(cmd, model); err != nil {
		t.Fatal(err)
	}
	last, err := e.Activities(ctx, tenant, i.ID, changed[0].Seq)
	if err != nil || len(last) != 1 || last[0].Output != "answer" {
		t.Fatalf("%+v %v", last, err)
	}
	if _, err := e.Activities(ctx, "elsewhere", i.ID, 0); err == nil {
		t.Fatal("read across tenants")
	}
}
