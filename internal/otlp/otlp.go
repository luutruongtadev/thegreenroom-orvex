// Package otlp turns OpenTelemetry traces of agents into activities, and
// activities into traces, following the GenAI semantic conventions.
package otlp

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	trace "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// Attributes that tie a span to a job attempt. They may sit on the span,
// on a span above it in the same request, or on the resource.
const (
	InstanceKey = "orvex.instance_id"
	StepKey     = "orvex.step"
	RevisionKey = "orvex.revision"
)

// Decode reads an OTLP/HTTP trace request, protobuf or JSON.
func Decode(contentType string, body []byte) (*trace.TracesData, error) {
	data := &trace.TracesData{}
	kind, _, _ := strings.Cut(contentType, ";")
	switch strings.TrimSpace(kind) {
	case "application/x-protobuf":
		return data, proto.Unmarshal(body, data)
	case "application/json":
		// OTLP writes IDs in hex where protobuf JSON expects base64.
		var raw any
		if err := json.Unmarshal(body, &raw); err != nil {
			return nil, err
		}
		if err := recode(raw, func(s string) (string, error) {
			b, err := hex.DecodeString(s)
			return base64.StdEncoding.EncodeToString(b), err
		}); err != nil {
			return nil, err
		}
		fixed, err := json.Marshal(raw)
		if err != nil {
			return nil, err
		}
		return data, protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(fixed, data)
	}
	return nil, fmt.Errorf("content type %q: expected application/x-protobuf or application/json", contentType)
}

func recode(v any, id func(string) (string, error)) error {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if err := recode(e, id); err != nil {
				return err
			}
		}
	case map[string]any:
		for k, e := range x {
			if s, ok := e.(string); ok && (k == "traceId" || k == "spanId" || k == "parentSpanId") {
				fixed, err := id(s)
				if err != nil {
					return fmt.Errorf("%s: %w", k, err)
				}
				x[k] = fixed
			} else if err := recode(e, id); err != nil {
				return err
			}
		}
	}
	return nil
}

// Attempt names one job attempt.
type Attempt struct {
	ID, Step string
	Revision int64
}

type attributes map[string]any

func read(kvs []*common.KeyValue) attributes {
	out := attributes{}
	for _, kv := range kvs {
		out[kv.Key] = value(kv.Value)
	}
	return out
}

func value(v *common.AnyValue) any {
	switch x := v.GetValue().(type) {
	case *common.AnyValue_StringValue:
		return x.StringValue
	case *common.AnyValue_BoolValue:
		return x.BoolValue
	case *common.AnyValue_IntValue:
		return x.IntValue
	case *common.AnyValue_DoubleValue:
		return x.DoubleValue
	case *common.AnyValue_ArrayValue:
		out := []any{}
		for _, e := range x.ArrayValue.GetValues() {
			out = append(out, value(e))
		}
		return out
	case *common.AnyValue_KvlistValue:
		return map[string]any(read(x.KvlistValue.GetValues()))
	}
	return nil
}

