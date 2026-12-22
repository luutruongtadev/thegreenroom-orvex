package feel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

// Zone is where dates begin and end: today(), and dates written without
// an offset. ORVEX_TIMEZONE sets it, such as Asia/Ho_Chi_Minh.
var Zone = func() *time.Location {
	if name := os.Getenv("ORVEX_TIMEZONE"); name != "" {
		if z, err := time.LoadLocation(name); err == nil {
			return z
		}
	}
	return time.UTC
}()

// Expr is a compiled expression.
type Expr struct {
	root  *node
	names []string
}

// Compile parses src, with or without its leading =, and checks it against
// the declared variables: string, int, number, bool, array or object.
func Compile(src string, schema map[string]string) (*Expr, error) {
	src = strings.TrimSpace(src)
	src = strings.TrimPrefix(src, "=")
	if len(src) > maxSource {
		return nil, fmt.Errorf("FEEL: longer than %d characters", maxSource)
	}
	tokens, err := scan(src)
	if err != nil {
		return nil, fmt.Errorf("FEEL: %w", err)
	}
	p := &parser{tokens: tokens, schema: schema, names: map[string]bool{}}
	root, err := p.expr()
	if err == nil && p.peek().kind != "end" {
		err = p.fail("unexpected %q", p.peek().text)
	}
	if err != nil {
		return nil, fmt.Errorf("FEEL: %w", err)
	}
	x := &Expr{root: root}
	for name := range p.names {
		x.names = append(x.names, name)
	}
	slices.Sort(x.names)
	return x, nil
}

// Type is what the expression returns: string, number, bool, array,
// object, date, datetime, duration, months, null, or any when only running
// it tells.
func (x *Expr) Type() string { return x.root.kind }

// Names lists the variables it reads.
func (x *Expr) Names() []string { return x.names }

const maxSteps = 200000

type env struct {
	ctx   context.Context
	vars  map[string]any
	local []map[string]any
	steps int
}

// Eval runs the expression. vars["now"] is the clock in seconds that now()
// and today() read, so that a replay sees the same moment.
func (x *Expr) Eval(ctx context.Context, vars map[string]any) (any, error) {
	e := &env{ctx: ctx, vars: vars}
	v, err := e.eval(x.root)
	if err != nil {
		return nil, fmt.Errorf("FEEL: %w", err)
	}
	out, err := export(v)
	if err != nil {
		return nil, fmt.Errorf("FEEL: %w", err)
	}
	return out, nil
}

// Time runs an expression that names a moment: a date, a date and time, or
// text with one.
func (x *Expr) Time(ctx context.Context, vars map[string]any) (time.Time, error) {
	v, err := (&env{ctx: ctx, vars: vars}).eval(x.root)
	if err != nil {
		return time.Time{}, fmt.Errorf("FEEL: %w", err)
	}
	if s, ok := v.(string); ok {
		return ParseTime(s)
	}
	switch t := v.(type) {
	case date:
		return t.Time, nil
	case time.Time:
		return t, nil
	}
	return time.Time{}, fmt.Errorf("FEEL: expected a date, got %s", kindOf(v))
}

// Seconds runs an expression that gives a duration: a duration, ISO 8601
// text, or a number of seconds.
func (x *Expr) Seconds(ctx context.Context, vars map[string]any) (int64, error) {
	v, err := (&env{ctx: ctx, vars: vars}).eval(x.root)
	if err != nil {
		return 0, fmt.Errorf("FEEL: %w", err)
	}
	if s, ok := v.(string); ok {
		if v, _, err = temporal(s); err != nil {
			return 0, fmt.Errorf("FEEL: %w", err)
		}
	}
	switch d := v.(type) {
	case time.Duration:
		return int64(math.Ceil(d.Seconds())), nil
	case *big.Rat:
		f, _ := d.Float64()
		return int64(math.Ceil(f)), nil
	}
	return 0, fmt.Errorf("FEEL: expected a duration in days or less, got %s", kindOf(v))
}

