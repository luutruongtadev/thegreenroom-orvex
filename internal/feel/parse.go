// Package feel parses, checks and evaluates FEEL expressions, the
// expression language of DMN and Camunda 8.
//
// Numbers are exact: 0.1 + 0.2 = 0.3. A name nobody declared and an
// operation on the wrong types are errors, where the standard returns
// null, because a workflow that silently takes the default path is worse
// than one that is refused.
package feel

import (
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxSource = 4096
	maxDepth  = 60
)

type token struct {
	kind string // number, string, name, op, at, end
	text string
	pos  int
}

// Names of built-in functions with spaces in them, longest first.
var spaced []string

func nameRune(r rune, first bool) bool {
	return r == '_' || unicode.IsLetter(r) || !first && unicode.IsDigit(r)
}

func scan(src string) ([]token, error) {
	var out []token
	i := 0
next:
	for i < len(src) {
		c, size := utf8.DecodeRuneInString(src[i:])
		start := i
		switch {
		case unicode.IsSpace(c):
			i += size
		case strings.HasPrefix(src[i:], "//"):
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c >= '0' && c <= '9' || c == '.' && i+1 < len(src) && src[i+1] >= '0' && src[i+1] <= '9':
			for i < len(src) && (src[i] >= '0' && src[i] <= '9' || src[i] == '.' && !strings.HasPrefix(src[i:], "..") && !strings.Contains(src[start:i], ".")) {
				i++
			}
			if r, _ := utf8.DecodeRuneInString(src[i:]); i < len(src) && nameRune(r, true) {
				return nil, fmt.Errorf("invalid number at %d", start+1)
			}
			out = append(out, token{"number", src[start:i], start})
		case c == '"':
			i++
			for i < len(src) && src[i] != '"' {
				if src[i] == '\\' {
					i++
				}
				i++
			}
			if i >= len(src) {
				return nil, fmt.Errorf("unfinished text at %d", start+1)
			}
			i++
			s, err := strconv.Unquote(strings.ReplaceAll(strings.ReplaceAll(src[start:i], "\n", `\n`), "\r", `\r`))
			if err != nil {
				return nil, fmt.Errorf("invalid text at %d", start+1)
			}
			out = append(out, token{"string", s, start})
		case nameRune(c, true):
			for _, name := range spaced {
				if strings.HasPrefix(src[i:], name) {
					rest := strings.TrimLeft(src[i+len(name):], " \t\r\n")
					if strings.HasPrefix(rest, "(") {
						i += len(name)
						out = append(out, token{"name", name, start})
						continue next
					}
				}
			}
			for i < len(src) {
				r, n := utf8.DecodeRuneInString(src[i:])
				if !nameRune(r, false) {
					break
				}
				i += n
			}
			out = append(out, token{"name", src[start:i], start})
		default:
			op := string(c)
			for _, two := range []string{"**", "<=", ">=", "!=", "..", "=="} {
				if strings.HasPrefix(src[i:], two) {
					op = two
				}
			}
			if op == "==" {
				return nil, fmt.Errorf("== at %d: FEEL compares with a single =", start+1)
			}
			if !strings.Contains("** <= >= != .. + - * / < > = ( ) [ ] { } , : . @", op) {
				return nil, fmt.Errorf("unexpected %q at %d", op, start+1)
			}
			i += len(op)
			out = append(out, token{"op", op, start})
		}
	}
	return append(out, token{"end", "", len(src)}), nil
}

// node is an expression with the type it is known to have, "any" when only
// running it tells.
type node struct {
	op   string
	text string
	val  any
	args []*node
	keys []string
	kind string
	pos  int
}

type parser struct {
	tokens []token
	at     int
	depth  int
	schema map[string]string
	// scopes holds the names bound by for, some, every and filters.
	scopes []map[string]string
	names  map[string]bool
}

func (p *parser) peek() token { return p.tokens[p.at] }
func (p *parser) take() token { t := p.tokens[p.at]; p.at++; return t }
func (p *parser) is(kind string, texts ...string) bool {
	t := p.peek()
	return t.kind == kind && slices.Contains(texts, t.text)
}
func (p *parser) op(texts ...string) bool   { return p.is("op", texts...) }
func (p *parser) word(texts ...string) bool { return p.is("name", texts...) }
func (p *parser) expect(kind, text string) error {
	if !p.is(kind, text) {
		return p.fail("expected %q", text)
	}
	p.at++
	return nil
}
func (p *parser) fail(format string, args ...any) error {
	t := p.peek()
	where := fmt.Sprintf("at %d", t.pos+1)
	if t.kind == "end" {
		where = "at the end"
	}
	return fmt.Errorf("%s %s", fmt.Sprintf(format, args...), where)
}

