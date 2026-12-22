package workflow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/bpmn"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/expression"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/feel"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
	"gopkg.in/yaml.v3"
)

// forEach reads {in | count, as, sequential, until, collect: {into, from}}.
func forEach(n *yaml.Node, lang string) (*ir.MultiInstance, error) {
	f, err := mapping(n, "forEach", "in", "count", "as", "sequential", "until", "collect")
	if err != nil {
		return nil, err
	}
	loop := &ir.MultiInstance{Zeebe: true}
	expr := func(x *yaml.Node) string {
		if v := strings.TrimSpace(x.Value); !strings.HasPrefix(v, "=") {
			return "= " + v
		} else {
			return v
		}
	}
	if (f["in"] == nil) == (f["count"] == nil) {
		return nil, fmt.Errorf("forEach needs in or count")
	}
	if x := f["in"]; x != nil {
		if !isString(x) {
			return nil, fmt.Errorf("forEach in must name an array")
		}
		loop.Collection = expr(x)
	}
	if x := f["count"]; x != nil {
		if x.Kind != yaml.ScalarNode || x.Value == "" {
			return nil, fmt.Errorf("forEach count must be a number or a variable")
		}
		loop.Cardinality = expr(x)
	}
	if x := f["as"]; x != nil {
		if !isString(x) || loop.Collection == "" {
			return nil, fmt.Errorf("forEach as names the item of in")
		}
		loop.Item = x.Value
	}
	if x := f["sequential"]; x != nil {
		if x.Tag != "!!bool" {
			return nil, fmt.Errorf("forEach sequential must be a boolean")
		}
		loop.Sequential = strings.EqualFold(x.Value, "true")
	}
	if x := f["until"]; x != nil {
		if !isString(x) {
			return nil, fmt.Errorf("forEach until must be a condition")
		}
		loop.Until = &expression.Expression{Language: lang, Source: x.Value, Line: x.Line, Column: x.Column}
	}
	if x := f["collect"]; x != nil {
		c, err := mapping(x, "collect", "into", "from")
		if err != nil {
			return nil, err
		}
		if !isString(c["into"]) || !isString(c["from"]) {
			return nil, fmt.Errorf("collect needs into and from")
		}
		loop.OutputCollection, loop.OutputElement = c["into"].Value, c["from"].Value
	}
	return loop, nil
}

// catches adds an error boundary for each entry, named <step>.catch.<code>,
// or <step>.catch for the one without a code, which takes any error.
func catches(g *ir.Workflow, step ir.Step, n *yaml.Node) error {
	if !step.Activity() || n.Kind != yaml.SequenceNode || len(n.Content) == 0 {
		return fmt.Errorf("catch requires job, human or call and a nonempty list")
	}
	for i, item := range n.Content {
		f, err := mapping(item, "catch", "error", "next", "outputs", "results")
		if err != nil {
			return err
		}
		b := ir.Step{ID: step.ID + ".catch", Kind: "boundaryError", AttachedTo: step.ID}
		if x := f["error"]; x != nil {
			if !isString(x) {
				return fmt.Errorf("catch %d: invalid error", i)
			}
			b.Error = x.Value
			b.ID += "." + x.Value
		}
		if !isString(f["next"]) {
			return fmt.Errorf("catch %d requires next", i)
		}
		if x := f["outputs"]; x != nil {
			if b.Outputs, err = declarations(x); err != nil {
				return err
			}
			b.Results = map[string]string{}
			for _, source := range b.Outputs {
				if source == "errorCode" || source == "errorMessage" {
					b.Results[source] = "string"
				}
			}
		}
		if x := f["results"]; x != nil {
			more, err := declarations(x)
			if err != nil {
				return err
			}
			if b.Results == nil {
				b.Results = map[string]string{}
			}
			for k, v := range more {
				b.Results[k] = v
			}
		}
		g.Nodes = append(g.Nodes, b)
		g.Edges = append(g.Edges, ir.Edge{ID: b.ID + ".next", Source: b.ID, Target: f["next"].Value})
	}
	return nil
}