// ParseTime reads a date or a date and time as BPMN timers write them.
func ParseTime(s string) (time.Time, error) {
	v, _, err := temporal(s)
	switch t := v.(type) {
	case date:
		return t.Time, nil
	case time.Time:
		return t, nil
	}
	if err == nil {
		err = fmt.Errorf("%q is not a date", s)
	}
	return time.Time{}, err
}

type date struct{ time.Time }
type months int64

func kindOf(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case *big.Rat:
		return "number"
	case string:
		return "string"
	case bool:
		return "bool"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	case date:
		return "date"
	case time.Time:
		return "datetime"
	case time.Duration:
		return "duration"
	case months:
		return "months"
	}
	return fmt.Sprintf("%T", v)
}

// number turns stored values into exact numbers. A float is read as the
// decimal it was written as, not as its binary value.
func number(v any) (*big.Rat, bool) {
	switch x := v.(type) {
	case *big.Rat:
		return x, true
	case int64:
		return new(big.Rat).SetInt64(x), true
	case int:
		return new(big.Rat).SetInt64(int64(x)), true
	case float64:
		return new(big.Rat).SetString(strconv.FormatFloat(x, 'f', -1, 64))
	case json.Number:
		return new(big.Rat).SetString(x.String())
	}
	return nil, false
}

func load(v any) any {
	if r, ok := number(v); ok {
		return r
	}
	return v
}

// export turns a result into a value the engine stores: whole numbers as
// int64, others as float64, dates and durations as ISO 8601 text.
func export(v any) (any, error) {
	switch x := v.(type) {
	case *big.Rat:
		if x.IsInt() && x.Num().IsInt64() {
			return x.Num().Int64(), nil
		}
		f, _ := x.Float64()
		if math.IsInf(f, 0) {
			return nil, errors.New("number out of range")
		}
		return f, nil
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			n, err := export(load(e))
			if err != nil {
				return nil, err
			}
			out[i] = n
		}
		return out, nil
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			n, err := export(load(e))
			if err != nil {
				return nil, err
			}
			out[k] = n
		}
		return out, nil
	case date, time.Time, time.Duration, months:
		return text(v), nil
	}
	return v, nil
}

func text(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return x
	case *big.Rat:
		if x.IsInt() {
			return x.Num().String()
		}
		if n, exact := x.FloatPrec(); exact {
			return x.FloatString(n)
		}
		return strings.TrimRight(x.FloatString(20), "0")
	case bool:
		return strconv.FormatBool(x)
	case date:
		return x.Format("2006-01-02")
	case time.Time:
		return x.Format(time.RFC3339)
	case time.Duration:
		s := int64(x / time.Second)
		sign := ""
		if s < 0 {
			sign, s = "-", -s
		}
		out := sign + "P"
		if s >= 86400 {
			out += fmt.Sprintf("%dD", s/86400)
			s %= 86400
		}
		if s > 0 || strings.HasSuffix(out, "P") {
			out += "T"
			for _, u := range []struct {
				n int64
				c string
			}{{3600, "H"}, {60, "M"}} {
				if s >= u.n {
					out += fmt.Sprintf("%d%s", s/u.n, u.c)
					s %= u.n
				}
			}
			if s > 0 || strings.HasSuffix(out, "T") {
				out += fmt.Sprintf("%dS", s)
			}
		}
		return out
	case months:
		n, sign := int64(x), ""
		if n < 0 {
			n, sign = -n, "-"
		}
		out := sign + "P"
		if n >= 12 {
			out += fmt.Sprintf("%dY", n/12)
		}
		if n%12 > 0 || n == 0 {
			out += fmt.Sprintf("%dM", n%12)
		}
		return out
	}
	e, err := export(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	raw, _ := json.Marshal(e)
	return string(raw)
}

func (e *env) step() error {
	if e.steps++; e.steps > maxSteps {
		return errors.New("the expression takes too long")
	}
	if e.steps%1000 == 0 {
		return e.ctx.Err()
	}
	return nil
}