func (p *parser) expr() (*node, error) {
	if p.depth++; p.depth > maxDepth {
		return nil, fmt.Errorf("expression nested too deeply")
	}
	defer func() { p.depth-- }()
	switch {
	case p.word("if"):
		return p.ifThen()
	case p.word("for"):
		return p.forIn()
	case p.word("some", "every"):
		return p.quantified()
	}
	return p.or()
}

func (p *parser) or() (*node, error)  { return p.logic("or", p.and) }
func (p *parser) and() (*node, error) { return p.logic("and", p.comparison) }
func (p *parser) logic(word string, next func() (*node, error)) (*node, error) {
	left, err := next()
	for err == nil && p.word(word) {
		at := p.take()
		var right *node
		if right, err = next(); err != nil {
			break
		}
		for _, x := range []*node{left, right} {
			if err := want(x, word, "bool"); err != nil {
				return nil, err
			}
		}
		left = &node{op: word, args: []*node{left, right}, kind: "bool", pos: at.pos}
	}
	return left, err
}

var ordered = []string{"number", "string", "date", "datetime", "duration", "months"}

func (p *parser) comparison() (*node, error) {
	left, err := p.additive()
	if err != nil {
		return nil, err
	}
	for {
		at := p.peek()
		switch {
		case p.op("=", "!=", "<", "<=", ">", ">="):
			p.take()
			right, err := p.additive()
			if err != nil {
				return nil, err
			}
			if err := comparable(left, right, at.text); err != nil {
				return nil, err
			}
			left = &node{op: at.text, args: []*node{left, right}, kind: "bool", pos: at.pos}
		case p.word("between"):
			p.take()
			low, err := p.additive()
			if err != nil {
				return nil, err
			}
			if err := p.expect("name", "and"); err != nil {
				return nil, err
			}
			high, err := p.additive()
			if err != nil {
				return nil, err
			}
			for _, x := range []*node{low, high} {
				if err := comparable(left, x, "<="); err != nil {
					return nil, err
				}
			}
			left = &node{op: "between", args: []*node{left, low, high}, kind: "bool", pos: at.pos}
		case p.word("in"):
			p.take()
			tests, err := p.tests(left)
			if err != nil {
				return nil, err
			}
			left = &node{op: "in", args: append([]*node{left}, tests...), kind: "bool", pos: at.pos}
		default:
			return left, nil
		}
	}
}

func comparable(a, b *node, op string) error {
	if a.kind == "null" || b.kind == "null" {
		if op == "=" || op == "!=" {
			return nil
		}
		return fmt.Errorf("%s cannot compare with null", op)
	}
	if a.kind == "any" || b.kind == "any" {
		return nil
	}
	if a.kind != b.kind {
		return fmt.Errorf("%s compares %s with %s", op, a.kind, b.kind)
	}
	if op != "=" && op != "!=" && !slices.Contains(ordered, a.kind) {
		return fmt.Errorf("%s cannot order %s", op, a.kind)
	}
	return nil
}

// tests reads what follows in: one test, or several in parentheses.
func (p *parser) tests(left *node) ([]*node, error) {
	if p.op("(") {
		// A parenthesis may also open a range: (1..5].
		save := p.at
		if r, err := p.rng(); err == nil {
			return []*node{r}, checkRange(left, r)
		}
		p.at = save + 1
		var out []*node
		for {
			t, err := p.test(left)
			if err != nil {
				return nil, err
			}
			out = append(out, t)
			if !p.op(",") {
				break
			}
			p.take()
		}
		return out, p.expect("op", ")")
	}
	t, err := p.test(left)
	return []*node{t}, err
}

func (p *parser) test(left *node) (*node, error) {
	at := p.peek()
	if p.op("<", "<=", ">", ">=", "=", "!=") {
		p.take()
		x, err := p.additive()
		if err != nil {
			return nil, err
		}
		return &node{op: "test" + at.text, args: []*node{x}, kind: "bool", pos: at.pos}, comparable(left, x, at.text)
	}
	if p.op("[", "(", "]") {
		save := p.at
		if r, err := p.rng(); err == nil {
			return r, checkRange(left, r)
		}
		p.at = save
	}
	x, err := p.additive()
	if err != nil {
		return nil, err
	}
	if x.kind != "array" {
		err = comparable(left, x, "=")
	}
	return x, err
}

func checkRange(left, r *node) error {
	for _, x := range r.args {
		if err := comparable(left, x, "<="); err != nil {
			return err
		}
	}
	return nil
}

