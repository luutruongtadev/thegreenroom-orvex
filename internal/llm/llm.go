// Package llm calls the models the host configured, over the
// OpenAI-compatible chat API that LiteLLM, vLLM and most providers serve.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// Model is one entry of the host's configuration. Workflow authors name
// its alias only: where requests go and which key they carry is the
// host's decision.
type Model struct {
	Alias string `json:"alias"`
	// URL is the API base, such as http://litellm:4000/v1.
	URL string `json:"url"`
	// Model is the name the server knows, the alias by default.
	Model string `json:"model,omitempty"`
	// KeyEnv names the environment variable with the API key.
	KeyEnv string `json:"keyEnv,omitempty"`
	// InputCost and OutputCost are per million tokens, in the currency of
	// the budgets.
	InputCost  float64 `json:"inputCost,omitempty"`
	OutputCost float64 `json:"outputCost,omitempty"`
	// Fallback lists aliases to try when this model is unavailable or over
	// its rate.
	Fallback []string `json:"fallback,omitempty"`
	// Tenants limits who may use the model. Empty allows every tenant.
	Tenants []string `json:"tenants,omitempty"`
	// PerMinute limits the calls of each tenant.
	PerMinute      int `json:"perMinute,omitempty"`
	TimeoutSeconds int `json:"timeoutSeconds,omitempty"`
	// JSONMode is how the server is asked for JSON: schema (default),
	// object, or none for servers without response_format.
	JSONMode string `json:"jsonMode,omitempty"`
}

// Hook is an outside guardrail service. See aiworker for its protocol.
type Hook struct {
	URL            string `json:"url"`
	KeyEnv         string `json:"keyEnv,omitempty"`
	TimeoutSeconds int    `json:"timeoutSeconds,omitempty"`
}

// Config is the host's model configuration, ORVEX_MODELS.
type Config struct {
	Models    []Model `json:"models"`
	Guardrail *Hook   `json:"guardrail,omitempty"`
}

// Load reads ORVEX_MODELS: a JSON file, or the JSON itself. It returns nil
// when it is not set.
func Load() (*Gateway, error) {
	raw := strings.TrimSpace(os.Getenv("ORVEX_MODELS"))
	if raw == "" {
		return nil, nil
	}
	data := []byte(raw)
	if raw[0] != '{' {
		var err error
		if data, err = os.ReadFile(raw); err != nil {
			return nil, fmt.Errorf("ORVEX_MODELS: %w", err)
		}
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	var c Config
	if err := d.Decode(&c); err != nil {
		return nil, fmt.Errorf("ORVEX_MODELS: %w", err)
	}
	return New(c)
}

// Gateway picks models for tenants, spreads their load and counts cost.
type Gateway struct {
	config Config
	client *http.Client
	mu     sync.Mutex
	recent map[string][]time.Time
}

func New(c Config) (*Gateway, error) {
	if len(c.Models) == 0 {
		return nil, errors.New("models: at least one model required")
	}
	known := map[string]bool{}
	for i := range c.Models {
		m := &c.Models[i]
		if m.Alias == "" || known[m.Alias] {
			return nil, fmt.Errorf("models: missing or duplicate alias %q", m.Alias)
		}
		known[m.Alias] = true
		if err := endpoint(m.URL); err != nil {
			return nil, fmt.Errorf("model %s: %w", m.Alias, err)
		}
		if m.Model == "" {
			m.Model = m.Alias
		}
		if m.JSONMode == "" {
			m.JSONMode = "schema"
		}
		if !slices.Contains([]string{"schema", "object", "none"}, m.JSONMode) {
			return nil, fmt.Errorf("model %s: jsonMode must be schema, object or none", m.Alias)
		}
		if m.InputCost < 0 || m.OutputCost < 0 || m.PerMinute < 0 || m.TimeoutSeconds < 0 {
			return nil, fmt.Errorf("model %s: costs and limits cannot be negative", m.Alias)
		}
		if m.KeyEnv != "" && os.Getenv(m.KeyEnv) == "" {
			return nil, fmt.Errorf("model %s: %s is not set", m.Alias, m.KeyEnv)
		}
	}
	for _, m := range c.Models {
		for _, f := range m.Fallback {
			if !known[f] || f == m.Alias {
				return nil, fmt.Errorf("model %s: unknown fallback %q", m.Alias, f)
			}
		}
	}
	if g := c.Guardrail; g != nil {
		if err := endpoint(g.URL); err != nil {
			return nil, fmt.Errorf("guardrail: %w", err)
		}
	}
	// A redirect would carry prompts, and perhaps the key, elsewhere.
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &Gateway{config: c, client: client, recent: map[string][]time.Time{}}, nil
}

func endpoint(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" || u.User != nil {
		return fmt.Errorf("url must be http(s) without credentials, got %q", raw)
	}
	return nil
}

