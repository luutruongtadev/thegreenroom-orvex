package verify

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/aitask"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
)

const maxPrompt = 32 << 10

// checkAI checks the configuration of an AI task at deploy time, so that
// a bad prompt or limit does not wait for a real case to show.
func checkAI(s *ir.Step, types map[string]string) error {
	a := s.AI
	if a == nil {
		if s.Worker == ir.AIWorker {
			return fmt.Errorf("worker %s needs an AI configuration (orvex.ai, or ai in YAML)", ir.AIWorker)
		}
		return nil
	}
	if s.Kind != "serviceTask" || s.Worker != ir.AIWorker {
		return fmt.Errorf("an AI configuration needs a job for worker %s", ir.AIWorker)
	}
	if strings.TrimSpace(a.Prompt) == "" || len(a.Prompt) > maxPrompt || len(a.System) > maxPrompt {
		return fmt.Errorf("ai: a prompt of up to %d bytes is required", maxPrompt)
	}
	if len(s.Results) == 0 {
		return fmt.Errorf("ai: declare the results the model must answer with")
	}
	for k := range s.Results {
		if strings.Contains(k, ".") {
			return fmt.Errorf("ai: result %s: nested results are not supported, use an object", k)
		}
	}
	for _, text := range []string{a.System, a.Prompt} {
		paths, err := aitask.Paths(text)
		if err != nil {
			return fmt.Errorf("ai: %w", err)
		}
		for _, p := range paths {
			root, _, nested := strings.Cut(p, ".")
			known := types[p] != "" || nested && types[root] == "object"
			if s.Inputs != nil {
				_, known = s.Inputs[p]
				for target := range s.Inputs {
					known = known || target == root || strings.HasPrefix(target, p+".")
				}
			}
			if m := s.MultiInstance; m != nil && s.Inputs == nil && root == m.Item {
				known = true
			}
			if !known {
				return fmt.Errorf("ai: prompt reads {{%s}}, which is not an input of the task", p)
			}
		}
	}
	for k, f := range a.Fields {
		t := s.Results[k]
		if t == "" {
			return fmt.Errorf("ai: field %s is not a result", k)
		}
		if (f.Min != nil || f.Max != nil) && t != "int" && t != "number" || f.MaxLength != 0 && t != "string" || f.MaxLength < 0 {
			return fmt.Errorf("ai: field %s: min and max are for int, maxLength for string", k)
		}
		for _, e := range f.Enum {
			if err := aitask.CheckField(k, normal(e), t, ir.AIField{}); err != nil {
				return fmt.Errorf("ai: enum: %w", err)
			}
		}
	}
	if a.Temperature != nil && (*a.Temperature < 0 || *a.Temperature > 2) || a.MaxTokens < 0 || a.Repairs != nil && (*a.Repairs < 0 || *a.Repairs > 5) {
		return fmt.Errorf("ai: temperature must be 0–2, maxTokens positive and repairs 0–5")
	}
	return checkGuard(a.Guard)
}

func normal(v any) any {
	if f, ok := v.(float64); ok && f == float64(int64(f)) {
		return int64(f)
	}
	n, err := Normalize(v)
	if err != nil {
		return v
	}
	return n
}

func checkGuard(g *ir.Guard) error {
	if g == nil {
		return nil
	}
	review := false
	for _, x := range []struct {
		name, value string
		allowed     []string
	}{
		{"pii", g.PII, []string{"off", "block", "review", "redact"}},
		{"outputPii", g.OutputPII, []string{"off", "block", "review", "redact", "retry"}},
		{"injection", g.Injection, []string{"off", "block", "review"}},
		{"onDeny", g.OnDeny, []string{"block", "retry", "review"}},
	} {
		if x.value != "" && !slices.Contains(x.allowed, x.value) {
			return fmt.Errorf("ai: guard %s must be one of %s", x.name, strings.Join(x.allowed, ", "))
		}
		review = review || x.value == "review"
	}
	for _, p := range g.Deny {
		if _, err := regexp.Compile(p); err != nil || p == "" {
			return fmt.Errorf("ai: guard deny: invalid pattern %q", p)
		}
	}
	if g.OnDeny != "" && len(g.Deny) == 0 {
		return fmt.Errorf("ai: guard onDeny needs deny patterns")
	}
	if g.MaxInputChars < 0 {
		return fmt.Errorf("ai: guard maxInputChars must be positive")
	}
	if review && len(g.ReviewGroups) == 0 && len(g.ReviewUsers) == 0 {
		return fmt.Errorf("ai: guard review needs reviewGroups or reviewUsers")
	}
	return nil
}
