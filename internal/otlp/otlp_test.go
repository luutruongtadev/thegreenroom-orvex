package otlp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"google.golang.org/protobuf/proto"
)

// A trace as an instrumented agent sends it: the tool's HTTP request and
// the root without attributes are there too.
func sample(id string, revision int64) string {
	at := time.Now().Add(-time.Minute).UnixNano()
	span := func(id, parent, name, attrs string) string {
		return fmt.Sprintf(`{"traceId":"0123456789abcdef0123456789abcdef","spanId":"%s","parentSpanId":"%s","name":"%s","startTimeUnixNano":"%d","endTimeUnixNano":"%d","attributes":[%s]}`, id, parent, name, at, at+int64(time.Second), attrs)
	}
	str := func(k, v string) string { return fmt.Sprintf(`{"key":%q,"value":{"stringValue":%q}}`, k, v) }
	num := func(k string, v int64) string { return fmt.Sprintf(`{"key":%q,"value":{"intValue":"%d"}}`, k, v) }
	return `{"resourceSpans":[{"resource":{"attributes":[]},"scopeSpans":[{"spans":[` + strings.Join([]string{
		span("00000000000000c1", "00000000000000b1", "chat", str("gen_ai.operation.name", "chat")+","+str("gen_ai.request.model", "gpt-x")+","+num("gen_ai.usage.input_tokens", 70)+","+num("gen_ai.usage.output_tokens", 5)+","+str("gen_ai.input.messages", `[{"role":"user"}]`)),
		span("00000000000000d1", "00000000000000c9", "execute_tool lookup", str("gen_ai.operation.name", "execute_tool")+","+str("gen_ai.tool.name", "lookup")),
		span("00000000000000c9", "00000000000000b1", "GET /po", str("http.method", "GET")),
		span("00000000000000b1", "00000000000000a1", "agent", str("gen_ai.operation.name", "invoke_agent")+","+str("gen_ai.agent.name", "reader")),
		span("00000000000000a1", "", "root", str(InstanceKey, id)+","+str(StepKey, "A")+","+num(RevisionKey, revision)),
		span("00000000000000e1", "", "chat", str("gen_ai.operation.name", "chat")),
	}, ",") + `]}]}]}`
}

func TestActivitiesFromTrace(t *testing.T) {
	data, err := Decode("application/json; charset=utf-8", []byte(sample("i", 1)))
	if err != nil {
		t.Fatal(err)
	}
	// The binary form reads the same.
	raw, err := proto.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if data, err = Decode("application/x-protobuf", raw); err != nil {
		t.Fatal(err)
	}
	all, skipped := Activities(data)
	acts := all[Attempt{"i", "A", 1}]
	if skipped != 1 || len(all) != 1 || len(acts) != 3 {
		t.Fatal(skipped, all)
	}
	model, tool, agent := acts[0], acts[1], acts[2]
	if model.Kind != "model" || model.Name != "gpt-x" || model.InputTokens != 70 || model.OutputTokens != 5 || model.Parent != agent.ID || model.Input == nil {
		t.Fatal(model)
	}
	if tool.Kind != "tool" || tool.Name != "lookup" || tool.Parent != agent.ID {
		t.Fatal("the HTTP span between them should be skipped", tool)
	}
	// The root is not an agent span and arrives in this request, so nothing
	// hangs on it.
	if agent.Kind != "subagent" || agent.Name != "reader" || agent.Parent != "" {
		t.Fatal(agent)
	}
	if _, err := Decode("text/plain", nil); err == nil {
		t.Fatal("accepted text")
	}
}

func TestImportAndExport(t *testing.T) {
	db := os.Getenv("ORVEX_TEST_DB")
	if db == "" {
		t.Skip("ORVEX_TEST_DB required")
	}
	ctx := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	e, err := engine.Open(ctx, db)
	check(err)
	defer e.Close()
	tenant := uuid.NewString()
	d, err := e.Deploy(ctx, tenant, engine.Definition{Format: ".yaml", Source: "apiVersion: orvex/v1\nkind: Workflow\nmetadata: {id: P}\nspec:\n  start: A\n  steps:\n    A: {type: job, worker: w, next: D, budget: {tokens: 1000}}\n    D: {type: end}\n"})
	check(err)
	i, err := e.Start(ctx, tenant, engine.StartRequest{Deployment: d, BusinessKey: "k"})
	check(err)
	put := func() error {
		data, err := Decode("application/json", []byte(sample(i.ID, 1)))
		check(err)
		all, _ := Activities(data)
		for at, acts := range all {
			if err := e.ImportActivities(ctx, tenant, at.ID, at.Step, at.Revision, acts); err != nil {
				return err
			}
		}
		return nil
	}
	if put() == nil {
		t.Fatal("took a trace of a job nobody claimed")
	}
	c, err := e.Claim(ctx, tenant, "w")
	check(err)
	now := time.Now()
	_, err = e.ReportActivity(ctx, tenant, i.ID, engine.Command{Step: "A", Revision: c.Revision, Lease: c.Lease}, []engine.Activity{
		{ID: "m", Kind: "model", Name: "fast", Status: "ok", Started: now, Finished: &now, InputTokens: 3, CostMicros: 1500, Attributes: map[string]any{"model": "m-1"}},
		{ID: "t", Parent: "m", Kind: "tool", Name: "pay", Status: "error", Error: "no", Started: now, Finished: &now}})
	check(err)
	_, err = e.Complete(ctx, tenant, i.ID, engine.Command{Step: "A", Revision: c.Revision, Lease: c.Lease})
	check(err)
	// The trace arrives after the job ended, and once more on a retry.
	check(put())
	check(put())
	acts, err := e.Activities(ctx, tenant, i.ID, 0)
	check(err)
	if len(acts) != 5 {
		t.Fatal(len(acts))
	}

	got := make(chan []byte, 10)
	fail := true
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/otel/v1/traces" || r.Header.Get("Authorization") != "Basic abc=" {
			t.Error(r.URL.Path, r.Header)
		}
		if fail {
			fail = false
			http.Error(w, "later", 503)
			return
		}
		b, _ := io.ReadAll(r.Body)
		got <- b
	}))
	defer backend.Close()
	t.Setenv("ORVEX_OTLP_ENDPOINT", backend.URL+"/otel/")
	t.Setenv("ORVEX_OTLP_HEADERS", "Authorization=Basic%20abc=")
	x, err := FromEnv()
	check(err)
	mine := func(b []engine.Traced) (out []engine.Traced) {
		for _, a := range b {
			if a.Tenant == tenant {
				out = append(out, a)
			}
		}
		return out
	}
	// Other tests share the database, so look only at this tenant.
	var sent []engine.Traced
	for n := 1; n > 0 || err != nil; {
		n, err = e.ExportActivities(ctx, 1000, func(b []engine.Traced) error {
			if err := x.send(ctx, b); err != nil {
				return err
			}
			sent = append(sent, mine(b)...)
			return nil
		})
	}
	if len(sent) != 2 {
		t.Fatal("exported", sent)
	}
	spans := x.Spans(sent).ResourceSpans[0].ScopeSpans[0].Spans
	raw, _ := json.Marshal(spans)
	if len(spans) != 3 || string(spans[2].ParentSpanId) != string(spans[1].SpanId) || string(spans[1].ParentSpanId) != string(spans[0].SpanId) ||
		!strings.Contains(string(raw), "gen_ai.usage.cost") || spans[2].Status.GetMessage() != "no" {
		t.Fatal(string(raw))
	}
	if len(got) == 0 {
		t.Fatal("nothing reached the backend")
	}
}
