package verify

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/expression"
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

// repeat splits a repeated step: inner keeps what each run does, and the
// step in the plan writes only the collected results.
func (m Program) repeat(s *ir.Step) {
	inner := *s
	inner.MultiInstance = nil
	m.inner[s.ID] = &inner
	s.Form, s.Results, s.Outputs = nil, nil, nil
	if out := s.MultiInstance.OutputCollection; out != "" {
		s.Results = map[string]string{out: "array"}
	}
}

// Body returns what one run of a step does: the step itself unless it
// repeats per item.
func (m Program) Body(s *ir.Step) *ir.Step {
	if inner := m.inner[s.ID]; inner != nil {
		return inner
	}
	return s
}

// Counters a completion condition may read, in Zeebe's and Camunda 7's names.
var loopCounters = []string{"loopCounter", "numberOfInstances", "numberOfActiveInstances", "numberOfCompletedInstances", "numberOfTerminatedInstances",
	"nrOfInstances", "nrOfActiveInstances", "nrOfCompletedInstances"}

func (m Program) validateMultiInstance(s *ir.Step, types map[string]string) error {
	loop, inner := s.MultiInstance, m.inner[s.ID]
	if s.Part && loop.Item != "" && types[loop.Item] == "" {
		return fmt.Errorf("declare %s as a variable: each run of the subprocess gets its item in it", loop.Item)
	}
	if loop.Item != "" && (!instancePath.MatchString(loop.Item) || strings.Contains(loop.Item, ".") || loop.Item == "now" || slices.Contains(loopCounters, loop.Item)) {
		return fmt.Errorf("unsupported multi-instance input element %q", loop.Item)
	}
	if out := loop.OutputCollection; out != "" && (!instancePath.MatchString(out) || !validPath(source(loop.OutputElement)) && !computed(loop.OutputElement)) {
		return fmt.Errorf("multi-instance output needs a variable name and a path to an element, got %q and %q", out, loop.OutputElement)
	}
	// The results of a run live only within it, so they need no process
	// variable of the same name.
	local := maps.Clone(types)
	results := inner.Results
	if inner.Form != nil {
		results = inner.Form
	}
	for k, t := range results {
		if inner.Outputs == nil {
			local[k] = t
		}
	}
	for target, x := range inner.Outputs {
		if t := results[source(x)]; t != "" {
			local[target] = t
		}
	}
	check := *inner
	check.MultiInstance = loop
	if err := checkBinding(&check, local); err != nil {
		return err
	}
	if loop.Item != "" && local[loop.Item] == "" {
		local[loop.Item] = "any"
	}
	if err := m.compute(inner, local); err != nil {
		return err
	}
	if computed(loop.OutputElement) {
		if _, err := m.compile(loop.OutputElement, local); err != nil {
			return fmt.Errorf("output element: %w", err)
		}
	}
	if loop.Item != "" && local[loop.Item] == "any" {
		delete(local, loop.Item)
	}
	if loop.Until != nil {
		for _, k := range loopCounters {
			local[k] = "int"
		}
		test, err := (expression.Compiler{}).CompileCondition(*loop.Until, local)
		if err != nil {
			return fmt.Errorf("completion condition: %w", err)
		}
		m.until[s.ID] = test
	}
	if _, err := loopItems(loop, nil); err != nil {
		// Not one of the simple forms: any FEEL expression giving a list.
		if !loop.Zeebe || !computed(loop.Collection) {
			return err
		}
		x, e := m.compile(loop.Collection, types)
		if e != nil {
			return fmt.Errorf("multi-instance collection: %w", e)
		}
		if t := x.Type(); t != "array" && t != "any" {
			return fmt.Errorf("multi-instance collection is %s, not a list", t)
		}
	}
	return nil
}

// Items lists what a repeated step runs for.
func (m Program) Items(s *ir.Step, vars map[string]any) ([]any, error) {
	if m.exprs[s.MultiInstance.Collection] != nil {
		v, _, err := m.value(s.MultiInstance.Collection, vars)
		items, ok := v.([]any)
		if err == nil && !ok {
			err = fmt.Errorf("multi-instance collection is not a list")
		}
		if err == nil && len(items) > maxTaskInstances {
			err = fmt.Errorf("%s: more than %d items", s.ID, maxTaskInstances)
		}
		return items, err
	}
	items, err := loopItems(s.MultiInstance, vars)
	if err == nil && len(items) > maxTaskInstances {
		err = fmt.Errorf("%s: more than %d items", s.ID, maxTaskInstances)
	}
	return items, err
}