func (e *env) lookup(path string) any {
	head, rest, nested := strings.Cut(path, ".")
	v, found := any(nil), false
	for i := len(e.local) - 1; i >= 0 && !found; i-- {
		v, found = e.local[i][head]
	}
	if !found {
		v = e.vars[head]
	}
	for nested {
		head, rest, nested = strings.Cut(rest, ".")
		switch x := v.(type) {
		case map[string]any:
			v = x[head]
		case nil:
			return nil
		default:
			f, err := field(load(v), head)
			if err != nil {
				return nil
			}
			v = f
		}
	}
	return load(v)
}

func field(v any, name string) (any, error) {
	n := func(i int64) any { return new(big.Rat).SetInt64(i) }
	switch x := v.(type) {
	case nil:
		return nil, nil
	case map[string]any:
		return load(x[name]), nil
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			f, err := field(load(e), name)
			if err != nil {
				return nil, err
			}
			out[i] = f
		}
		return out, nil
	case date:
		return field(x.Time, name)
	case time.Time:
		switch name {
		case "year":
			return n(int64(x.Year())), nil
		case "month":
			return n(int64(x.Month())), nil
		case "day":
			return n(int64(x.Day())), nil
		case "weekday":
			return n(int64((x.Weekday()+6)%7 + 1)), nil
		case "hour":
			return n(int64(x.Hour())), nil
		case "minute":
			return n(int64(x.Minute())), nil
		case "second":
			return n(int64(x.Second())), nil
		}
	case time.Duration:
		s := int64(x / time.Second)
		switch name {
		case "days":
			return n(s / 86400), nil
		case "hours":
			return n(s % 86400 / 3600), nil
		case "minutes":
			return n(s % 3600 / 60), nil
		case "seconds":
			return n(s % 60), nil
		}
	case months:
		switch name {
		case "years":
			return n(int64(x) / 12), nil
		case "months":
			return n(int64(x) % 12), nil
		}
	}
	return nil, fmt.Errorf("a %s has no field %s", kindOf(v), name)
}

func (e *env) eval(n *node) (any, error) {
	if err := e.step(); err != nil {
		return nil, err
	}
	switch n.op {
	case "lit":
		return n.val, nil
	case "var":
		return e.lookup(n.text), nil
	case "member":
		if len(e.local) > 0 {
			for i := len(e.local) - 1; i >= 0; i-- {
				if item, ok := e.local[i]["item"].(map[string]any); ok {
					if v, ok := item[n.text]; ok {
						return load(v), nil
					}
				}
			}
		}
		if n.val != nil {
			return e.lookup(n.text), nil
		}
		return nil, nil
	case "and", "or":
		return e.logic(n)
	case "if":
		c, err := e.eval(n.args[0])
		if err != nil {
			return nil, err
		}
		if c == true {
			return e.eval(n.args[1])
		}
		return e.eval(n.args[2])
	case "for", "some", "every":
		return e.loop(n)
	case "list":
		out := make([]any, len(n.args))
		for i, a := range n.args {
			v, err := e.eval(a)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	case "context":
		out := map[string]any{}
		for i, a := range n.args {
			e.local = append(e.local, out)
			v, err := e.eval(a)
			e.local = e.local[:len(e.local)-1]
			if err != nil {
				return nil, err
			}
			out[n.keys[i]] = v
		}
		return out, nil
	case "filter":
		return e.filter(n)
	case "in":
		return e.in(n)
	}
	args := make([]any, len(n.args))
	for i, a := range n.args {
		v, err := e.eval(a)
		if err != nil {
			return nil, err
		}
		args[i] = v
	}
	switch n.op {
	case "field":
		return field(args[0], n.text)
	case "neg":
		switch x := args[0].(type) {
		case *big.Rat:
			return new(big.Rat).Neg(x), nil
		case time.Duration:
			return -x, nil
		case months:
			return -x, nil
		}
		return nil, fmt.Errorf("cannot negate %s", kindOf(args[0]))
	case "=":
		return equal(args[0], args[1])
	case "!=":
		v, err := equal(args[0], args[1])
		return !v, err
	case "<", "<=", ">", ">=":
		return order(n.op, args[0], args[1])
	case "between":
		low, err := order(">=", args[0], args[1])
		if err != nil {
			return nil, err
		}
		high, err := order("<=", args[0], args[2])
		return low && high, err
	case "span":
		return span(args[0], args[1])
	case "call":
		return builtins[n.text].run(e, args)
	}
	return compute(n.op, args[0], args[1])
}

func (e *env) logic(n *node) (any, error) {
	stop := n.op == "or"
	unknown := false
	for _, a := range n.args {
		v, err := e.eval(a)
		if err != nil {
			return nil, err
		}
		switch v {
		case stop:
			return stop, nil
		case !stop:
		case nil:
			unknown = true
		default:
			return nil, fmt.Errorf("%s needs bool, not %s", n.op, kindOf(v))
		}
	}
	if unknown {
		return nil, nil
	}
	return !stop, nil
}

func equal(a, b any) (bool, error) {
	if a == nil || b == nil {
		return a == nil && b == nil, nil
	}
	if x, ok := a.([]any); ok {
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false, nil
		}
		for i := range x {
			if same, err := equal(load(x[i]), load(y[i])); err != nil || !same {
				return false, err
			}
		}
		return true, nil
	}
	if x, ok := a.(map[string]any); ok {
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false, nil
		}
		for k := range x {
			v, ok := y[k]
			if !ok {
				return false, nil
			}
			if same, err := equal(load(x[k]), load(v)); err != nil || !same {
				return false, err
			}
		}
		return true, nil
	}
	if x, ok := a.(bool); ok {
		y, ok := b.(bool)
		return ok && x == y, nil
	}
	if kindOf(a) != kindOf(b) {
		return false, nil
	}
	c, err := compare(a, b)
	return c == 0, err
}

