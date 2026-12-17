package engine

import (
	"context"
	"github.com/google/uuid"
	"os"
	"testing"
)

func TestTokenProjection(t *testing.T) {
	for _, status := range []string{"human", "job", "retry", "incident", "timer", "completed", "cancelled"} {
		i := Instance{ID: "x", Step: "Manager", Status: status}
		tokens := i.Tokens()
		if status == "completed" || status == "cancelled" {
			if tokens == nil || len(tokens) != 0 {
				t.Fatal(tokens)
			}
		} else if len(tokens) != 1 || tokens[0].NodeID != "Manager" || tokens[0].Status != status {
			t.Fatal(tokens)
		}
	}
}

func TestOperations(t *testing.T) {
	url := os.Getenv("ORVEX_TEST_DB")
	if url == "" {
		t.Skip("set ORVEX_TEST_DB")
	}
	ctx := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	e, err := Open(ctx, url)
	check(err)
	defer e.Close()
	tenant := uuid.NewString()
	data, err := os.ReadFile("../examples/payment.bpmn")
	check(err)
	d := Definition{Source: string(data), Format: ".bpmn"}
	first, err := e.Deploy(ctx, tenant, d)
	check(err)
	i, err := e.Start(ctx, tenant, StartRequest{Deployment: first, BusinessKey: "Order 01"})
	check(err)
	_, err = e.Deploy(ctx, tenant, d)
	check(err)
	overview, err := e.Overview(ctx, tenant, first.Version)
	check(err)
	if overview.Layout == nil || overview.Layout.Shapes[0].Bounds.X != 130 || len(overview.Layout.Edges) != 3 || len(overview.Counts) != 1 || overview.Counts[0].NodeID != "Check" {
		t.Fatal(overview)
	}
	graph, err := e.Diagram(ctx, tenant, i.ID, false)
	check(err)
	if graph.Instance.Version != first.Version || graph.Tokens[0].NodeID != "Check" {
		t.Fatal(graph)
	}
	page, err := e.Runs(ctx, tenant, first.Version, "Check", "active", "order", 0)
	check(err)
	if page.Total != 1 || page.Items[0].Tokens[0].NodeID != "Check" {
		t.Fatal(page)
	}
	page, err = e.Runs(ctx, "other", first.Version, "", "", "", 0)
	check(err)
	if page.Total != 0 {
		t.Fatal(page)
	}
	_, err = e.Cancel(ctx, tenant, i.ID, i.Revision)
	check(err)
	stats, err := e.Processes(ctx, tenant)
	check(err)
	if len(stats) != 2 || stats[1].Active != 0 || stats[1].Cancelled != 1 {
		t.Fatal(stats)
	}
	days, err := e.Trend(ctx, tenant)
	check(err)
	if len(days) != 7 || days[6].Started != 1 {
		t.Fatal(days)
	}
}