func (p *parser) rng() (*node, error) {
	open := p.take()
	low, err := p.additive()
	if err != nil {
		return nil, err
	}
	if err := p.expect("op", ".."); err != nil {
		return nil, err
	}
	high, err := p.additive()
	if err != nil {
		return nil, err
	}
	if !p.op("]", ")", "[") {
		return nil, p.fail("expected the end of a range")
	}
	end := p.take()
	r := &node{op: "range", args: []*node{low, high}, kind: "range", pos: open.pos}
	if open.text == "[" {
		r.text = "["
	} else {
		r.text = "("
	}
	if end.text == "]" {
		r.text += "]"
	} else {
		r.text += ")"
	}
	return r, comparable(low, high, "<=")
}

func (p *parser) binary(ops []string, next func() (*node, error)) (*node, error) {
	left, err := next()
	for err == nil && p.op(ops...) {
		at := p.take()
		var right *node
		if right, err = next(); err != nil {
			break
		}
		kind, e := arithmetic(at.text, left.kind, right.kind)
		if e != nil {
			return nil, e
		}
		left = &node{op: at.text, args: []*node{left, right}, kind: kind, pos: at.pos}
	}
	return left, err
}

func (p *parser) additive() (*node, error) { return p.binary([]string{"+", "-"}, p.product) }
func (p *parser) product() (*node, error)  { return p.binary([]string{"*", "/"}, p.power) }
func (p *parser) power() (*node, error)    { return p.binary([]string{"**"}, p.unary) }

// arithmetic gives the type of an operation, or refuses it.
func arithmetic(op, a, b string) (string, error) {
	if a == "any" || b == "any" {
		if op == "*" || op == "/" || op == "**" {
			if a == "number" && b == "number" || op == "**" {
				return "number", nil
			}
		}
		return "any", nil
	}
	pair := a + op + b
	switch pair {
	case "number+number", "number-number", "number*number", "number/number", "number**number":
		return "number", nil
	case "string+string":
		return "string", nil
	case "date-date", "datetime-datetime", "duration+duration", "duration-duration", "duration*number", "number*duration", "duration/number":
		return "duration", nil
	case "duration/duration":
		return "number", nil
	case "months+months", "months-months", "months*number", "number*months":
		return "months", nil
	case "date+duration", "duration+date", "date-duration", "date+months", "months+date", "date-months":
		return "date", nil
	case "datetime+duration", "duration+datetime", "datetime-duration", "datetime+months", "months+datetime", "datetime-months":
		return "datetime", nil
	}
	return "", fmt.Errorf("cannot compute %s %s %s", a, op, b)
}

func (p *parser) unary() (*node, error) {
	if p.op("-") {
		at := p.take()
		x, err := p.unary()
		if err != nil {
			return nil, err
		}
		if x.kind != "number" && x.kind != "duration" && x.kind != "months" && x.kind != "any" {
			return nil, fmt.Errorf("cannot negate %s", x.kind)
		}
		return &node{op: "neg", args: []*node{x}, kind: x.kind, pos: at.pos}, nil
	}
	return p.postfix()
}

func (p *parser) postfix() (*node, error) {
	x, err := p.primary()
	for err == nil {
		switch {
		case p.op("."):
			at := p.take()
			t := p.take()
			if t.kind != "name" {
				p.at--
				return nil, p.fail("expected a field name")
			}
			kind := "any"
			// A declared path keeps its type.
			if x.op == "var" {
				path := x.text + "." + t.text
				if k := p.schema[path]; k != "" {
					kind = simple(k)
				} else if x.kind == "object" && x.val == nil {
					for declared := range p.schema {
						if strings.HasPrefix(declared, path+".") {
							kind = "object"
						}
					}
				}
				if x.kind == "object" || x.kind == "any" {
					x = &node{op: "var", text: path, kind: kind, pos: x.pos, val: x.val}
					p.names[path] = true
					continue
				}
			}
			switch x.kind {
			case "object", "any", "array":
			case "date", "datetime":
				if !slices.Contains([]string{"year", "month", "day", "weekday", "hour", "minute", "second"}, t.text) || x.kind == "date" && slices.Contains([]string{"hour", "minute", "second"}, t.text) {
					return nil, fmt.Errorf("a %s has no %s", x.kind, t.text)
				}
				kind = "number"
			case "duration":
				if !slices.Contains([]string{"days", "hours", "minutes", "seconds"}, t.text) {
					return nil, fmt.Errorf("a duration has no %s", t.text)
				}
				kind = "number"
			case "months":
				if t.text != "years" && t.text != "months" {
					return nil, fmt.Errorf("a duration of months has no %s", t.text)
				}
				kind = "number"
			default:
				return nil, fmt.Errorf("a %s has no field %s", x.kind, t.text)
			}
			if x.kind == "array" {
				kind = "array"
			}
			x = &node{op: "field", text: t.text, args: []*node{x}, kind: kind, pos: at.pos}
		case p.op("["):
			at := p.take()
			if x.kind != "array" && x.kind != "any" {
				return nil, fmt.Errorf("a %s cannot be filtered", x.kind)
			}
			p.scopes = append(p.scopes, map[string]string{"item": "any", "\x00": ""})
			f, err := p.expr()
			p.scopes = p.scopes[:len(p.scopes)-1]
			if err != nil {
				return nil, err
			}
			if f.kind != "number" && f.kind != "bool" && f.kind != "any" {
				return nil, fmt.Errorf("a filter is a condition or a position, not %s", f.kind)
			}
			if err := p.expect("op", "]"); err != nil {
				return nil, err
			}
			kind := "array"
			if f.kind == "number" {
				kind = "any"
			} else if f.kind == "any" {
				kind = "any"
			}
			x = &node{op: "filter", args: []*node{x, f}, kind: kind, pos: at.pos}
		default:
			return x, nil
		}
	}
	return x, err
}

