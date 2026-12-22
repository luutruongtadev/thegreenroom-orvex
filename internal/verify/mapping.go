package verify

import (
	"encoding/json"
	"fmt"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var pathPattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*(\.[a-zA-Z_][a-zA-Z0-9_]*)*$`)

func source(x string) string { return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(x), "=")) }
func validPath(x string) bool {
	if !pathPattern.MatchString(x) || len(x) > 512 {
		return false
	}
	for _, p := range strings.Split(x, ".") {
		if p == "__proto__" || p == "prototype" || p == "constructor" || p == "now" {
			return false
		}
	}
	return true
}
func Type(t string) bool {
	return t == "string" || t == "int" || t == "number" || t == "bool" || t == "array" || t == "object"
}
func Schema(schema map[string]string) error {
	for k, v := range schema {
		if k == "now" && v == "int" {
			continue
		}
		if !validPath(k) || !Type(v) {
			return fmt.Errorf("invalid declaration %s: %s", k, v)
		}
		if i := strings.LastIndex(k, "."); i >= 0 && schema[k[:i]] != "object" {
			return fmt.Errorf("%s requires an object parent", k)
		}
	}
	return nil
}
func overlap(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+".") || strings.HasPrefix(b, a+".")
}
func checkBinding(s *ir.Step, types map[string]string) error {
	if s.Kind != "userTask" && (s.Form != nil || s.Assignee != "" || s.CandidateGroups != nil || s.CandidateUsers != nil) {
		return fmt.Errorf("only user tasks support forms and assignment")
	}
	for _, names := range [][]string{s.CandidateGroups, s.CandidateUsers} {
		for i, x := range names {
			if x == "" || len(x) > 256 || x != strings.TrimSpace(x) || strings.ContainsAny(x, ",=") || slices.Contains(names[:i], x) {
				return fmt.Errorf("invalid or duplicate candidate %q", x)
			}
		}
	}
	writes := s.Kind == "message" || s.Kind == "businessRuleTask" || s.Kind == "boundaryMessage" || s.Raised()
	sends := s.Kind == "throwSignal" || s.Kind == "endEvent" && s.Signal
	if !s.Activity() && !sends && (s.Inputs != nil || (!writes && (s.Outputs != nil || s.Results != nil))) {
		return fmt.Errorf("mapping requires a service or user task")
	}
	if s.Kind == "businessRuleTask" {
		if len(s.Results) == 0 {
			return fmt.Errorf("decision requires results")
		}
		for i, r := range s.Rules {
			// A called DMN table may leave inputs unmatched; Decide reports it.
			if (r.When == nil) != (i == len(s.Rules)-1) && s.Decision == "" {
				return fmt.Errorf("rule %d: only the last rule has no condition", i)
			}
			if len(r.Then) != len(s.Results) {
				return fmt.Errorf("rule %d: set every result %v", i, slices.Sorted(maps.Keys(s.Results)))
			}
			for k, v := range r.Then {
				n, err := Normalize(v)
				if err != nil || !matches(n, s.Results[k]) || s.Results[k] == "array" || s.Results[k] == "object" {
					return fmt.Errorf("rule %d: %s must be a %s literal", i, k, s.Results[k])
				}
				r.Then[k] = n
			}
		}
	} else if s.Rules != nil {
		return fmt.Errorf("rules require a decision")
	}
	if code := caught(s); len(code) > 256 || strings.TrimSpace(code) != code {
		return fmt.Errorf("invalid error or escalation code")
	}
	if s.Kind == "message" || s.Kind == "boundaryMessage" || sends {
		if s.Message == "" || len(s.Message) > 256 || strings.TrimSpace(s.Message) != s.Message {
			return fmt.Errorf("invalid message name")
		}
		if t := types[source(s.Correlation)]; !s.Signal && t != "string" && t != "int" && !computed(s.Correlation) {
			return fmt.Errorf("correlation must reference a declared string or int, got %q", s.Correlation)
		}
	}
	itemAssignee := s.MultiInstance != nil && s.MultiInstance.Item != "" && source(s.Assignee) == s.MultiInstance.Item
	if strings.HasPrefix(s.Assignee, "=") && !itemAssignee && types[source(s.Assignee)] != "string" && !computed(s.Assignee) {
		return fmt.Errorf("assignee must reference a string")
	}
	if err := Schema(s.Results); err != nil {
		return err
	}
	if s.Results["now"] != "" {
		return fmt.Errorf("reserved result now")
	}
	for k, t := range s.Form {
		if !validPath(k) || strings.Contains(k, ".") || (t != "int" && t != "number" && t != "string" && t != "bool") {
			return fmt.Errorf("invalid form field %s", k)
		}
	}
	for _, m := range []map[string]string{s.Inputs, s.Outputs} {
		for a, x := range m {
			if !validPath(a) || !validPath(source(x)) && !computed(x) {
				return fmt.Errorf("invalid mapping %s = %s", a, x)
			}
			for b := range m {
				if a != b && overlap(a, b) {
					return fmt.Errorf("overlapping targets %s and %s", a, b)
				}
			}
		}
	}
	for k, x := range s.Inputs {
		root, _, _ := strings.Cut(source(x), ".")
		if s.MultiInstance != nil && (root == s.MultiInstance.Item || root == "loopCounter") {
			continue
		}
		if computed(x) {
			continue // compiled with the step, see Program.compute
		}
		if types[source(x)] == "" {
			return fmt.Errorf("input %s: undeclared %s", k, x)
		}
	}
	results := s.Results
	if s.Form != nil {
		if results != nil {
			return fmt.Errorf("form defines its own result schema")
		}
		results = s.Form
	}
	reads := false
	for _, x := range s.Outputs {
		reads = reads || !computed(x)
	}
	if reads && results == nil {
		return fmt.Errorf("declare result types or form fields for output sources")
	}
	for k, x := range s.Outputs {
		if types[k] == "" {
			return fmt.Errorf("undeclared output target %s", k)
		}
		if computed(x) {
			continue
		}
		if results != nil && results[source(x)] != types[k] && !(types[k] == "number" && results[source(x)] == "int") {
			return fmt.Errorf("output %s: missing or incompatible result %s, expected %s", k, x, types[k])
		}
	}
	if s.Outputs == nil {
		for k, t := range results {
			if types[k] != t && !(types[k] == "number" && t == "int") {
				return fmt.Errorf("result %s requires a compatible process variable or mapping", k)
			}
		}
	}
	return nil
}

// Normalize restores the same int64 values for nested JSONB and HTTP payloads.
func Normalize(v any) (any, error) {
	switch x := v.(type) {
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n, nil
		}
		f, err := x.Float64()
		if err != nil {
			return nil, fmt.Errorf("number %s out of range", x)
		}
		return Normalize(f)
	case float64:
		// A whole number is stored one way, however it was written.
		if x == math.Trunc(x) && math.Abs(x) < 1<<53 {
			return int64(x), nil
		}
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil, fmt.Errorf("number out of range")
		}
		return x, nil
	case int:
		return int64(x), nil
	case int64, string, bool, nil:
		return v, nil
	case []any:
		a := make([]any, len(x))
		for k, val := range x {
			n, e := Normalize(val)
			if e != nil {
				return nil, e
			}
			a[k] = n
		}
		return a, nil
	case map[string]any:
		a := map[string]any{}
		for k, val := range x {
			n, e := Normalize(val)
			if e != nil {
				return nil, e
			}
			a[k] = n
		}
		return a, nil
	default:
		return nil, fmt.Errorf("unsupported value %T", x)
	}
}
func matches(v any, t string) bool {
	switch v.(type) {
	case string:
		return t == "string"
	case int64:
		return t == "int" || t == "number"
	case float64:
		return t == "number"
	case bool:
		return t == "bool"
	case []any:
		return t == "array"
	case map[string]any:
		return t == "object"
	}
	return false
}
func lookup(vars map[string]any, key string) (any, bool) {
	var v any = vars
	for _, part := range strings.Split(key, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		v, ok = m[part]
		if !ok {
			return nil, false
		}
	}
	return v, true
}
func put(vars map[string]any, key string, v any) {
	head, tail, ok := strings.Cut(key, ".")
	if !ok {
		vars[key] = v
		return
	}
	old, _ := vars[head].(map[string]any)
	next := maps.Clone(old)
	if next == nil {
		next = map[string]any{}
	}
	vars[head] = next
	put(next, tail, v)
}
func Values(raw map[string]any, types map[string]string) (map[string]any, error) {
	out := map[string]any{}
	for k, v := range raw {
		n, err := Normalize(v)
		if err != nil {
			return nil, err
		}
		if k == "now" || strings.Contains(k, ".") || !matches(n, types[k]) {
			return nil, fmt.Errorf("%s: undeclared or wrong type, expected %s", k, types[k])
		}
		out[k] = n
	}
	for k, t := range types {
		if v, ok := lookup(out, k); ok && !matches(v, t) {
			return nil, fmt.Errorf("%s: expected %s", k, t)
		}
	}
	return out, nil
}
func (m Program) project(vars map[string]any, rules map[string]string) (map[string]any, error) {
	out := map[string]any{}
	for target, x := range rules {
		v, ok, err := m.value(x, vars)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", target, err)
		}
		if !ok {
			return nil, fmt.Errorf("missing source %s for %s", x, target)
		}
		put(out, target, v)
	}
	return out, nil
}

// Input is what a step's worker or person is given, and who a user task
// is for.
func (m Program) Input(s *ir.Step, vars map[string]any) (map[string]any, string, error) {
	a := s.Assignee
	if strings.HasPrefix(a, "=") {
		v, _, err := m.value(a, vars)
		if err != nil {
			return nil, "", fmt.Errorf("%s: assignee: %w", s.ID, err)
		}
		a, _ = v.(string)
		if strings.TrimSpace(a) == "" {
			return nil, "", fmt.Errorf("%s: missing assignee", s.ID)
		}
	}
	if s.Inputs == nil {
		return maps.Clone(vars), a, nil
	}
	out, e := m.project(vars, s.Inputs)
	return out, a, e
}
func (p Program) Output(s *ir.Step, vars, raw map[string]any) (map[string]any, error) {
	next, err := p.merged(s, vars, raw)
	if err != nil {
		return nil, err
	}
	return Values(next, p.Types)
}

// merged checks raw against the step's declared results and lays its
// outputs over vars.
func (m Program) merged(s *ir.Step, vars, raw map[string]any) (map[string]any, error) {
	results := s.Results
	// Message payloads come from outside callers, so only declared results pass.
	if (s.Kind == "message" || s.Kind == "boundaryMessage") && results == nil && len(raw) > 0 {
		return nil, fmt.Errorf("%s: declare results for the message payload", s.ID)
	}
	if s.Form != nil {
		results = s.Form
		if len(raw) != len(results) {
			return nil, fmt.Errorf("%s: all form fields required", s.ID)
		}
		for k := range results {
			if x, ok := raw[k].(string); ok && strings.TrimSpace(x) == "" {
				return nil, fmt.Errorf("%s required", k)
			}
		}
	}
	if results != nil {
		checked := raw
		if s.Outputs != nil && s.Form == nil {
			checked = map[string]any{}
			for k, v := range raw {
				if results[k] != "" {
					checked[k] = v
				}
			}
		}
		if _, err := Values(checked, results); err != nil {
			return nil, err
		}
	}
	next := maps.Clone(vars)
	if next == nil {
		next = map[string]any{}
	}
	if s.Outputs == nil {
		maps.Copy(next, raw)
	} else {
		for target, x := range s.Outputs {
			v, ok := lookup(raw, source(x))
			if computed(x) {
				// It sees the results, and the variables they do not hide.
				env := maps.Clone(vars)
				if env == nil {
					env = map[string]any{}
				}
				maps.Copy(env, raw)
				var err error
				if v, ok, err = m.value(x, env); err != nil {
					return nil, fmt.Errorf("%s: %s: %w", s.ID, target, err)
				}
			}
			if !ok {
				return nil, fmt.Errorf("%s: missing result %s", s.ID, x)
			}
			put(next, target, v)
		}
	}
	return next, nil
}
func (p Program) Step(id string) *ir.Step { return p.nodes[id] }

// Branches hold immutable views. Copy-on-write outputs propagate to the
// process and enclosing scopes but never become visible to a sibling.
type Branches map[string]map[string]any

func (p Program) Enter(s *ir.Step, vars map[string]any, b Branches) map[string]any {
	for _, key := range p.joins[s.ID] {
		delete(b, key)
	}
	if path := p.paths[s.ID]; len(path) > 0 {
		vars = b[path[len(path)-1]]
	}
	if s.Kind == "parallelGateway" && len(s.Next) > 1 {
		for _, key := range s.Next {
			b[key] = vars
		}
	}
	return vars
}
func (p Program) Commit(s *ir.Step, vars, raw map[string]any, b Branches) (map[string]any, error) {
	path := p.paths[s.ID]
	if len(path) > 0 && s.Outputs == nil && s.Results == nil && s.Form == nil && len(raw) > 0 {
		return nil, fmt.Errorf("%s: declare parallel outputs", s.ID)
	}
	next, err := p.Output(s, vars, raw)
	if err != nil {
		return nil, err
	}
	for _, key := range path {
		local, e := p.Output(s, b[key], raw)
		if e != nil {
			return nil, e
		}
		b[key] = local
	}
	return next, nil
}

// Validate structured fork scopes before execution. Every join consumes one
// arrival from each distinct branch of the same fork.
func (p *Program) scopes() error {
	type frame struct {
		fork          string
		branch, width int
	}
	p.nodes = map[string]*ir.Step{}
	p.paths = map[string][]string{}
	p.joins = map[string][]string{}
	scopes := map[string][][]frame{}
	// entered is the branch path each step runs in, to check that a flow
	// back stays in the branch of the step it returns to.
	entered := map[string][]frame{}
	writes := map[string]map[string]int{}
	// Paths after non-interrupting timers end on their own, even inside a
	// parallel branch; Compile checks they never merge back.
	side := map[string]bool{}
	for _, s := range p.plan.Steps {
		p.nodes[s.ID] = s
		if s.Event() && s.NonInterrupting {
			side[s.ID] = true
		}
		in := scopes[s.ID]
		p.Degree[s.ID] = len(in)
		var path []frame
		if len(in) > 0 {
			path = in[0]
		}
		if s.Kind == "parallelGateway" {

			if len(in) > 1 {
				if len(path) == 0 || path[len(path)-1].width != len(in) {
					return fmt.Errorf("%s: unmatched join", s.ID)
				}
				seen := map[int]bool{}
				for _, q := range in {
					if len(q) != len(path) || q[len(q)-1].fork != path[len(path)-1].fork || seen[q[len(q)-1].branch] {
						return fmt.Errorf("%s: inconsistent branches", s.ID)
					}
					seen[q[len(q)-1].branch] = true
				}
				p.joins[s.ID] = p.nodes[path[len(path)-1].fork].Next
				path = path[:len(path)-1]
			}
		} else {
			for _, q := range in {
				if !slices.Equal(q, path) {
					return fmt.Errorf("%s: use parallel join before merging branches", s.ID)
				}
			}
		}
		entered[s.ID] = path
		if len(path) > 0 && s.Kind == "endEvent" && s.Error == "" && !s.Terminate && !side[s.ID] {
			return fmt.Errorf("%s: parallel branches require a join", s.ID)
		}
		if (s.Kind == "compensate" || s.Compensates) && (len(path) > 0 || side[s.ID]) {
			// Only the process sees what an undoing step writes.
			for _, h := range p.plan.Steps {
				if h.ForCompensation && (len(h.Outputs)+len(h.Results)+len(h.Form) > 0 || h.PropagateChild) {
					return fmt.Errorf("%s: %s writes variables, so compensate after joining the parallel branches", s.ID, h.ID)
				}
			}
		}
		for _, f := range path {
			p.paths[s.ID] = append(p.paths[s.ID], p.nodes[f.fork].Next[f.branch])
			if writes[f.fork] == nil {
				writes[f.fork] = map[string]int{}
			}
			targets := s.Outputs
			if targets == nil {
				targets = s.Form
			}
			if targets == nil {
				targets = s.Results
			}
			for k := range targets {
				for prev, b := range writes[f.fork] {
					if b != f.branch && overlap(prev, k) {
						return fmt.Errorf("%s: conflicting parallel write %s", s.ID, k)
					}
				}
				writes[f.fork][k] = f.branch
			}
		}
		// Events of a subprocess run in the branch that entered it.
		for _, sc := range p.plan.Scopes {
			if sc.Entry != s.ID || sc.Event {
				continue
			}
			for _, e := range p.plan.Steps {
				if e.Event() && e.AttachedTo == sc.ID {
					scopes[e.ID] = append(scopes[e.ID], path)
				}
			}
		}
		// A boundary timer leaves the task in the task's own scope.
		if s.Boundary != "" {
			scopes[s.Boundary] = append(scopes[s.Boundary], path)
			if side[s.ID] {
				side[s.Boundary] = true
			}
		}
		for i, next := range s.Next {
			if side[s.ID] {
				side[next] = true
			}
			q := path
			if s.Kind == "parallelGateway" && len(s.Next) > 1 {
				q = append(slices.Clone(path), frame{s.ID, i, len(s.Next)})
			}
			if p.plan.Back(s.ID, next) {
				// A loop runs inside one branch: it may not leave a
				// branch it entered, nor return into one.
				if !slices.Equal(q, entered[next]) {
					return fmt.Errorf("%s: the flow back to %s must stay inside one parallel branch; join the branches before looping back", s.ID, next)
				}
				continue
			}
			scopes[next] = append(scopes[next], q)
		}
	}
	return nil
}

// Correlation returns the key a message must carry to reach this wait.
// Integers use their decimal form so publishers can send either type.
func (m Program) Correlation(s *ir.Step, vars map[string]any) (string, error) {
	v, _, err := m.value(s.Correlation, vars)
	if err != nil {
		return "", fmt.Errorf("%s: correlation key: %w", s.ID, err)
	}
	switch x := v.(type) {
	case string:
		if x != "" {
			return x, nil
		}
	case int64:
		return strconv.FormatInt(x, 10), nil
	}
	return "", fmt.Errorf("%s: missing correlation key %s", s.ID, s.Correlation)
}
