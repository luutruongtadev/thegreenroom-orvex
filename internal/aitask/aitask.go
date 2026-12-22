// Package aitask turns a declared AI task into a model call and checks the
// answer. It does not talk to the network or the engine.
package aitask

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
)

var placeholder = regexp.MustCompile(`\{\{([^{}]*)\}\}`)
var path = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*(\.[a-zA-Z_][a-zA-Z0-9_]*)*$`)

// Paths lists the variables a template reads.
func Paths(template string) ([]string, error) {
	var out []string
	for _, m := range placeholder.FindAllStringSubmatch(template, -1) {
		p := strings.TrimSpace(m[1])
		if !path.MatchString(p) {
			return nil, fmt.Errorf("{{%s}}: expected a variable path such as {{order.id}}", m[1])
		}
		out = append(out, p)
	}
	return out, nil
}

// Render fills a template. Text goes in as it is, other values as JSON. A
// missing variable is an error: a prompt with a hole in it misleads.
func Render(template string, vars map[string]any) (string, error) {
	var failed error
	out := placeholder.ReplaceAllStringFunc(template, func(m string) string {
		p := strings.TrimSpace(m[2 : len(m)-2])
		var v any = vars
		for _, part := range strings.Split(p, ".") {
			obj, _ := v.(map[string]any)
			var ok bool
			if v, ok = obj[part]; !ok {
				if failed == nil {
					failed = fmt.Errorf("prompt variable %s is missing", p)
				}
				return ""
			}
		}
		if s, ok := v.(string); ok {
			return s
		}
		raw, err := json.Marshal(v)
		if err != nil {
			failed = err
		}
		return string(raw)
	})
	return out, failed
}

var jsonTypes = map[string]string{"string": "string", "int": "integer", "number": "number", "bool": "boolean", "array": "array", "object": "object"}

// Schema is the JSON schema of the answer. strict reports whether it fits
// the strict mode of OpenAI-compatible servers, which wants every nested
// shape spelled out.
func Schema(results map[string]string, fields map[string]ir.AIField) (schema map[string]any, strict bool) {
	props := map[string]any{}
	strict = true
	for k, t := range results {
		p := map[string]any{"type": jsonTypes[t]}
		if t == "array" || t == "object" {
			strict = false
		}
		f := fields[k]
		if f.Description != "" {
			p["description"] = f.Description
		}
		if len(f.Enum) > 0 {
			p["enum"] = f.Enum
		}
		if f.Min != nil {
			p["minimum"] = *f.Min
		}
		if f.Max != nil {
			p["maximum"] = *f.Max
		}
		if f.MaxLength > 0 {
			// Strict mode does not know maxLength.
			strict = false
			p["maxLength"] = f.MaxLength
		}
		props[k] = p
	}
	return map[string]any{"type": "object", "properties": props, "required": slices.Sorted(maps.Keys(results)), "additionalProperties": false}, strict
}

// Parse reads the model's answer as one JSON object and checks it against
// the declared results and their limits. The error is written for the
// model to act on.
func Parse(text string, results map[string]string, fields map[string]ir.AIField) (map[string]any, error) {
	text = strings.TrimSpace(text)
	if inner, ok := strings.CutPrefix(text, "```"); ok {
		inner = strings.TrimPrefix(inner, "json")
		text = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(inner), "```"))
	}
	d := json.NewDecoder(bytes.NewReader([]byte(text)))
	d.UseNumber()
	var raw map[string]any
	if err := d.Decode(&raw); err != nil || raw == nil {
		return nil, fmt.Errorf("the answer is not one JSON object")
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, fmt.Errorf("the answer has text after the JSON object")
	}
	out := map[string]any{}
	for k, v := range raw {
		if results[k] == "" {
			return nil, fmt.Errorf("unexpected field %q", k)
		}
		n, err := whole(v)
		if err != nil {
			return nil, fmt.Errorf("field %q: %w", k, err)
		}
		out[k] = n
	}
	for _, k := range slices.Sorted(maps.Keys(results)) {
		v, ok := out[k]
		if !ok {
			return nil, fmt.Errorf("missing field %q", k)
		}
		if err := CheckField(k, v, results[k], fields[k]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// CheckField checks one value against its declared type and limits.
func CheckField(name string, v any, kind string, f ir.AIField) error {
	ok := false
	switch x := v.(type) {
	case string:
		ok = kind == "string"
		if ok && f.MaxLength > 0 && len([]rune(x)) > f.MaxLength {
			return fmt.Errorf("field %q is longer than %d characters", name, f.MaxLength)
		}
	case int64:
		ok = kind == "int" || kind == "number"
		if ok && (f.Min != nil && x < *f.Min || f.Max != nil && x > *f.Max) {
			return fmt.Errorf("field %q: %d is out of range", name, x)
		}
	case float64:
		ok = kind == "number"
		if ok && (f.Min != nil && x < float64(*f.Min) || f.Max != nil && x > float64(*f.Max)) {
			return fmt.Errorf("field %q: %v is out of range", name, x)
		}
	case bool:
		ok = kind == "bool"
	case []any:
		ok = kind == "array"
	case map[string]any:
		ok = kind == "object"
	}
	if !ok {
		return fmt.Errorf("field %q must be a %s", name, jsonTypes[kind])
	}
	if len(f.Enum) > 0 && !slices.ContainsFunc(f.Enum, func(e any) bool { return same(e, v) }) {
		raw, _ := json.Marshal(f.Enum)
		return fmt.Errorf("field %q must be one of %s", name, raw)
	}
	return nil
}

func same(a, b any) bool {
	x, err := whole(a)
	return err == nil && x == b
}

// whole turns JSON numbers into the engine's: int64 when whole, or float64.
func whole(v any) (any, error) {
	switch x := v.(type) {
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n, nil
		}
		f, err := x.Float64()
		if err != nil {
			return nil, fmt.Errorf("%s is out of range", x)
		}
		return whole(f)
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1<<53 {
			return int64(x), nil
		}
		return x, nil
	case int:
		return int64(x), nil
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			n, err := whole(e)
			if err != nil {
				return nil, err
			}
			out[i] = n
		}
		return out, nil
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			n, err := whole(e)
			if err != nil {
				return nil, err
			}
			out[k] = n
		}
		return out, nil
	}
	return v, nil
}