func simple(t string) string {
	if t == "int" {
		return "number"
	}
	return t
}

func (p *parser) primary() (*node, error) {
	t := p.take()
	switch t.kind {
	case "number":
		r, ok := new(big.Rat).SetString(t.text)
		if !ok {
			return nil, fmt.Errorf("invalid number %s", t.text)
		}
		return &node{op: "lit", val: r, kind: "number", pos: t.pos}, nil
	case "string":
		return &node{op: "lit", val: t.text, kind: "string", pos: t.pos}, nil
	case "name":
		return p.named(t)
	case "op":
		switch t.text {
		case "(":
			x, err := p.expr()
			if err != nil {
				return nil, err
			}
			return x, p.expect("op", ")")
		case "[":
			return p.list(t)
		case "{":
			return p.context(t)
		case "@":
			if p.peek().kind != "string" {
				return nil, p.fail("expected a quoted date or duration after @")
			}
			s := p.take()
			v, kind, err := temporal(s.text)
			if err != nil {
				return nil, err
			}
			return &node{op: "lit", val: v, kind: kind, pos: t.pos}, nil
		}
	}
	p.at--
	return nil, p.fail("expected a value")
}

var reserved = []string{"and", "or", "then", "else", "in", "return", "satisfies", "between"}

func (p *parser) named(t token) (*node, error) {
	switch t.text {
	case "true", "false":
		return &node{op: "lit", val: t.text == "true", kind: "bool", pos: t.pos}, nil
	case "null":
		return &node{op: "lit", kind: "null", pos: t.pos}, nil
	}
	if slices.Contains(reserved, t.text) {
		p.at--
		return nil, p.fail("unexpected %q", t.text)
	}
	if p.op("(") {
		return p.call(t)
	}
	inFilter := false
	for i := len(p.scopes) - 1; i >= 0; i-- {
		if kind, ok := p.scopes[i][t.text]; ok {
			return &node{op: "var", text: t.text, kind: kind, pos: t.pos, val: "local"}, nil
		}
		_, filter := p.scopes[i]["\x00"]
		inFilter = inFilter || filter
	}
	kind := p.schema[t.text]
	if kind == "" {
		if !inFilter {
			return nil, fmt.Errorf("unknown variable %s", t.text)
		}
		// Inside a filter a name may be a field of the item.
		return &node{op: "member", text: t.text, kind: "any", pos: t.pos}, nil
	}
	if !inFilter {
		p.names[t.text] = true
		return &node{op: "var", text: t.text, kind: simple(kind), pos: t.pos}, nil
	}
	// A field of the item hides a variable of the same name.
	p.names[t.text] = true
	return &node{op: "member", text: t.text, val: true, kind: "any", pos: t.pos}, nil
}

func (p *parser) list(t token) (*node, error) {
	n := &node{op: "list", kind: "array", pos: t.pos}
	for !p.op("]") {
		x, err := p.expr()
		if err != nil {
			return nil, err
		}
		n.args = append(n.args, x)
		if !p.op(",") {
			break
		}
		p.take()
	}
	return n, p.expect("op", "]")
}

