// Package dmn reads DMN decision tables and translates them into the rule
// tables that Verify and the engine already run. Only a decision table
// over variable paths with literal outputs is supported: no DRG
// dependencies, literal expressions or FEEL functions.
package dmn

import (
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/expression"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/feel"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
)

type Decision struct {
	ID, Name string
	// Hit is FIRST or UNIQUE.
	Hit     string
	Inputs  []Input
	Outputs []Output
	Rules   []Row
}
type Input struct{ Path, Type string }
type Output struct{ Name, Type string }
type Row struct {
	ID              string
	Entries, Values []string
}

type text struct {
	Text string `xml:"text"`
}
type document struct {
	XMLName   xml.Name
	Decisions []struct {
		ID       string   `xml:"id,attr"`
		Name     string   `xml:"name,attr"`
		Required []string `xml:"informationRequirement"`
		Literal  []string `xml:"literalExpression"`
		Table    []struct {
			Hit    string `xml:"hitPolicy,attr"`
			Inputs []struct {
				Expression struct {
					Type string `xml:"typeRef,attr"`
					text
				} `xml:"inputExpression"`
			} `xml:"input"`
			Outputs []struct {
				Name string `xml:"name,attr"`
				Type string `xml:"typeRef,attr"`
			} `xml:"output"`
			Rules []struct {
				ID      string `xml:"id,attr"`
				Entries []text `xml:"inputEntry"`
				Values  []text `xml:"outputEntry"`
			} `xml:"rule"`
		} `xml:"decisionTable"`
	} `xml:"decision"`
}

