package otlp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	resource "go.opentelemetry.io/proto/otlp/resource/v1"
	trace "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

// Exporter sends finished activities to an OTLP/HTTP trace backend, such
// as Langfuse or a collector.
type Exporter struct {
	URL     string
	Headers map[string]string
	// Content also sends stored inputs and outputs.
	Content bool
	client  *http.Client
}

// FromEnv reads ORVEX_OTLP_ENDPOINT, the base URL as in
// OTEL_EXPORTER_OTLP_ENDPOINT, ORVEX_OTLP_HEADERS ("name=value,…") and
// ORVEX_OTLP_CONTENT=1. It returns nil when no endpoint is set.
func FromEnv() (*Exporter, error) {
	base := os.Getenv("ORVEX_OTLP_ENDPOINT")
	if base == "" {
		return nil, nil
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("ORVEX_OTLP_ENDPOINT must be an http(s) URL")
	}
	x := &Exporter{URL: strings.TrimRight(base, "/") + "/v1/traces", Headers: map[string]string{}, Content: os.Getenv("ORVEX_OTLP_CONTENT") == "1"}
	for _, pair := range strings.Split(os.Getenv("ORVEX_OTLP_HEADERS"), ",") {
		if pair = strings.TrimSpace(pair); pair == "" {
			continue
		}
		k, v, ok := strings.Cut(pair, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, errors.New("ORVEX_OTLP_HEADERS must be name=value pairs separated by commas")
		}
		if d, err := url.PathUnescape(v); err == nil {
			v = d
		}
		x.Headers[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return x, nil
}

// Run exports until ctx ends, backing off while the backend fails. What
// could not be sent stays in the database for the next try.
func (x *Exporter) Run(ctx context.Context, e *engine.Engine) {
	// Turning export on sends the last day, not the whole history.
	if err := e.SkipOldActivities(ctx, time.Now().Add(-24*time.Hour)); err != nil && ctx.Err() == nil {
		log.Printf("orvex otlp: %v", err)
	}
	wait := 2 * time.Second
	for ctx.Err() == nil {
		n, err := e.ExportActivities(ctx, 200, func(batch []engine.Traced) error { return x.send(ctx, batch) })
		switch {
		case err != nil && ctx.Err() == nil:
			wait = min(2*wait, 5*time.Minute)
			log.Printf("orvex otlp: %v; retrying in %s", err, wait)
		case n == 200:
			continue
		default:
			wait = 2 * time.Second
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

func (x *Exporter) send(ctx context.Context, batch []engine.Traced) error {
	body, err := proto.Marshal(x.Spans(batch))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, x.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-protobuf")
	for k, v := range x.Headers {
		req.Header.Set(k, v)
	}
	client := x.client
	if client == nil {
		// The headers carry a key: do not follow it elsewhere.
		client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	text, _ := io.ReadAll(io.LimitReader(res.Body, 300))
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("HTTP %d: %s", res.StatusCode, bytes.ToValidUTF8(text, nil))
	}
	return nil
}

func hash(n int, parts ...any) []byte {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%v\x00", p)
	}
	return h.Sum(nil)[:n]
}

// Spans builds one trace per instance. Each job attempt is a span of its
// own above what the agent did in it; it is sent again, with the same ID,
// as later activities extend it.
func (x *Exporter) Spans(batch []engine.Traced) *trace.TracesData {
	type key struct {
		tenant, id, step string
		revision         int64
	}
	attempts := map[key]*trace.Span{}
	var spans []*trace.Span
	for _, a := range batch {
		k := key{a.Tenant, a.ID, a.Step, a.Revision}
		traceID := hash(16, a.Tenant, a.ID)
		start, end := uint64(a.Started.UnixNano()), uint64(a.Finished.UnixNano())
		shared := []*common.KeyValue{
			text("langfuse.session.id", a.ID), text("langfuse.trace.name", a.Process), text("session.id", a.ID),
			text("orvex.tenant", a.Tenant), text("orvex.process", a.Process), number("orvex.version", a.Version), text("orvex.business_key", a.BusinessKey),
			text(InstanceKey, a.ID), text(StepKey, a.Step), number(RevisionKey, a.Revision),
		}
		top := attempts[k]
		if top == nil {
			top = &trace.Span{TraceId: traceID, SpanId: hash(8, a.Tenant, a.ID, a.Step, a.Revision), Name: a.Process + "/" + a.Step,
				Kind: trace.Span_SPAN_KIND_INTERNAL, StartTimeUnixNano: start, EndTimeUnixNano: end,
				Attributes: append([]*common.KeyValue{text("gen_ai.operation.name", "invoke_agent"), text("gen_ai.agent.name", a.Step)}, shared...)}
			attempts[k] = top
			spans = append(spans, top)
		}
		top.StartTimeUnixNano, top.EndTimeUnixNano = min(top.StartTimeUnixNano, start), max(top.EndTimeUnixNano, end)
		s := &trace.Span{TraceId: traceID, SpanId: hash(8, a.Tenant, a.ID, a.Step, a.Revision, a.Activity.ID), ParentSpanId: top.SpanId, Name: a.Name,
			Kind: trace.Span_SPAN_KIND_INTERNAL, StartTimeUnixNano: start, EndTimeUnixNano: end, Attributes: shared}
		if a.Parent != "" {
			s.ParentSpanId = hash(8, a.Tenant, a.ID, a.Step, a.Revision, a.Parent)
		}
		add := func(kv ...*common.KeyValue) { s.Attributes = append(s.Attributes, kv...) }
		switch a.Kind {
		case "model":
			model, _ := a.Attributes["model"].(string)
			if model == "" {
				model = a.Name
			}
			s.Kind = trace.Span_SPAN_KIND_CLIENT
			add(text("gen_ai.operation.name", "chat"), text("gen_ai.request.model", model), text("langfuse.observation.type", "generation"),
				number("gen_ai.usage.input_tokens", a.InputTokens), number("gen_ai.usage.output_tokens", a.OutputTokens))
		case "tool", "gate":
			add(text("gen_ai.operation.name", "execute_tool"), text("gen_ai.tool.name", a.Name))
		case "subagent":
			add(text("gen_ai.operation.name", "invoke_agent"), text("gen_ai.agent.name", a.Name))
		}
		add(text("orvex.kind", a.Kind))
		if a.CostMicros > 0 {
			add(&common.KeyValue{Key: "gen_ai.usage.cost", Value: &common.AnyValue{Value: &common.AnyValue_DoubleValue{DoubleValue: float64(a.CostMicros) / 1e6}}})
		}
		for name, v := range a.Attributes {
			if raw, err := json.Marshal(v); err == nil {
				t, ok := v.(string)
				if !ok {
					t = string(raw)
				}
				add(text("orvex.attribute."+name, t))
			}
		}
		if x.Content {
			for name, v := range map[string]any{"langfuse.observation.input": a.Input, "langfuse.observation.output": a.Output} {
				if v == nil {
					continue
				}
				if raw, err := json.Marshal(v); err == nil {
					add(text(name, string(raw)))
				}
			}
		}
		if a.Status == "error" {
			s.Status = &trace.Status{Code: trace.Status_STATUS_CODE_ERROR, Message: a.Error}
		}
		spans = append(spans, s)
	}
	return &trace.TracesData{ResourceSpans: []*trace.ResourceSpans{{
		Resource:   &resource.Resource{Attributes: []*common.KeyValue{text("service.name", "orvex")}},
		ScopeSpans: []*trace.ScopeSpans{{Scope: &common.InstrumentationScope{Name: "orvex"}, Spans: spans}},
	}}}
}

func text(k, v string) *common.KeyValue {
	return &common.KeyValue{Key: k, Value: &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: strings.ToValidUTF8(v, "")}}}
}

func number(k string, v int64) *common.KeyValue {
	return &common.KeyValue{Key: k, Value: &common.AnyValue{Value: &common.AnyValue_IntValue{IntValue: v}}}
}