// Local is what run k of a repeated step reads: the variables with its
// item, and its number when the step maps its inputs.
func (m Program) Local(s *ir.Step, vars map[string]any, k int, item any) map[string]any {
	local := maps.Clone(vars)
	if local == nil {
		local = map[string]any{}
	}
	if name := s.MultiInstance.Item; name != "" {
		local[name] = item
	}
	if s.Inputs != nil || s.Part {
		local["loopCounter"] = loopCounter(s, k)
	}
	return local
}

// loopCounter counts from 1 as Zeebe does, or from 0 as Camunda 7 does.
func loopCounter(s *ir.Step, k int) int64 {
	if s.MultiInstance.Zeebe {
		return int64(k) + 1
	}
	return int64(k)
}

// Finish checks what run k returned and picks the element it adds to the
// output collection. It reports whether the step's condition now ends it.
func (m Program) Finish(ctx context.Context, s *ir.Step, local, raw map[string]any, k, items, completed, active int) (element any, end bool, err error) {
	normal, err := Normalize(raw)
	if err != nil {
		return nil, false, err
	}
	out, _ := normal.(map[string]any)
	vars, err := m.merged(m.inner[s.ID], local, out)
	if err != nil {
		return nil, false, err
	}
	if x := s.MultiInstance.OutputElement; x != "" {
		if element, _, err = m.value(x, vars); err != nil {
			return nil, false, fmt.Errorf("%s: output element: %w", s.ID, err)
		}
	}
	if test := m.until[s.ID]; test != nil {
		n, done, running := int64(items), int64(completed), int64(active)
		maps.Copy(vars, map[string]any{"loopCounter": loopCounter(s, k), "numberOfInstances": n, "nrOfInstances": n,
			"numberOfCompletedInstances": done, "nrOfCompletedInstances": done, "numberOfActiveInstances": running, "nrOfActiveInstances": running,
			"numberOfTerminatedInstances": int64(0), "now": m.now})
		if end, err = test.Evaluate(ctx, vars); err != nil {
			return nil, false, fmt.Errorf("%s: completion condition: %w", s.ID, err)
		}
	}
	return element, end, nil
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

type repeated struct {
	duration int64
	output   map[string]any
	incident bool
	raised   *raisedError
	// refused is why a run's output was not accepted. It does not matter
	// when the step was cut short before that.
	refused error
}

func (m Program) runMultiInstance(ctx context.Context, trace *Trace, s *ir.Step, local map[string]any, at int64, mocks map[string]Mock, visits map[string]int, total *int) (repeated, error) {
	var out repeated
	values, err := m.Items(s, local)
	if err != nil {
		return out, err
	}
	if *total+len(values) > 10*maxTaskInstances {
		return out, fmt.Errorf("multi-instance execution limit exceeded")
	}
	*total += len(values)
	inner := m.inner[s.ID]
	type run struct {
		k        int
		vars     map[string]any
		mock     Mock
		incident bool
		inside   *Trace
		exec     Execution
		input    map[string]any
	}
	results := make([]any, len(values))
	begin := func(k int, started int64) (run, error) {
		r := run{k: k, vars: m.Local(s, local, k, values[k])}
		input, assignee, err := m.Input(inner, r.vars)
		if err != nil {
			return r, err
		}
		if s.Part {
			// A repeated subprocess runs its own steps on the same mocks.
			part := m.parts[s.ID]
			part.scenario, part.visits = Case{Mocks: m.scenario.Mocks}, visits
			inside, err := part.run(ctx, m.Known(r.vars), started, mocks)
			if err != nil {
				return r, err
			}
			maps.Copy(visits, inside.visits)
			r.inside, r.mock = &inside, Mock{Seconds: inside.Now - started, Output: inside.Variables, Error: inside.Error}
			r.incident = inside.Incident != "" && inside.Error == ""
		} else if r.mock, err = m.taskMock(s, mocks, visits); err != nil {
			return r, err
		}
		seconds, attempts := r.mock.Seconds, 0
		if s.Kind == "serviceTask" {
			if seconds, attempts, r.incident, err = simulateAttempts(s, r.mock); err != nil {
				return r, err
			}
		}
		if started > math.MaxInt64-seconds {
			return r, fmt.Errorf("clock overflow")
		}
		r.input = input
		r.exec = Execution{Step: s.ID, Kind: s.Kind, Worker: s.Worker, Assignee: assignee, Started: started, Finished: started + seconds, Attempts: attempts}
		return r, nil
	}
	record := func(r run) {
		trace.Executions = append(trace.Executions, r.exec)
		trace.Inputs[s.ID] = r.input
		trace.TaskVisits = append(trace.TaskVisits, TaskVisit{Step: s.ID, Input: r.input})
		if in := r.inside; in != nil {
			ran := cutRuns(in.Executions, r.exec.Finished)
			if !r.exec.Interrupted {
				ran = in.Executions
			}
			trace.Executions = append(trace.Executions, ran...)
			trace.Flows, trace.Decisions = append(trace.Flows, in.Flows...), append(trace.Decisions, in.Decisions...)
			trace.Missing = append(trace.Missing, in.Missing...)
			if trace.inner == nil {
				trace.inner = map[string]bool{}
			}
			maps.Copy(trace.inner, in.inner)
			part := m.parts[s.ID]
			for _, e := range ran {
				trace.inner[e.Step] = true
				if n := part.nodes[e.Step]; n != nil {
					for sc := n.Scope; sc != ""; sc = part.scopeMap[sc].Parent {
						trace.inner[sc] = true
					}
				}
			}
		}
	}
	completed := 0
	// settle applies the end of one run; true ends the whole step there.
	settle := func(r *run, active int) (bool, error) {
		out.duration = r.exec.Finished - at
		if r.incident {
			out.incident, r.exec.Interrupted = true, true
			return true, nil
		}
		if r.mock.Error != "" {
			out.raised = &raisedError{r.mock.Error, r.mock.ErrorMessage, r.mock.Output}
			r.exec.Interrupted = true
			return true, nil
		}
		completed++
		raw := r.mock.Output
		if s.Kind == "callActivity" {
			raw = m.ChildOutput(s, raw)
		}
		element, end, err := m.Finish(ctx, s, r.vars, raw, r.k, len(values), completed, active)
		results[r.k] = element
		if err != nil {
			out.refused = err
			return true, nil
		}
		return end, nil
	}
	if s.MultiInstance.Sequential {
		clock := at
		for k := range values {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			r, err := begin(k, clock)
			if err != nil {
				return out, err
			}
			end, err := settle(&r, 0)
			if err != nil {
				return out, err
			}
			clock = r.exec.Finished
			record(r)
			if end {
				break
			}
		}
	} else {
		runs := make([]run, len(values))
		for k := range values {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			if runs[k], err = begin(k, at); err != nil {
				return out, err
			}
		}
		order := make([]int, len(runs))
		for k := range order {
			order[k] = k
		}
		slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(runs[a].exec.Finished, runs[b].exec.Finished) })
		for n, k := range order {
			end, err := settle(&runs[k], len(runs)-n-1)
			if err != nil {
				return out, err
			}
			if end {
				// The step ends here: what still runs is dropped.
				for _, other := range order[n+1:] {
					runs[other].exec.Finished = runs[k].exec.Finished
					runs[other].exec.Interrupted = true
				}
				break
			}
		}
		for _, r := range runs {
			record(r)
		}
	}
	if name := s.MultiInstance.OutputCollection; name != "" {
		out.output = map[string]any{name: results}
	}
	return out, nil
}

// cutRuns drops the runs that had not started when their step was cut and
// interrupts those still running.
func cutRuns(runs []Execution, at int64) []Execution {
	var out []Execution
	for _, r := range runs {
		if r.Started >= at {
			continue
		}
		if r.Finished > at {
			r.Finished, r.Interrupted = at, true
		}
		out = append(out, r)
	}
	return out
}

func (m Program) taskMock(s *ir.Step, mocks map[string]Mock, visits map[string]int) (Mock, error) {
	key := s.ID
	switch s.Kind {
	case "serviceTask", "callActivity":
		// A called process is mocked by its ID, as a job is by its worker.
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
	if (s.Kind == "serviceTask" || s.Kind == "callActivity") && m.nodeDefault(s.ID, mocks) {
		mock = mocks[s.ID]
	}
	if override, ok := m.scenario.Mocks[s.ID]; ok {
		mock = override
	}
	if s.Kind != "message" && len(mock.Visits) > 0 {
		n := visits[key]
		visits[key]++
		if n < len(mock.Visits) {
			mock.Seconds, mock.Output, mock.Error = mock.Visits[n].Seconds, mock.Visits[n].Output, mock.Visits[n].Error
		}
	}
	return mock, nil
}