func (p *parser) context(t token) (*node, error) {
	n := &node{op: "context", kind: "object", pos: t.pos}
	// A field may use the ones before it.
	known := map[string]string{}
	p.scopes = append(p.scopes, known)
	defer func() { p.scopes = p.scopes[:len(p.scopes)-1] }()
	for !p.op("}") {
		k := p.take()
		if k.kind != "name" && k.kind != "string" || slices.Contains(n.keys, k.text) {
			p.at--
			return nil, p.fail("expected a new field name")
		}
		if err := p.expect("op", ":"); err != nil {
			return nil, err
		}
		x, err := p.expr()
		if err != nil {
			return nil, err
		}
		n.keys, n.args = append(n.keys, k.text), append(n.args, x)
		known[k.text] = x.kind
		if !p.op(",") {
			break
		}
		p.take()
	}
	return n, p.expect("op", "}")
}

func want(x *node, what string, kinds ...string) error {
	if x.kind == "any" || slices.Contains(kinds, x.kind) || slices.Contains(kinds, "any") {
		return nil
	}
	return fmt.Errorf("%s needs %s, not %s", what, strings.Join(kinds, " or "), x.kind)
}

func (p *parser) call(t token) (*node, error) {
	f, ok := builtins[t.text]
	if !ok {
		return nil, fmt.Errorf("unknown function %s", t.text)
	}
	p.take()
	n := &node{op: "call", text: t.text, kind: f.result, pos: t.pos}
	for !p.op(")") {
		x, err := p.expr()
		if err != nil {
			return nil, err
		}
		n.args = append(n.args, x)
		if !p.op(",") {
			break
		}
		p.take()
	}
	if err := p.expect("op", ")"); err != nil {
		return nil, err
	}
	if len(n.args) < f.min || f.max >= 0 && len(n.args) > f.max {
		return nil, fmt.Errorf("%s takes %s, got %d", t.text, f.arity(), len(n.args))
	}
	for i, x := range n.args {
		if len(f.args) == 0 {
			break
		}
		if err := want(x, t.text, strings.Split(f.args[min(i, len(f.args)-1)], "|")...); err != nil {
			return nil, err
		}
	}
	return n, nil
}

func (p *parser) ifThen() (*node, error) {
	at := p.take()
	n := &node{op: "if", pos: at.pos}
	for _, word := range []string{"then", "else", ""} {
		x, err := p.expr()
		if err != nil {
			return nil, err
		}
		n.args = append(n.args, x)
		if word != "" {
			if err := p.expect("name", word); err != nil {
				return nil, err
			}
		}
	}
	a, b := n.args[1].kind, n.args[2].kind
	switch {
	case a == b || b == "null":
		n.kind = a
	case a == "null":
		n.kind = b
	default:
		n.kind = "any"
	}
	return n, want(n.args[0], "if", "bool")
}

// bind reads "name in list" and makes the name known to what follows.
func (p *parser) bind(n *node) error {
	name := p.take()
	if name.kind != "name" || slices.Contains(reserved, name.text) {
		p.at--
		return p.fail("expected a name")
	}
	if err := p.expect("name", "in"); err != nil {
		return err
	}
	x, err := p.additive()
	if err != nil {
		return err
	}
	kind := "any"
	if p.op("..") {
		p.take()
		high, err := p.additive()
		if err != nil {
			return err
		}
		for _, b := range []*node{x, high} {
			if err := want(b, "a range", "number"); err != nil {
				return err
			}
		}
		x, kind = &node{op: "span", args: []*node{x, high}, kind: "array", pos: x.pos}, "number"
	}
	if err := want(x, "in", "array"); err != nil {
		return err
	}
	n.keys, n.args = append(n.keys, name.text), append(n.args, x)
	p.scopes = append(p.scopes, map[string]string{name.text: kind})
	return nil
}

func (p *parser) loop(n *node, end string) error {
	depth := len(p.scopes)
	defer func() { p.scopes = p.scopes[:depth] }()
	for {
		if err := p.bind(n); err != nil {
			return err
		}
		if !p.op(",") {
			break
		}
		p.take()
	}
	if err := p.expect("name", end); err != nil {
		return err
	}
	x, err := p.expr()
	n.args = append(n.args, x)
	return err
}

func (p *parser) forIn() (*node, error) {
	n := &node{op: "for", kind: "array", pos: p.take().pos}
	return n, p.loop(n, "return")
}

func (p *parser) quantified() (*node, error) {
	t := p.take()
	n := &node{op: t.text, kind: "bool", pos: t.pos}
	if err := p.loop(n, "satisfies"); err != nil {
		return nil, err
	}
	return n, want(n.args[len(n.args)-1], t.text, "bool")
}
