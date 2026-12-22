package feel

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type function struct {
	min, max int // max -1 for any number
	args     []string
	result   string
	run      func(*env, []any) (any, error)
}

func (f function) arity() string {
	switch {
	case f.max < 0:
		return fmt.Sprintf("at least %d arguments", f.min)
	case f.min == f.max:
		return fmt.Sprintf("%d arguments", f.min)
	}
	return fmt.Sprintf("%d to %d arguments", f.min, f.max)
}

var builtins map[string]function

var (
	isoDays   = regexp.MustCompile(`^(-)?P(?:(\d+)W)?(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$`)
	isoMonths = regexp.MustCompile(`^(-)?P(?:(\d+)Y)?(?:(\d+)M)?$`)
)

// temporal reads a date, a date and time or a duration.
func temporal(s string) (any, string, error) {
	s = strings.TrimSpace(s)
	if t, err := time.ParseInLocation("2006-01-02", s, Zone); err == nil {
		return date{t}, "date", nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04Z07:00"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, "datetime", nil
		}
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04"} {
		if t, err := time.ParseInLocation(layout, s, Zone); err == nil {
			return t, "datetime", nil
		}
	}
	if at, zone, ok := strings.Cut(s, "@"); ok {
		if z, err := time.LoadLocation(zone); err == nil {
			if t, err := time.ParseInLocation("2006-01-02T15:04:05", at, z); err == nil {
				return t, "datetime", nil
			}
		}
	}
	sum := func(m []string, units []int64) (int64, bool) {
		total := int64(0)
		for i, u := range units {
			if m[i+2] == "" {
				continue
			}
			n, err := strconv.ParseInt(m[i+2], 10, 64)
			if err != nil || n > 1<<40/u {
				return 0, false
			}
			total += n * u
		}
		if m[1] == "-" {
			total = -total
		}
		return total, true
	}
	if !strings.HasSuffix(s, "P") && !strings.HasSuffix(s, "T") {
		if m := isoMonths.FindStringSubmatch(s); m != nil {
			if n, ok := sum(m, []int64{12, 1}); ok && n > -120000 && n < 120000 {
				return months(n), "months", nil
			}
		} else if m := isoDays.FindStringSubmatch(s); m != nil {
			if n, ok := sum(m, []int64{604800, 86400, 3600, 60, 1}); ok && n < math.MaxInt64/int64(time.Second) && n > math.MinInt64/int64(time.Second) {
				return time.Duration(n) * time.Second, "duration", nil
			}
		}
	}
	return nil, "", fmt.Errorf("%q is not a date, a date and time or a duration", s)
}

func whole(v any, what string) (int64, error) {
	r, ok := v.(*big.Rat)
	if !ok || !r.IsInt() || !r.Num().IsInt64() {
		return 0, fmt.Errorf("%s needs a whole number, got %s", what, text(v))
	}
	return r.Num().Int64(), nil
}

// numbers takes a list, or the arguments themselves.
func numbers(name string, args []any) ([]*big.Rat, error) {
	if len(args) == 1 {
		if l, ok := args[0].([]any); ok {
			args = l
		}
	}
	out := make([]*big.Rat, len(args))
	for i, a := range args {
		r, ok := number(a)
		if !ok {
			return nil, fmt.Errorf("%s needs numbers, got %s", name, kindOf(a))
		}
		out[i] = r
	}
	return out, nil
}