// Hook returns the guardrail service, nil when there is none.
func (g *Gateway) Hook() *Hook { return g.config.Guardrail }

// Option is what a tenant may know about a model it can use.
type Option struct {
	Alias, Model          string
	InputCost, OutputCost float64
}

// Options lists the models a tenant may use, its default first.
func (g *Gateway) Options(tenant string) []Option {
	out := []Option{}
	for _, m := range g.config.Models {
		if m.serves(tenant) {
			out = append(out, Option{m.Alias, m.Model, m.InputCost, m.OutputCost})
		}
	}
	return out
}

func (m Model) serves(tenant string) bool {
	return len(m.Tenants) == 0 || slices.Contains(m.Tenants, tenant)
}

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type Request struct {
	Model       string
	Messages    []Message
	Schema      map[string]any
	SchemaName  string
	Strict      bool
	Temperature *float64
	MaxTokens   int
}

type Response struct {
	Text, Refusal, Finish     string
	Alias, Model              string
	InputTokens, OutputTokens int64
	CostMicros                int64
}

// ErrModel means the configuration has no such model for the tenant.
var ErrModel = errors.New("model not available")

// statusError is an answer other than 200.
type statusError struct {
	code int
	body string
}

func (e *statusError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.code, e.body) }

// Chat asks the model, then its fallbacks while the server is unavailable,
// overloaded or over the rate limit. A request the server refuses as wrong
// is not sent elsewhere.
func (g *Gateway) Chat(ctx context.Context, tenant string, r Request) (Response, error) {
	order, err := g.order(tenant, r.Model)
	if err != nil {
		return Response{}, err
	}
	var failures []error
	for _, m := range order {
		if !g.admit(tenant, m) {
			failures = append(failures, fmt.Errorf("%s: over %d calls a minute", m.Alias, m.PerMinute))
			continue
		}
		out, err := g.call(ctx, m, r)
		if err == nil {
			return out, nil
		}
		failures = append(failures, fmt.Errorf("%s: %w", m.Alias, err))
		var s *statusError
		if ctx.Err() != nil || errors.As(err, &s) && (s.code == 400 || s.code == 413 || s.code == 422) {
			break
		}
	}
	return Response{}, errors.Join(failures...)
}

func (g *Gateway) order(tenant, alias string) ([]Model, error) {
	var first *Model
	for i, m := range g.config.Models {
		if m.serves(tenant) && (alias == "" || m.Alias == alias) {
			first = &g.config.Models[i]
			break
		}
	}
	if first == nil {
		if alias == "" {
			alias = "default"
		}
		return nil, fmt.Errorf("%w: %s", ErrModel, alias)
	}
	out := []Model{*first}
	for _, f := range first.Fallback {
		for _, m := range g.config.Models {
			if m.Alias == f && m.serves(tenant) {
				out = append(out, m)
			}
		}
	}
	return out, nil
}