func aiTask(n *yaml.Node) (*ir.AI, error) {
	var v any
	if err := n.Decode(&v); err != nil {
		return nil, fmt.Errorf("ai: %w", err)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("ai: %w", err)
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	a := &ir.AI{}
	if err := d.Decode(a); err != nil {
		return nil, fmt.Errorf("ai: %w", err)
	}
	return a, nil
}

// timing reads when a timer fires: seconds, after (a duration such as
// PT1H or a FEEL expression) or until (a date and time, or FEEL).
func timing(s *ir.Step, f fields) error {
	given := 0
	for _, key := range []string{"seconds", "after", "until"} {
		if f[key] != nil {
			given++
		}
	}
	if given != 1 {
		return fmt.Errorf("a timer needs one of seconds, after and until")
	}
	if v := f["seconds"]; v != nil {
		n, err := strconv.ParseInt(v.Value, 10, 32)
		if err != nil || n <= 0 || v.Tag != "!!int" {
			return fmt.Errorf("expected positive timer seconds")
		}
		s.Seconds = n
		return nil
	}
	if v := f["after"]; v != nil {
		if !isString(v) {
			return fmt.Errorf("after must be a duration such as PT1H or an expression starting with =")
		}
		if s.After = strings.TrimSpace(v.Value); strings.HasPrefix(s.After, "=") {
			return nil
		}
		var err error
		s.Seconds, _, err = bpmn.Timer(s.After, false)
		s.After = ""
		return err
	}
	// YAML reads an unquoted date as a timestamp, not as text.
	v := f["until"]
	if v.Kind != yaml.ScalarNode || strings.TrimSpace(v.Value) == "" {
		return fmt.Errorf("until must be a date and time or an expression starting with =")
	}
	if s.At = strings.TrimSpace(v.Value); strings.HasPrefix(s.At, "=") {
		return nil
	}
	_, err := feel.ParseTime(s.At)
	return err
}

// events reads what only some steps take: schedule on the start, signal on
// message, send and end, terminate and compensate on end, undo on work and
// of on compensate.
func events(s *ir.Step, f fields) error {
	if v := f["schedule"]; v != nil {
		if s.Kind != "startEvent" || v.Kind != yaml.ScalarNode || strings.TrimSpace(v.Value) == "" {
			return fmt.Errorf("schedule belongs to the start: a cron expression, a cycle such as R/P1D or a date")
		}
		s.Schedule = strings.TrimSpace(v.Value)
	}
	if v := f["signal"]; v != nil || s.Kind == "throwSignal" {
		if s.Kind != "message" && s.Kind != "throwSignal" && s.Kind != "endEvent" || !isString(v) {
			return fmt.Errorf("signal names what a send or end step sends, or a message step waits for")
		}
		if f["message"] != nil || f["correlation"] != nil {
			return fmt.Errorf("a signal has no message name and no correlation")
		}
		s.Signal, s.Message = true, v.Value
	}
	if v := f["terminate"]; v != nil {
		if s.Kind != "endEvent" || v.Tag != "!!bool" {
			return fmt.Errorf("terminate is true or false on an end")
		}
		s.Terminate = strings.EqualFold(v.Value, "true")
	}
	if v := f["undo"]; v != nil {
		if !s.Activity() || !isString(v) {
			return fmt.Errorf("undo names the step that undoes a job, human or call")
		}
		s.Compensate = v.Value
	}
	if v := f["of"]; v != nil {
		if s.Kind != "compensate" || !isString(v) {
			return fmt.Errorf("of names the step a compensate step undoes")
		}
		s.Undo = v.Value
	}
	if v := f["compensate"]; v != nil {
		if s.Kind != "endEvent" {
			return fmt.Errorf("compensate belongs to an end; elsewhere use type compensate")
		}
		switch {
		case v.Tag == "!!bool":
			s.Compensates = strings.EqualFold(v.Value, "true")
		case isString(v):
			s.Compensates, s.Undo = true, v.Value
		default:
			return fmt.Errorf("compensate is true or the step to undo")
		}
	}
	doing := 0
	for _, on := range []bool{s.Signal, s.Terminate, s.Compensates, f["error"] != nil} {
		if on {
			doing++
		}
	}
	if s.Kind == "endEvent" && doing > 1 {
		return fmt.Errorf("an end does one of error, signal, terminate and compensate")
	}
	return nil
}