// roundTo rounds to digits after the point. mode is one of even, up, down,
// half up, half down, floor and ceiling.
func roundTo(r *big.Rat, digits int64, mode string) (*big.Rat, error) {
	if digits < -100 || digits > 100 {
		return nil, errors.New("digits must be between -100 and 100")
	}
	unit := new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(max(digits, -digits)), nil))
	if digits < 0 {
		unit.Inv(unit)
	}
	x := new(big.Rat).Mul(r, unit)
	q, rest := new(big.Int).QuoRem(new(big.Int).Abs(x.Num()), x.Denom(), new(big.Int))
	half := new(big.Int).Mul(rest, big.NewInt(2)).Cmp(x.Denom())
	negative := x.Sign() < 0
	away := false
	if rest.Sign() != 0 {
		switch mode {
		case "even":
			away = half > 0 || half == 0 && q.Bit(0) == 1
		case "up":
			away = true
		case "half up":
			away = half >= 0
		case "half down":
			away = half > 0
		case "floor":
			away = negative
		case "ceiling":
			away = !negative
		}
	}
	if away {
		q.Add(q, big.NewInt(1))
	}
	if negative {
		q.Neg(q)
	}
	return new(big.Rat).Quo(new(big.Rat).SetInt(q), unit), nil
}

func init() {
	rounding := func(mode string) function {
		return function{1, 2, []string{"number"}, "number", func(_ *env, a []any) (any, error) {
			r, ok := a[0].(*big.Rat)
			if !ok {
				return nil, fmt.Errorf("rounding needs a number, got %s", kindOf(a[0]))
			}
			digits := int64(0)
			if len(a) > 1 {
				var err error
				if digits, err = whole(a[1], "rounding"); err != nil {
					return nil, err
				}
			}
			return roundTo(r, digits, mode)
		}}
	}
	str := func(min, max int, result string, run func([]string) (any, error)) function {
		return function{min, max, []string{"string"}, result, func(_ *env, a []any) (any, error) {
			s := make([]string, len(a))
			for i, v := range a {
				var ok bool
				if s[i], ok = v.(string); !ok {
					return nil, fmt.Errorf("expected text, got %s", kindOf(v))
				}
			}
			return run(s)
		}}
	}
	list := func(min, max int, args []string, result string, run func(l []any, rest []any) (any, error)) function {
		return function{min, max, args, result, func(_ *env, a []any) (any, error) {
			l, ok := a[0].([]any)
			if !ok {
				return nil, fmt.Errorf("expected a list, got %s", kindOf(a[0]))
			}
			return run(l, a[1:])
		}}
	}
	over := func(name string, pick func([]*big.Rat) (any, error)) function {
		return function{1, -1, []string{"array|number"}, "number", func(_ *env, a []any) (any, error) {
			n, err := numbers(name, a)
			if err != nil {
				return nil, err
			}
			return pick(n)
		}}
	}
	extreme := func(name string, sign int) function {
		return function{1, -1, []string{"array|number|string|date|datetime|duration"}, "any", func(_ *env, a []any) (any, error) {
			if len(a) == 1 {
				if l, ok := a[0].([]any); ok {
					a = l
				}
			}
			var best any
			for _, v := range a {
				v = load(v)
				if best == nil {
					best = v
					continue
				}
				c, err := compare(v, best)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", name, err)
				}
				if c*sign > 0 {
					best = v
				}
			}
			return best, nil
		}}
	}
	clock := func(e *env) (time.Time, error) {
		r, ok := number(e.vars["now"])
		if !ok {
			return time.Time{}, errors.New("no clock here: now() and today() need one")
		}
		f, _ := r.Float64()
		return time.Unix(int64(f), 0).In(Zone), nil
	}
	int64Rat := func(n int) *big.Rat { return new(big.Rat).SetInt64(int64(n)) }

	builtins = map[string]function{
		"not": {1, 1, []string{"bool"}, "bool", func(_ *env, a []any) (any, error) {
			switch x := a[0].(type) {
			case bool:
				return !x, nil
			case nil:
				return nil, nil
			}
			return nil, fmt.Errorf("not needs bool, got %s", kindOf(a[0]))
		}},
		"is defined": {1, 1, nil, "bool", func(_ *env, a []any) (any, error) { return a[0] != nil, nil }},
		"get or else": {2, 2, nil, "any", func(_ *env, a []any) (any, error) {
			if a[0] != nil {
				return a[0], nil
			}
			return a[1], nil
		}},
		"string": {1, 1, nil, "string", func(_ *env, a []any) (any, error) {
			if a[0] == nil {
				return nil, nil
			}
			return text(a[0]), nil
		}},
		"number": {1, 1, []string{"string|number"}, "number", func(_ *env, a []any) (any, error) {
			if s, ok := a[0].(string); ok {
				if regexp.MustCompile(`^-?[0-9]{1,100}(\.[0-9]{1,100})?$`).MatchString(strings.TrimSpace(s)) {
					r, _ := new(big.Rat).SetString(strings.TrimSpace(s))
					return r, nil
				}
				return nil, fmt.Errorf("%q is not a number", s)
			}
			return a[0], nil
		}},

		"now": {0, 0, nil, "datetime", func(e *env, _ []any) (any, error) { return clock(e) }},
		"today": {0, 0, nil, "date", func(e *env, _ []any) (any, error) {
			t, err := clock(e)
			return date{time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, Zone)}, err
		}},
		"date": {1, 3, []string{"string|date|datetime|number"}, "date", func(_ *env, a []any) (any, error) {
			if len(a) == 3 {
				var n [3]int64
				for i := range n {
					var err error
					if n[i], err = whole(a[i], "date"); err != nil {
						return nil, err
					}
				}
				t := time.Date(int(n[0]), time.Month(n[1]), int(n[2]), 0, 0, 0, 0, Zone)
				if int64(t.Year()) != n[0] || int64(t.Month()) != n[1] || int64(t.Day()) != n[2] {
					return nil, errors.New("no such date")
				}
				return date{t}, nil
			}
			v := a[0]
			if s, ok := v.(string); ok && len(a) == 1 {
				var err error
				if v, _, err = temporal(s); err != nil {
					return nil, err
				}
			}
			switch t := v.(type) {
			case date:
				return t, nil
			case time.Time:
				t = t.In(Zone)
				return date{time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, Zone)}, nil
			case nil:
				return nil, nil
			}
			return nil, fmt.Errorf("date needs text, a date or year, month and day; got %s", kindOf(a[0]))
		}},
		"date and time": {1, 1, []string{"string|date|datetime"}, "datetime", func(_ *env, a []any) (any, error) {
			v := a[0]
			if s, ok := v.(string); ok {
				var err error
				if v, _, err = temporal(s); err != nil {
					return nil, err
				}
			}
			switch t := v.(type) {
			case date:
				return t.Time, nil
			case time.Time:
				return t, nil
			case nil:
				return nil, nil
			}
			return nil, fmt.Errorf("%s is not a date and time", text(a[0]))
		}},
		"duration": str(1, 1, "any", func(s []string) (any, error) {
			v, kind, err := temporal(s[0])
			if err == nil && kind != "duration" && kind != "months" {
				err = fmt.Errorf("%q is not a duration", s[0])
			}
			return v, err
		}),

		"count": list(1, 1, []string{"array"}, "number", func(l, _ []any) (any, error) { return int64Rat(len(l)), nil }),
		"sum": over("sum", func(n []*big.Rat) (any, error) {
			total := new(big.Rat)
			for _, x := range n {
				total.Add(total, x)
			}
			return bounded(total)
		}),
		"mean": over("mean", func(n []*big.Rat) (any, error) {
			if len(n) == 0 {
				return nil, nil
			}
			total := new(big.Rat)
			for _, x := range n {
				total.Add(total, x)
			}
			return bounded(total.Quo(total, int64Rat(len(n))))
		}),
		"min": extreme("min", -1), "max": extreme("max", 1),
		"list contains": list(2, 2, []string{"array", "any"}, "bool", func(l, rest []any) (any, error) {
			for _, x := range l {
				if same, err := equal(load(x), rest[0]); err != nil || same {
					return same, err
				}
			}
			return false, nil
		}),
		"index of": list(2, 2, []string{"array", "any"}, "array", func(l, rest []any) (any, error) {
			out := []any{}
			for i, x := range l {
				same, err := equal(load(x), rest[0])
				if err != nil {
					return nil, err
				}
				if same {
					out = append(out, int64Rat(i+1))
				}
			}
			return out, nil
		}),
		"append": list(2, -1, []string{"array", "any"}, "array", func(l, rest []any) (any, error) { return append(slices.Clone(l), rest...), nil }),
		"concatenate": {1, -1, []string{"array"}, "array", func(_ *env, a []any) (any, error) {
			out := []any{}
			for _, x := range a {
				l, ok := x.([]any)
				if !ok {
					return nil, fmt.Errorf("expected a list, got %s", kindOf(x))
				}
				out = append(out, l...)
			}
			return out, nil
		}},
		"reverse": list(1, 1, []string{"array"}, "array", func(l, _ []any) (any, error) {
			l = slices.Clone(l)
			slices.Reverse(l)
			return l, nil
		}),
		"distinct values": list(1, 1, []string{"array"}, "array", func(l, _ []any) (any, error) {
			if len(l) > 2000 {
				return nil, errors.New("list too long for distinct values")
			}
			out := []any{}
			for _, x := range l {
				seen := false
				for _, y := range out {
					same, err := equal(load(x), load(y))
					if err != nil {
						return nil, err
					}
					seen = seen || same
				}
				if !seen {
					out = append(out, x)
				}
			}
			return out, nil
		}),
		"flatten": list(1, 1, []string{"array"}, "array", func(l, _ []any) (any, error) {
			out := []any{}
			var walk func([]any)
			walk = func(l []any) {
				for _, x := range l {
					if sub, ok := x.([]any); ok {
						walk(sub)
					} else {
						out = append(out, x)
					}
				}
			}
			walk(l)
			return out, nil
		}),
		"sort": list(1, 1, []string{"array"}, "array", func(l, _ []any) (any, error) {
			out := make([]any, len(l))
			for i, x := range l {
				out[i] = load(x)
			}
			var failed error
			slices.SortStableFunc(out, func(a, b any) int {
				c, err := compare(a, b)
				if err != nil {
					failed = err
				}
				return c
			})
			return out, failed
		}),
		"all": list(1, 1, []string{"array"}, "bool", func(l, _ []any) (any, error) {
			return !slices.ContainsFunc(l, func(v any) bool { return v != true }), nil
		}),
		"any": list(1, 1, []string{"array"}, "bool", func(l, _ []any) (any, error) { return slices.Contains(l, any(true)), nil }),
		"string join": {1, 2, []string{"array", "string"}, "string", func(_ *env, a []any) (any, error) {
			l, ok := a[0].([]any)
			sep := ""
			if len(a) > 1 {
				sep, _ = a[1].(string)
			}
			if !ok {
				return nil, fmt.Errorf("expected a list, got %s", kindOf(a[0]))
			}
			out := make([]string, len(l))
			for i, x := range l {
				out[i] = text(load(x))
			}
			return strings.Join(out, sep), nil
		}},

		"get value": {2, 2, []string{"object", "string"}, "any", func(_ *env, a []any) (any, error) {
			k, _ := a[1].(string)
			return field(a[0], k)
		}},

		"string length": str(1, 1, "number", func(s []string) (any, error) { return int64Rat(len([]rune(s[0]))), nil }),
		"upper case":    str(1, 1, "string", func(s []string) (any, error) { return strings.ToUpper(s[0]), nil }),
		"lower case":    str(1, 1, "string", func(s []string) (any, error) { return strings.ToLower(s[0]), nil }),
		"trim":          str(1, 1, "string", func(s []string) (any, error) { return strings.TrimSpace(s[0]), nil }),
		"contains":      str(2, 2, "bool", func(s []string) (any, error) { return strings.Contains(s[0], s[1]), nil }),
		"starts with":   str(2, 2, "bool", func(s []string) (any, error) { return strings.HasPrefix(s[0], s[1]), nil }),
		"ends with":     str(2, 2, "bool", func(s []string) (any, error) { return strings.HasSuffix(s[0], s[1]), nil }),
		"split": str(2, 2, "array", func(s []string) (any, error) {
			out := []any{}
			for _, x := range strings.Split(s[0], s[1]) {
				out = append(out, x)
			}
			return out, nil
		}),
		"matches": str(2, 2, "bool", func(s []string) (any, error) {
			re, err := regexp.Compile(s[1])
			if err != nil {
				return nil, err
			}
			return re.MatchString(s[0]), nil
		}),
		"replace": str(3, 3, "string", func(s []string) (any, error) {
			re, err := regexp.Compile(s[1])
			if err != nil {
				return nil, err
			}
			out := re.ReplaceAllString(s[0], s[2])
			if len(out) > 1<<20 {
				return nil, errors.New("text too long")
			}
			return out, nil
		}),
		"substring before": str(2, 2, "string", func(s []string) (any, error) {
			head, _, ok := strings.Cut(s[0], s[1])
			if !ok {
				head = ""
			}
			return head, nil
		}),
		"substring after": str(2, 2, "string", func(s []string) (any, error) { _, tail, _ := strings.Cut(s[0], s[1]); return tail, nil }),
		"substring": {2, 3, []string{"string", "number"}, "string", func(_ *env, a []any) (any, error) {
			s, ok := a[0].(string)
			if !ok {
				return nil, fmt.Errorf("expected text, got %s", kindOf(a[0]))
			}
			r := []rune(s)
			from, err := whole(a[1], "substring")
			if err != nil {
				return nil, err
			}
			if from < 0 {
				from += int64(len(r)) + 1
			}
			from = max(1, min(from, int64(len(r))+1))
			end := int64(len(r))
			if len(a) > 2 {
				n, err := whole(a[2], "substring")
				if err != nil {
					return nil, err
				}
				end = min(end, from-1+max(0, min(n, int64(len(r)))))
			}
			return string(r[from-1 : end]), nil
		}},

		"floor": rounding("floor"), "ceiling": rounding("ceiling"), "decimal": rounding("even"),
		"round": rounding("half up"), "round half up": rounding("half up"), "round half down": rounding("half down"), "round up": rounding("up"), "round down": rounding("down"),
		"abs": {1, 1, []string{"number|duration"}, "any", func(_ *env, a []any) (any, error) {
			switch x := a[0].(type) {
			case *big.Rat:
				return new(big.Rat).Abs(x), nil
			case time.Duration:
				return max(x, -x), nil
			}
			return nil, fmt.Errorf("abs needs a number, got %s", kindOf(a[0]))
		}},
		"modulo": {2, 2, []string{"number"}, "number", func(_ *env, a []any) (any, error) {
			n, err := numbers("modulo", a)
			if err != nil {
				return nil, err
			}
			if n[1].Sign() == 0 {
				return nil, errors.New("division by zero")
			}
			q, err := roundTo(new(big.Rat).Quo(n[0], n[1]), 0, "floor")
			return new(big.Rat).Sub(n[0], q.Mul(q, n[1])), err
		}},
		"even": {1, 1, []string{"number"}, "bool", func(_ *env, a []any) (any, error) { n, err := whole(a[0], "even"); return n%2 == 0, err }},
		"odd":  {1, 1, []string{"number"}, "bool", func(_ *env, a []any) (any, error) { n, err := whole(a[0], "odd"); return n%2 != 0, err }},
	}
	for name := range builtins {
		if strings.Contains(name, " ") {
			spaced = append(spaced, name)
		}
	}
	slices.SortFunc(spaced, func(a, b string) int { return len(b) - len(a) })
}