func (g *Gateway) admit(tenant string, m Model) bool {
	if m.PerMinute == 0 {
		return true
	}
	key := tenant + "\x00" + m.Alias
	now := time.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	kept := slices.DeleteFunc(g.recent[key], func(t time.Time) bool { return now.Sub(t) >= time.Minute })
	if len(kept) >= m.PerMinute {
		g.recent[key] = kept
		return false
	}
	g.recent[key] = append(kept, now)
	return true
}

const maxResponse = 4 << 20

func (g *Gateway) call(ctx context.Context, m Model, r Request) (Response, error) {
	body := map[string]any{"model": m.Model, "messages": r.Messages}
	if r.Temperature != nil {
		body["temperature"] = *r.Temperature
	}
	if r.MaxTokens > 0 {
		body["max_tokens"] = r.MaxTokens
	}
	if r.Schema != nil {
		switch m.JSONMode {
		case "schema":
			body["response_format"] = map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": r.SchemaName, "schema": r.Schema, "strict": r.Strict}}
		case "object":
			body["response_format"] = map[string]any{"type": "json_object"}
		}
	}
	var out struct {
		Model   string
		Choices []struct {
			Finish  string `json:"finish_reason"`
			Message struct {
				Content *string
				Refusal *string
			}
		}
		Usage struct {
			Prompt     int64 `json:"prompt_tokens"`
			Completion int64 `json:"completion_tokens"`
		}
	}
	timeout := time.Duration(m.TimeoutSeconds) * time.Second
	if timeout == 0 {
		timeout = 2 * time.Minute
	}
	if err := g.post(ctx, strings.TrimRight(m.URL, "/")+"/chat/completions", m.KeyEnv, timeout, body, &out); err != nil {
		return Response{}, err
	}
	if len(out.Choices) == 0 {
		return Response{}, errors.New("the server returned no choices")
	}
	c := out.Choices[0]
	res := Response{Finish: c.Finish, Alias: m.Alias, Model: out.Model, InputTokens: max(0, out.Usage.Prompt), OutputTokens: max(0, out.Usage.Completion)}
	if res.Model == "" {
		res.Model = m.Model
	}
	if c.Message.Content != nil {
		res.Text = *c.Message.Content
	}
	if c.Message.Refusal != nil {
		res.Refusal = *c.Message.Refusal
	}
	// Tokens times the price per million is the price in millionths.
	res.CostMicros = int64(math.Ceil(float64(res.InputTokens)*m.InputCost + float64(res.OutputTokens)*m.OutputCost))
	return res, nil
}

func (g *Gateway) post(ctx context.Context, url, keyEnv string, timeout time.Duration, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if keyEnv != "" {
		req.Header.Set("Authorization", "Bearer "+os.Getenv(keyEnv))
	}
	res, err := g.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		return &statusError{res.StatusCode, clip(string(data), 300)}
	}
	if len(data) > maxResponse {
		return fmt.Errorf("response larger than %d bytes", maxResponse)
	}
	return json.Unmarshal(data, out)
}

func clip(s string, n int) string {
	s = strings.ToValidUTF8(strings.TrimSpace(s), "")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// HookVerdict is the guardrail service's answer.
type HookVerdict struct {
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason"`
}

// Check asks the guardrail service about a text. The stage is input or
// output. Without an answer the content is not let through.
func (g *Gateway) Check(ctx context.Context, tenant, process, step, stage, text string) (HookVerdict, error) {
	h := g.config.Guardrail
	if h == nil {
		return HookVerdict{}, errors.New("the task needs a guardrail service, and the host configured none")
	}
	timeout := time.Duration(h.TimeoutSeconds) * time.Second
	if timeout == 0 {
		timeout = 15 * time.Second
	}
	var v HookVerdict
	err := g.post(ctx, h.URL, h.KeyEnv, timeout, map[string]string{"tenant": tenant, "process": process, "step": step, "stage": stage, "text": text}, &v)
	if err != nil {
		return v, fmt.Errorf("guardrail service: %w", err)
	}
	v.Reason = clip(v.Reason, 300)
	return v, nil
}