func compare(a, b any) (int, error) {
	switch x := a.(type) {
	case *big.Rat:
		if y, ok := b.(*big.Rat); ok {
			return x.Cmp(y), nil
		}
	case string:
		if y, ok := b.(string); ok {
			return strings.Compare(x, y), nil
		}
	case date:
		if y, ok := b.(date); ok {
			return x.Compare(y.Time), nil
		}
	case time.Time:
		if y, ok := b.(time.Time); ok {
			return x.Compare(y), nil
		}
	case time.Duration:
		if y, ok := b.(time.Duration); ok {
			return int(max(-1, min(1, x-y))), nil
		}
	case months:
		if y, ok := b.(months); ok {
			return int(max(-1, min(1, x-y))), nil
		}
	}
	return 0, fmt.Errorf("cannot compare %s with %s", kindOf(a), kindOf(b))
}

func order(op string, a, b any) (bool, error) {
	c, err := compare(a, b)
	if err != nil {
		return false, err
	}
	switch op {
	case "<":
		return c < 0, nil
	case "<=":
		return c <= 0, nil
	case ">":
		return c > 0, nil
	}
	return c >= 0, nil
}

func (e *env) in(n *node) (any, error) {
	v, err := e.eval(n.args[0])
	if err != nil {
		return nil, err
	}
	for _, t := range n.args[1:] {
		ok := false
		switch {
		case t.op == "range":
			low, err := e.eval(t.args[0])
			if err != nil {
				return nil, err
			}
			high, err := e.eval(t.args[1])
			if err != nil {
				return nil, err
			}
			ops := map[byte]string{'[': ">=", '(': ">", ']': "<=", ')': "<"}
			if ok, err = order(ops[t.text[0]], v, low); err != nil {
				return nil, err
			}
			if ok {
				if ok, err = order(ops[t.text[1]], v, high); err != nil {
					return nil, err
				}
			}
		case strings.HasPrefix(t.op, "test"):
			x, err := e.eval(t.args[0])
			if err != nil {
				return nil, err
			}
			switch op := t.op[4:]; op {
			case "=", "!=":
				if ok, err = equal(v, x); op == "!=" {
					ok = !ok
				}
			default:
				ok, err = order(op, v, x)
			}
			if err != nil {
				return nil, err
			}
		default:
			x, err := e.eval(t)
			if err != nil {
				return nil, err
			}
			if list, isList := x.([]any); isList {
				if _, both := v.([]any); !both {
					for _, item := range list {
						if ok, err = equal(v, load(item)); err != nil || ok {
							break
						}
					}
					break
				}
			}
			if ok, err = equal(v, x); err != nil {
				return nil, err
			}
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}

func (e *env) filter(n *node) (any, error) {
	v, err := e.eval(n.args[0])
	if err != nil || v == nil {
		return nil, err
	}
	list, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("a %s cannot be filtered", kindOf(v))
	}
	if n.args[1].kind == "number" {
		at, err := e.eval(n.args[1])
		if err != nil {
			return nil, err
		}
		return position(list, at)
	}
	out := []any{}
	for _, item := range list {
		e.local = append(e.local, map[string]any{"item": item})
		c, err := e.eval(n.args[1])
		e.local = e.local[:len(e.local)-1]
		if err != nil {
			return nil, err
		}
		if r, ok := c.(*big.Rat); ok && n.args[1].kind == "any" {
			return position(list, r)
		}
		if c == true {
			out = append(out, load(item))
		}
	}
	return out, nil
}

func position(list []any, at any) (any, error) {
	r, ok := at.(*big.Rat)
	if !ok || !r.IsInt() || !r.Num().IsInt64() || r.Sign() == 0 {
		return nil, fmt.Errorf("a position is a whole number from 1, got %s", text(at))
	}
	i := r.Num().Int64()
	if i < 0 {
		i += int64(len(list)) + 1
	}
	if i < 1 || i > int64(len(list)) {
		return nil, nil
	}
	return load(list[i-1]), nil
}

func (e *env) loop(n *node) (any, error) {
	out := []any{}
	found := false
	depth := len(e.local)
	defer func() { e.local = e.local[:depth] }()
	body := n.args[len(n.args)-1]
	var walk func(int) (bool, error)
	walk = func(i int) (bool, error) {
		if i == len(n.keys) {
			v, err := e.eval(body)
			if err != nil {
				return true, err
			}
			switch n.op {
			case "for":
				out = append(out, v)
			case "some":
				found = v == true
				return found, nil
			case "every":
				found = v != true
				return found, nil
			}
			return false, nil
		}
		v, err := e.eval(n.args[i])
		if err != nil {
			return true, err
		}
		list, ok := v.([]any)
		if !ok {
			return true, fmt.Errorf("%s needs a list, not %s", n.op, kindOf(v))
		}
		for _, item := range list {
			e.local = append(e.local, map[string]any{n.keys[i]: item})
			stop, err := walk(i + 1)
			e.local = e.local[:len(e.local)-1]
			if stop || err != nil {
				return true, err
			}
		}
		return false, nil
	}
	if _, err := walk(0); err != nil {
		return nil, err
	}
	switch n.op {
	case "some":
		return found, nil
	case "every":
		return !found, nil
	}
	return out, nil
}

func span(a, b any) (any, error) {
	x, ok1 := a.(*big.Rat)
	y, ok2 := b.(*big.Rat)
	if !ok1 || !ok2 || !x.IsInt() || !y.IsInt() || !x.Num().IsInt64() || !y.Num().IsInt64() {
		return nil, errors.New("a range needs whole numbers")
	}
	from, to := x.Num().Int64(), y.Num().Int64()
	step := int64(1)
	if to < from {
		step = -1
	}
	if n := (to - from) * step; n < 0 || n >= 100000 {
		return nil, errors.New("range too long")
	}
	out := []any{}
	for i := from; ; i += step {
		out = append(out, new(big.Rat).SetInt64(i))
		if i == to {
			return out, nil
		}
	}
}

// bounded refuses numbers whose exact form would grow without end.
func bounded(r *big.Rat) (any, error) {
	if r.Num().BitLen() > 4096 || r.Denom().BitLen() > 4096 {
		return nil, errors.New("number out of range")
	}
	return r, nil
}

func compute(op string, a, b any) (any, error) {
	bad := fmt.Errorf("cannot compute %s %s %s", kindOf(a), op, kindOf(b))
	if x, ok := a.(*big.Rat); ok {
		if y, ok := b.(*big.Rat); ok {
			z := new(big.Rat)
			switch op {
			case "+":
				return bounded(z.Add(x, y))
			case "-":
				return bounded(z.Sub(x, y))
			case "*":
				return bounded(z.Mul(x, y))
			case "/":
				if y.Sign() == 0 {
					return nil, errors.New("division by zero")
				}
				return bounded(z.Quo(x, y))
			case "**":
				if !y.IsInt() || !y.Num().IsInt64() || y.Num().Int64() > 1000 || y.Num().Int64() < -1000 {
					return nil, errors.New("** needs a whole exponent up to 1000")
				}
				n := y.Num().Int64()
				if n < 0 && x.Sign() == 0 {
					return nil, errors.New("division by zero")
				}
				z.SetInt64(1)
				for range max(n, -n) {
					z.Mul(z, x)
					if _, err := bounded(z); err != nil {
						return nil, err
					}
				}
				if n < 0 {
					z.Inv(z)
				}
				return z, nil
			}
		}
	}
	if op == "+" {
		if x, ok := a.(string); ok {
			if y, ok := b.(string); ok {
				return x + y, nil
			}
		}
		// Adding a duration works in either order.
		switch b.(type) {
		case date, time.Time:
			a, b = b, a
		}
	}
	sign := map[string]int{"+": 1, "-": -1}[op]
	scale := func(d int64, by any, divide bool) (int64, error) {
		r, ok := by.(*big.Rat)
		if !ok || divide && r.Sign() == 0 {
			return 0, bad
		}
		z := new(big.Rat).SetInt64(d)
		if divide {
			z.Quo(z, r)
		} else {
			z.Mul(z, r)
		}
		f, _ := z.Float64()
		if math.Abs(f) > 1<<62 {
			return 0, errors.New("duration out of range")
		}
		return int64(f), nil
	}
	switch x := a.(type) {
	case date:
		switch y := b.(type) {
		case date:
			if op == "-" {
				return x.Sub(y.Time), nil
			}
		case time.Duration:
			if sign != 0 {
				t := x.Add(time.Duration(sign) * y)
				return date{time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())}, nil
			}
		case months:
			if sign != 0 {
				return date{addMonths(x.Time, sign*int(y))}, nil
			}
		}
	case time.Time:
		switch y := b.(type) {
		case time.Time:
			if op == "-" {
				return x.Sub(y), nil
			}
		case time.Duration:
			if sign != 0 {
				return x.Add(time.Duration(sign) * y), nil
			}
		case months:
			if sign != 0 {
				return addMonths(x, sign*int(y)), nil
			}
		}
	case time.Duration:
		if y, ok := b.(time.Duration); ok {
			switch op {
			case "+":
				return x + y, nil
			case "-":
				return x - y, nil
			case "/":
				if y != 0 {
					return new(big.Rat).SetFrac64(int64(x), int64(y)), nil
				}
			}
			return nil, bad
		}
		if op == "*" || op == "/" {
			n, err := scale(int64(x), b, op == "/")
			return time.Duration(n), err
		}
	case months:
		if y, ok := b.(months); ok && sign != 0 {
			return x + months(sign)*y, nil
		}
		if op == "*" {
			n, err := scale(int64(x), b, false)
			return months(n), err
		}
	case *big.Rat:
		if op == "*" {
			switch b.(type) {
			case time.Duration, months:
				return compute(op, b, a)
			}
		}
	}
	return nil, bad
}

// addMonths keeps the day within the month: 31 January plus a month is the
// last of February.
func addMonths(t time.Time, n int) time.Time {
	first := time.Date(t.Year(), t.Month(), 1, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location()).AddDate(0, n, 0)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(t.Day(), last)-1)
}
