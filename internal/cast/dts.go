package cast

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Declaration is the TypeScript signature of a tool as code calls it:
// connector.tool(args): Promise<result>.
func Declaration(connector string, t Tool) string {
	var b strings.Builder
	if d := strings.TrimSpace(t.Description); d != "" {
		b.WriteString("/** " + strings.ReplaceAll(d, "*/", "* /") + " */\n")
	}
	args := tsType(t.InputSchema, 0)
	if args == "unknown" {
		args = "{}"
	}
	result := "unknown"
	if len(t.OutputSchema) > 0 {
		result = tsType(t.OutputSchema, 0)
	}
	fmt.Fprintf(&b, "%s%s(args: %s): Promise<%s>", connector, member(t.Name), args, result)
	if hint, _ := t.Annotations["destructiveHint"].(bool); hint {
		b.WriteString(" // changes data")
	}
	return b.String()
}

// member is how code reaches a property: .name or ["name"].
func member(name string) string {
	if identifier.MatchString(name) {
		return "." + name
	}
	q, _ := json.Marshal(name)
	return "[" + string(q) + "]"
}

// tsType turns a JSON Schema into a TypeScript type, as far as it can.
func tsType(raw json.RawMessage, depth int) string {
	if len(raw) == 0 || depth > 6 {
		return "unknown"
	}
	var s struct {
		Type                 any                        `json:"type"`
		Enum                 []any                      `json:"enum"`
		Const                any                        `json:"const"`
		Properties           map[string]json.RawMessage `json:"properties"`
		Required             []string                   `json:"required"`
		Items                json.RawMessage            `json:"items"`
		AdditionalProperties json.RawMessage            `json:"additionalProperties"`
		AnyOf                []json.RawMessage          `json:"anyOf"`
		OneOf                []json.RawMessage          `json:"oneOf"`
		Description          string                     `json:"description"`
	}
	if json.Unmarshal(raw, &s) != nil {
		return "unknown"
	}
	if s.Const != nil {
		c, _ := json.Marshal(s.Const)
		return string(c)
	}
	if len(s.Enum) > 0 {
		var parts []string
		for _, e := range s.Enum {
			c, _ := json.Marshal(e)
			parts = append(parts, string(c))
		}
		return strings.Join(parts, " | ")
	}
	if alts := append(s.AnyOf, s.OneOf...); len(alts) > 0 {
		var parts []string
		for _, a := range alts {
			parts = append(parts, tsType(a, depth+1))
		}
		return strings.Join(parts, " | ")
	}
	switch t := s.Type.(type) {
	case []any:
		var parts []string
		for _, x := range t {
			one, _ := json.Marshal(map[string]any{"type": x})
			parts = append(parts, tsType(one, depth+1))
		}
		return strings.Join(parts, " | ")
	case string:
		switch t {
		case "string":
			return "string"
		case "number", "integer":
			return "number"
		case "boolean":
			return "boolean"
		case "null":
			return "null"
		case "array":
			item := tsType(s.Items, depth+1)
			if strings.ContainsAny(item, "| ") {
				item = "(" + item + ")"
			}
			return item + "[]"
		}
	}
	if len(s.Properties) == 0 {
		if len(s.AdditionalProperties) > 0 && string(s.AdditionalProperties) != "false" && string(s.AdditionalProperties) != "true" {
			return "Record<string, " + tsType(s.AdditionalProperties, depth+1) + ">"
		}
		if s.Type == "object" {
			return "Record<string, unknown>"
		}
		return "unknown"
	}
	required := map[string]bool{}
	for _, r := range s.Required {
		required[r] = true
	}
	names := make([]string, 0, len(s.Properties))
	for n := range s.Properties {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		if required[names[i]] != required[names[j]] {
			return required[names[i]]
		}
		return names[i] < names[j]
	})
	var fields []string
	for _, n := range names {
		key := n
		if !identifier.MatchString(n) {
			q, _ := json.Marshal(n)
			key = string(q)
		}
		opt := "?"
		if required[n] {
			opt = ""
		}
		field := key + opt + ": " + tsType(s.Properties[n], depth+1)
		var p struct {
			Description string `json:"description"`
		}
		if json.Unmarshal(s.Properties[n], &p) == nil && p.Description != "" && depth == 0 {
			field += " /* " + strings.ReplaceAll(firstLine(p.Description, 100), "*/", "* /") + " */"
		}
		fields = append(fields, field)
	}
	return "{ " + strings.Join(fields, "; ") + " }"
}

// firstLine shortens text to its first line, at most n bytes.
func firstLine(s string, n int) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if len(s) > n {
		s = s[:n] + "…"
	}
	return s
}