var path = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*(\.[a-zA-Z_][a-zA-Z0-9_]*)*$`)

// Parse reads the decisions of one DMN document by ID.
func Parse(r io.Reader) (map[string]Decision, error) {
	var doc document
	if err := xml.NewDecoder(io.LimitReader(r, 4<<20)).Decode(&doc); err != nil {
		return nil, fmt.Errorf("invalid DMN: %w", err)
	}
	if doc.XMLName.Local != "definitions" || !strings.Contains(strings.ToUpper(doc.XMLName.Space), "DMN") {
		return nil, fmt.Errorf("expected DMN definitions")
	}
	out := map[string]Decision{}
	for _, d := range doc.Decisions {
		if d.ID == "" || out[d.ID].ID != "" {
			return nil, fmt.Errorf("decision without id or duplicate %q", d.ID)
		}
		if len(d.Required) > 0 || len(d.Literal) > 0 || len(d.Table) != 1 {
			return nil, fmt.Errorf("%s: only a single decision table without required decisions is supported", d.ID)
		}
		t := d.Table[0]
		dec := Decision{ID: d.ID, Name: d.Name, Hit: strings.ToUpper(strings.TrimSpace(t.Hit))}
		if dec.Hit == "" {
			dec.Hit = "UNIQUE"
		}
		if dec.Hit != "UNIQUE" && dec.Hit != "FIRST" {
			return nil, fmt.Errorf("%s: hit policy %s is not supported, use UNIQUE or FIRST", d.ID, dec.Hit)
		}
		for i, in := range t.Inputs {
			p := strings.TrimSpace(in.Expression.Text)
			if p == "" || len(p) > 1000 {
				return nil, fmt.Errorf("%s: input %d needs a variable or an expression", d.ID, i+1)
			}
			dec.Inputs = append(dec.Inputs, Input{p, in.Expression.Type})
		}
		if len(t.Outputs) == 0 {
			return nil, fmt.Errorf("%s: a decision table needs an output", d.ID)
		}
		for i, o := range t.Outputs {
			kind, err := typeOf(o.Type)
			if err != nil {
				return nil, fmt.Errorf("%s: output %d: %w", d.ID, i+1, err)
			}
			name := strings.TrimSpace(o.Name)
			if name == "" && len(t.Outputs) > 1 || name != "" && !path.MatchString(name) || strings.Contains(name, ".") {
				return nil, fmt.Errorf("%s: output %d needs a simple name", d.ID, i+1)
			}
			dec.Outputs = append(dec.Outputs, Output{name, kind})
		}
		for i, r := range t.Rules {
			if len(r.Entries) != len(dec.Inputs) || len(r.Values) != len(dec.Outputs) {
				return nil, fmt.Errorf("%s: rule %d needs one entry per input and output", d.ID, i+1)
			}
			row := Row{ID: r.ID}
			for _, e := range r.Entries {
				row.Entries = append(row.Entries, strings.TrimSpace(e.Text))
			}
			for _, v := range r.Values {
				row.Values = append(row.Values, strings.TrimSpace(v.Text))
			}
			dec.Rules = append(dec.Rules, row)
		}
		// DMN has one number type. An output is whole unless a rule says
		// otherwise.
		for i, o := range t.Outputs {
			kind := strings.ToLower(strings.TrimSpace(o.Type))
			fraction := kind == "double" || kind == "decimal"
			for _, r := range dec.Rules {
				if v, err := literal(r.Values[i]); err == nil && kind == "number" {
					_, whole := v.(int64)
					fraction = fraction || !whole
				}
			}
			if fraction {
				dec.Outputs[i].Type = "number"
			}
		}
		if len(dec.Rules) == 0 {
			return nil, fmt.Errorf("%s: a decision table needs a rule", d.ID)
		}
		out[d.ID] = dec
	}
	return out, nil
}

func typeOf(t string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "string":
		return "string", nil
	case "integer", "int", "long", "number", "double", "decimal":
		return "int", nil
	case "date", "datetime", "dateandtime":
		return "string", nil
	case "boolean":
		return "bool", nil
	}
	return "", fmt.Errorf("type %q is not supported, use string, number, date or boolean", t)
}

// Table translates the rows into conditions and literal results. Input
// entries become CEL conditions on the input paths, whose declared types
// the literals they compare with must match.
func (d Decision) Table(types map[string]string) ([]ir.Rule, error) {
	for i, in := range d.Inputs {
		t := types[in.Path]
		if t == "" && !path.MatchString(in.Path) {
			continue // an expression, checked with the rules
		}
		if t == "" {
			return nil, fmt.Errorf("%s input %d: undeclared variable %s", d.ID, i+1, in.Path)
		}
		if in.Type != "" {
			if want, err := typeOf(in.Type); err != nil || want != t && !(want == "int" && t == "number") {
				return nil, fmt.Errorf("%s input %d: %s is %s, the table expects %s", d.ID, i+1, in.Path, t, in.Type)
			}
		}
	}
	rules := []ir.Rule{}
	for i, r := range d.Rules {
		var parts []string
		language := "cel"
		for j, entry := range r.Entries {
			test, err := unary(d.Inputs[j].Path, types[d.Inputs[j].Path], entry)
			if err != nil {
				// Beyond the simple tests, the whole rule runs as FEEL.
				if language, parts, err = "feel", nil, d.feel(r, types); err != nil {
					return nil, fmt.Errorf("%s rule %d: %w", d.ID, i+1, err)
				}
				for k, e := range r.Entries {
					if t := inFEEL(d.Inputs[k], e); t != "" {
						parts = append(parts, t)
					}
				}
				break
			}
			if test != "" {
				parts = append(parts, "("+test+")")
			}
		}
		rule := ir.Rule{ID: r.ID, Then: map[string]any{}}
		if len(parts) > 0 {
			rule.When = &expression.Expression{Language: language, Source: strings.Join(parts, map[string]string{"cel": " && ", "feel": " and "}[language])}
		}
		for j, raw := range r.Values {
			v, err := literal(raw)
			if err != nil {
				return nil, fmt.Errorf("%s rule %d output %d: %w", d.ID, i+1, j+1, err)
			}
			rule.Then[d.Outputs[j].Key()] = v
		}
		rules = append(rules, rule)
	}
	return rules, nil
}

// inFEEL writes one entry as a FEEL condition on its input.
func inFEEL(in Input, entry string) string {
	if entry == "" || entry == "-" {
		return ""
	}
	value := in.Path
	if strings.HasPrefix(strings.ToLower(in.Type), "date") {
		// Dates are stored as text.
		if value = "date(" + in.Path + ")"; strings.ToLower(in.Type) != "date" {
			value = "date and time(" + in.Path + ")"
		}
	}
	if inner, ok := strings.CutPrefix(entry, "not("); ok && strings.HasSuffix(inner, ")") {
		return "not((" + value + ") in (" + strings.TrimSuffix(inner, ")") + "))"
	}
	return "((" + value + ") in (" + entry + "))"
}

// feel checks the entries of a rule one by one, to say which is wrong.
func (d Decision) feel(r Row, types map[string]string) error {
	for j, e := range r.Entries {
		if t := inFEEL(d.Inputs[j], e); t != "" {
			if _, err := feel.Compile(t, types); err != nil {
				return fmt.Errorf("input %d: %q: %w", j+1, e, err)
			}
		}
	}
	return nil
}

// Key names the result field; a single unnamed output is "result".
func (o Output) Key() string {
	if o.Name == "" {
		return "result"
	}
	return o.Name
}

var (
	decimal = regexp.MustCompile(`^-?[0-9]*\.[0-9]+$`)
	compare = regexp.MustCompile(`^(<=|>=|<|>|=|!=)?\s*(.+)$`)
	span    = regexp.MustCompile(`^([\[\(\]])\s*(.+?)\s*\.\.\s*(.+?)\s*([\]\)\[])$`)
)

// unary converts a FEEL unary test on one input into a CEL condition.
// Empty and "-" match anything.
func unary(p, kind, entry string) (string, error) {
	if entry == "" || entry == "-" {
		return "", nil
	}
	if inner, ok := strings.CutPrefix(entry, "not("); ok && strings.HasSuffix(inner, ")") {
		test, err := unary(p, kind, strings.TrimSuffix(inner, ")"))
		if err != nil || test == "" {
			return "", fmt.Errorf("unsupported entry %q", entry)
		}
		return "!(" + test + ")", nil
	}
	var any []string
	for _, item := range split(entry) {
		item = strings.TrimSpace(item)
		if m := span.FindStringSubmatch(item); m != nil {
			if kind != "int" {
				return "", fmt.Errorf("ranges need an integer input")
			}
			lo, err := cel(m[2], kind)
			if err != nil {
				return "", err
			}
			hi, err := cel(m[3], kind)
			if err != nil {
				return "", err
			}
			low, high := ">=", "<="
			if m[1] != "[" {
				low = ">"
			}
			if m[4] != "]" {
				high = "<"
			}
			any = append(any, p+" "+low+" "+lo+" && "+p+" "+high+" "+hi)
			continue
		}
		m := compare.FindStringSubmatch(item)
		if m == nil {
			return "", fmt.Errorf("unsupported entry %q", entry)
		}
		v, err := cel(m[2], kind)
		if err != nil {
			return "", err
		}
		op := m[1]
		if op != "" && op != "=" && op != "!=" && kind != "int" {
			return "", fmt.Errorf("%s needs an integer input", op)
		}
		if op == "" || op == "=" {
			op = "=="
		}
		any = append(any, p+" "+op+" "+v)
	}
	if len(any) == 1 {
		return any[0], nil
	}
	return "(" + strings.Join(any, ") || (") + ")", nil
}

// split separates a list of unary tests at commas outside quotes and ranges.
func split(s string) []string {
	var out []string
	depth, quoted, start := 0, false, 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\' && quoted:
			i++
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '[' || c == '(':
			depth++
		case c == ']' || c == ')':
			depth--
		case c == ',' && depth <= 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// literal reads a FEEL string, integer or boolean literal.
func literal(raw string) (any, error) {
	switch raw {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return n, nil
	}
	if decimal.MatchString(raw) {
		return strconv.ParseFloat(raw, 64)
	}
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		s, err := strconv.Unquote(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid string %s", raw)
		}
		return s, nil
	}
	return nil, fmt.Errorf("only string, number and boolean literals are supported, got %q", raw)
}

// cel renders a literal of the input's type as CEL source.
func cel(raw, kind string) (string, error) {
	v, err := literal(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	if _, ok := map[string]any{"string": "", "int": int64(0), "bool": false}[kind]; !ok {
		return "", fmt.Errorf("inputs must be string, integer or boolean, got %s", kind)
	}
	if fmt.Sprintf("%T", v) != map[string]string{"string": "string", "int": "int64", "bool": "bool"}[kind] {
		return "", fmt.Errorf("%s does not match the %s input", raw, kind)
	}
	if s, ok := v.(string); ok {
		return strconv.Quote(s), nil
	}
	return fmt.Sprint(v), nil
}
