package verify

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
)

const maxTaskInstances = 1000

var (
	instancePath  = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9]*(\.[a-zA-Z_][a-zA-Z_0-9]*)*$`)
	instanceRange = regexp.MustCompile(`^for\s+([a-zA-Z_][a-zA-Z_0-9]*)\s+in\s+(-?[0-9]+)\s*\.\.\s*(-?[0-9]+)\s+return\s+([a-zA-Z_][a-zA-Z_0-9]*)$`)
)

func loopExpression(loop *ir.MultiInstance, expr string) string {
	if loop.Zeebe {
		if !strings.HasPrefix(expr, "=") {
			return ""
		}
		return source(expr)
	}
	if inner, ok := strings.CutPrefix(expr, "${"); ok && strings.HasSuffix(inner, "}") {
		return strings.TrimSpace(strings.TrimSuffix(inner, "}"))
	}
	return expr
}

func (m Program) validateMultiInstance(s *ir.Step) error {
	loop := s.MultiInstance
	if s.Scope != "" || s.Boundary != "" || len(m.events[m.plan.Process]) != 0 || len(m.events[s.ID]) != 0 ||
		s.Outputs != nil || s.Results != nil || s.Form != nil {
		return fmt.Errorf("unsupported multi-instance with subprocess scope, events or output bindings")
	}
	if loop.Item != "" && (!instancePath.MatchString(loop.Item) || strings.Contains(loop.Item, ".") || loop.Item == "now") {
		return fmt.Errorf("unsupported multi-instance input element %q", loop.Item)
	}
	_, err := loopItems(loop, nil)
	return err
}

// A nil variable map checks the supported expression profile at compile time.
func loopItems(loop *ir.MultiInstance, vars map[string]any) ([]any, error) {
	if loop.Cardinality != "" {
		expr := loopExpression(loop, loop.Cardinality)
		n, err := strconv.ParseInt(expr, 10, 64)
		if err != nil && instancePath.MatchString(expr) {
			if vars == nil {
				return nil, nil
			}
			v, _ := lookup(vars, expr)
			var ok bool
			n, ok = v.(int64)
			if !ok {
				return nil, fmt.Errorf("multi-instance cardinality %q needs an integer", expr)
			}
		} else if err != nil {
			return nil, fmt.Errorf("unsupported multi-instance cardinality %q", expr)
		}
		if n < 0 || n > maxTaskInstances {
			return nil, fmt.Errorf("multi-instance cardinality outside 0–%d", maxTaskInstances)
		}
		return make([]any, n), nil
	}
	expr := loopExpression(loop, loop.Collection)
	if instancePath.MatchString(expr) {
		if vars == nil {
			return nil, nil
		}
		v, _ := lookup(vars, expr)
		values, ok := v.([]any)
		if !ok {
			return nil, fmt.Errorf("multi-instance collection %q needs an array", expr)
		}
		return values, nil
	}
	if loop.Zeebe && strings.HasPrefix(expr, "[") && json.Valid([]byte(expr)) {
		var values []any
		decoder := json.NewDecoder(strings.NewReader(expr))
		decoder.UseNumber()
		if err := decoder.Decode(&values); err != nil {
			return nil, err
		}
		normalized, err := Normalize(values)
		if err != nil {
			return nil, fmt.Errorf("unsupported multi-instance list: %w", err)
		}
		return normalized.([]any), nil
	}
	if parts := instanceRange.FindStringSubmatch(expr); loop.Zeebe && parts != nil && parts[1] == parts[4] {
		a, e1 := strconv.ParseInt(parts[2], 10, 64)
		b, e2 := strconv.ParseInt(parts[3], 10, 64)
		if e1 != nil || e2 != nil || b < a || uint64(b)-uint64(a) >= maxTaskInstances {
			return nil, fmt.Errorf("unsupported multi-instance range %q", expr)
		}
		values := make([]any, b-a+1)
		for i := range values {
			values[i] = a + int64(i)
		}
		return values, nil
	}
	return nil, fmt.Errorf("unsupported multi-instance collection %q", loop.Collection)
}

func (m Program) runMultiInstance(ctx context.Context, trace *Trace, s *ir.Step, local map[string]any, at int64, mocks map[string]Mock, visits map[string]int, total *int) (int64, error) {
	values, err := loopItems(s.MultiInstance, local)
	if err != nil {
		return 0, err
	}
	if len(values) > maxTaskInstances || *total+len(values) > 10*maxTaskInstances {
		return 0, fmt.Errorf("multi-instance execution limit exceeded")
	}
	*total += len(values)
	var duration int64
	for _, value := range values {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		vars := maps.Clone(local)
		if item := s.MultiInstance.Item; item != "" {
			vars[item] = value
		}
		input, assignee, err := Input(s, vars)
		if err != nil {
			return 0, err
		}
		mock, err := m.taskMock(s, mocks, visits)
		if err != nil {
			return 0, err
		}
		if len(mock.Output) > 0 || len(mock.Failures) > 0 {
			return 0, fmt.Errorf("unsupported multi-instance mock outputs or retry failures")
		}
		started := at
		if s.MultiInstance.Sequential {
			if at > math.MaxInt64-duration {
				return 0, fmt.Errorf("clock overflow")
			}
			started += duration
		}
		if started > math.MaxInt64-mock.Seconds || s.MultiInstance.Sequential && duration > math.MaxInt64-mock.Seconds {
			return 0, fmt.Errorf("clock overflow")
		}
		attempts := 0
		if s.Kind == "serviceTask" {
			attempts = 1
		}
		trace.Executions = append(trace.Executions, Execution{Step: s.ID, Kind: s.Kind, Worker: s.Worker, Assignee: assignee, Started: started, Finished: started + mock.Seconds, Attempts: attempts})
		trace.Inputs[s.ID] = input
		trace.TaskVisits = append(trace.TaskVisits, TaskVisit{Step: s.ID, Input: input})
		if s.MultiInstance.Sequential {
			duration += mock.Seconds
		} else {
			duration = max(duration, mock.Seconds)
		}
	}
	return duration, nil
}

func (m Program) taskMock(s *ir.Step, mocks map[string]Mock, visits map[string]int) (Mock, error) {
	key := s.ID
	switch s.Kind {
	case "serviceTask":
		key = s.Worker
		if _, ok := mocks[key]; !ok && !m.hasMock(s.ID) && !m.nodeDefault(s.ID, mocks) || key == "" {
			return Mock{}, fmt.Errorf("%s: %w for %q", s.ID, ErrMissingMock, s.Worker)
		}
	case "message":
		// A message mock says when it arrives and what it carries.
		key = s.Message
		if _, ok := mocks[key]; !ok {
			return Mock{}, fmt.Errorf("%s: %w for message %q", s.ID, ErrMissingMock, s.Message)
		}
	}
	mock := mocks[key]
	if s.Kind == "serviceTask" && m.nodeDefault(s.ID, mocks) {
		mock = mocks[s.ID]
	}
	if override, ok := m.scenario.Mocks[s.ID]; ok {
		mock = override
	}
	if s.Kind != "message" && len(mock.Visits) > 0 {
		n := visits[key]
		visits[key]++
		if n < len(mock.Visits) {
			mock.Seconds, mock.Output = mock.Visits[n].Seconds, mock.Visits[n].Output
		}
	}
	return mock, nil
}
