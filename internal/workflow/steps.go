package workflow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/expression"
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