func (a attributes) text(keys ...string) string {
	for _, k := range keys {
		if s, ok := a[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func (a attributes) number(keys ...string) float64 {
	for _, k := range keys {
		switch x := a[k].(type) {
		case int64:
			return float64(x)
		case float64:
			return x
		case string:
			if f, err := strconv.ParseFloat(x, 64); err == nil {
				return f
			}
		}
	}
	return 0
}

func (a attributes) any(keys ...string) any {
	for _, k := range keys {
		if v := a[k]; v != nil {
			if s, ok := v.(string); ok {
				// Content usually travels as JSON inside a string.
				var parsed any
				if json.Unmarshal([]byte(s), &parsed) == nil {
					return parsed
				}
			}
			return v
		}
	}
	return nil
}

// kind recognizes the spans that say what an agent did. Others, such as
// HTTP requests, are plumbing and left out.
func kind(name string, a attributes) string {
	switch strings.ToLower(a.text("gen_ai.operation.name")) {
	case "chat", "text_completion", "generate_content", "embeddings", "completion":
		return "model"
	case "execute_tool":
		return "tool"
	case "invoke_agent", "create_agent", "invoke_workflow":
		return "subagent"
	}
	switch strings.ToUpper(a.text("openinference.span.kind", "langfuse.observation.type")) {
	case "LLM", "EMBEDDING", "GENERATION":
		return "model"
	case "TOOL":
		return "tool"
	case "AGENT":
		return "subagent"
	case "RETRIEVER":
		return "memory"
	}
	if a.text("gen_ai.tool.name") != "" {
		return "tool"
	}
	if a.text("gen_ai.request.model") != "" {
		return "model"
	}
	return ""
}

// kept are the attributes worth showing. Prompts and answers are content
// and travel apart from them.
var kept = map[string]string{
	"gen_ai.request.model": "model", "gen_ai.response.model": "responseModel", "gen_ai.provider.name": "provider", "gen_ai.system": "provider",
	"gen_ai.request.temperature": "temperature", "gen_ai.response.finish_reasons": "finish", "gen_ai.agent.name": "agent",
	"gen_ai.tool.call.id": "call", "gen_ai.conversation.id": "conversation", "llm.model_name": "model",
}

// Activities groups the agent spans of a request by job attempt. Spans
// that name no attempt are counted in skipped.
func Activities(data *trace.TracesData) (out map[Attempt][]engine.Activity, skipped int) {
	type span struct {
		*trace.Span
		attrs, resource attributes
	}
	spans := map[string]span{}
	var order []string
	for _, rs := range data.GetResourceSpans() {
		res := read(rs.GetResource().GetAttributes())
		for _, ss := range rs.GetScopeSpans() {
			for _, s := range ss.GetSpans() {
				if len(s.SpanId) == 0 {
					continue
				}
				id := hex.EncodeToString(s.TraceId) + hex.EncodeToString(s.SpanId)
				if _, ok := spans[id]; !ok {
					order = append(order, id)
				}
				spans[id] = span{s, read(s.Attributes), res}
			}
		}
	}
	above := func(s span) (span, bool) {
		if len(s.ParentSpanId) == 0 {
			return span{}, false
		}
		p, ok := spans[hex.EncodeToString(s.TraceId)+hex.EncodeToString(s.ParentSpanId)]
		return p, ok
	}
	out = map[Attempt][]engine.Activity{}
	for _, id := range order {
		s := spans[id]
		k := kind(s.Name, s.attrs)
		if k == "" {
			continue
		}
		var at Attempt
		for p, ok, n := s, true, 0; ok && n < 1000; p, ok, n = next(above, p, n) {
			if at = attempt(p.attrs); at.ID != "" {
				break
			}
		}
		if at.ID == "" {
			at = attempt(s.resource)
		}
		if at.ID == "" {
			skipped++
			continue
		}
		// The parent is the nearest agent span above. One outside this
		// request is named too: it usually arrives in a later one.
		parent := ""
		for p, n := s, 0; len(p.ParentSpanId) > 0 && n < 1000; n++ {
			up, ok := above(p)
			if !ok {
				parent = hex.EncodeToString(p.ParentSpanId)
				break
			}
			if kind(up.Name, up.attrs) != "" {
				parent = hex.EncodeToString(up.SpanId)
				break
			}
			p = up
		}
		a := s.attrs
		started, finished := time.Unix(0, int64(s.StartTimeUnixNano)), time.Unix(0, int64(s.EndTimeUnixNano))
		if finished.Before(started) {
			finished = started
		}
		act := engine.Activity{ID: hex.EncodeToString(s.SpanId), Parent: parent, Kind: k, Status: "ok", Started: started, Finished: &finished,
			InputTokens:  count(a.number("gen_ai.usage.input_tokens", "gen_ai.usage.prompt_tokens", "llm.token_count.prompt")),
			OutputTokens: count(a.number("gen_ai.usage.output_tokens", "gen_ai.usage.completion_tokens", "llm.token_count.completion")),
			CostMicros:   count(math.Ceil(a.number("gen_ai.usage.cost", "llm.cost.total") * 1e6)),
			Attributes:   map[string]any{"source": "opentelemetry", "traceId": hex.EncodeToString(s.TraceId)},
			Input:        a.any("gen_ai.input.messages", "gen_ai.prompt", "gen_ai.tool.call.arguments", "input.value", "langfuse.observation.input"),
			Output:       a.any("gen_ai.output.messages", "gen_ai.completion", "gen_ai.tool.call.result", "output.value", "langfuse.observation.output"),
		}
		switch k {
		case "tool":
			act.Name = a.text("gen_ai.tool.name", "tool.name")
		case "model":
			act.Name = a.text("gen_ai.request.model", "gen_ai.response.model", "llm.model_name")
		case "subagent":
			act.Name = a.text("gen_ai.agent.name")
		}
		if act.Name == "" {
			act.Name = s.Name
		}
		if act.Name == "" {
			act.Name = k
		}
		act.Name = clip(act.Name, 200)
		if s.GetStatus().GetCode() == trace.Status_STATUS_CODE_ERROR {
			act.Status, act.Error = "error", s.GetStatus().GetMessage()
			if act.Error == "" {
				act.Error = a.text("error.type", "exception.message")
			}
		}
		for from, to := range kept {
			if v := a[from]; v != nil && act.Attributes[to] == nil {
				if t, ok := v.(string); ok {
					v = clip(t, 500)
				}
				act.Attributes[to] = v
			}
		}
		if raw, err := json.Marshal([]any{act.Input, act.Output}); err != nil || len(raw) > 60<<10 {
			act.Input, act.Output = nil, nil
			act.Attributes["contentDropped"] = true
		}
		out[at] = append(out[at], act)
	}
	return out, skipped
}

func next[S any](above func(S) (S, bool), s S, n int) (S, bool, int) {
	p, ok := above(s)
	return p, ok, n + 1
}

func attempt(a attributes) Attempt {
	at := Attempt{ID: a.text(InstanceKey), Step: a.text(StepKey), Revision: int64(a.number(RevisionKey))}
	if at.Step == "" || at.Revision <= 0 {
		return Attempt{}
	}
	return at
}

func count(f float64) int64 {
	if !(f > 0) || f > 1<<53 {
		return 0
	}
	return int64(f)
}

// clip shortens to n bytes without splitting a character.
func clip(s string, n int) string {
	s = strings.ToValidUTF8(s, "")
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}
