package feel

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var schema = map[string]string{"amount": "int", "rate": "number", "name": "string", "ok": "bool", "due": "string", "lines": "array", "order": "object", "order.total": "number", "order.id": "string", "missing": "string"}

func vars() map[string]any {
	return map[string]any{
		"amount": int64(20), "rate": 0.1, "name": "Ana", "ok": true, "due": "2026-12-25",
		"now":   time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC).Unix(),
		"lines": []any{map[string]any{"price": int64(10), "qty": int64(2), "kind": "a"}, map[string]any{"price": 2.5, "qty": int64(4), "kind": "b"}},
		"order": map[string]any{"total": 99.5, "id": "X1", "tags": []any{"vip"}},
	}
}

func TestEval(t *testing.T) {
	for src, want := range map[string]string{
		`= amount > 10 and ok`:                               `true`,
		`0.1 + 0.2 = 0.3`:                                    `true`,
		`rate * 3`:                                           `0.3`,
		`1 / 3 * 3 = 1`:                                      `true`,
		`2 ** 10 - -1`:                                       `1025`,
		`amount * (1 + rate)`:                                `22`,
		`order.total + 0.5`:                                  `100`,
		`"Hi " + name`:                                       `"Hi Ana"`,
		`amount between 1 and 20`:                            `true`,
		`amount in (1..20)`:                                  `false`,
		`amount in [1..20]`:                                  `true`,
		`amount in (5, > 15)`:                                `true`,
		`name in ("Bob", "Ana")`:                             `true`,
		`name in ["Bob"]`:                                    `false`,
		`if amount > 5 then "big" else 0`:                    `"big"`,
		`sum(lines.price)`:                                   `12.5`,
		`sum(for l in lines return l.price * l.qty)`:         `30`,
		`count(lines[price > 5])`:                            `1`,
		`lines[1].kind + lines[-1].kind`:                     `"ab"`,
		`lines[item.kind = "b"][1].qty`:                      `4`,
		`some l in lines satisfies l.qty > 3`:                `true`,
		`every l in lines satisfies l.qty > 3`:               `false`,
		`for i in 1..3 return i * i`:                         `[1,4,9]`,
		`for a in [1,2], b in [10] return a + b`:             `[11,12]`,
		`{a: 1, b: a + 1}.b`:                                 `2`,
		`list contains(order.tags, "vip")`:                   `true`,
		`missing = null`:                                     `true`,
		`is defined(missing) or ok`:                          `true`,
		`not(ok)`:                                            `false`,
		`missing = null and not(missing = "x")`:              `true`,
		`today()`:                                            `"2026-12-22"`,
		`date(due) - today()`:                                `"P3D"`,
		`date(due) > today() + duration("P2D")`:              `true`,
		`(date(due) - today()).days`:                         `3`,
		`date("2026-01-31") + duration("P1M")`:               `"2026-02-28"`,
		`now() + @"PT90M"`:                                   `"2026-12-22T10:30:00Z"`,
		`date(2026, 12, 25).weekday`:                         `5`,
		`date and time("2026-12-22T16:00:00+07:00") = now()`: `true`,
		`duration("P1DT2H") / 2`:                             `"PT13H"`,
		`round(2.345, 2)`:                                    `2.35`,
		`round(-2.5)`:                                        `-3`,
		`decimal(2.5, 0)`:                                    `2`,
		`floor(-1.1) + ceiling(1.1)`:                         `0`,
		`round down(1.999, 1)`:                               `1.9`,
		`modulo(-5, 3)`:                                      `1`,
		`string(1/4) + upper case("x")`:                      `"0.25X"`,
		`number("1.50") + 1`:                                 `2.5`,
		`substring("hóa đơn", 5)`:                            `"đơn"`,
		`string join(["a","b"], "-")`:                        `"a-b"`,
		`max(1, 3, 2) + min([4, 2])`:                         `5`,
		`max([date("2026-01-01"), date("2026-02-01")])`:      `"2026-02-01"`,
		`mean([1,2])`:                                        `1.5`,
		`distinct values([1, 1.0, 2])`:                       `[1,2]`,
		`sort([3,1,2])`:                                      `[1,2,3]`,
		`append([1], 2)`:                                     `[1,2]`,
		`starts with(name, "A") and matches(name, "^A.a$")`:  `true`,
	} {
		x, err := Compile(src, schema)
		if err != nil {
			t.Errorf("%s: %v", src, err)
			continue
		}
		v, err := x.Eval(context.Background(), vars())
		raw, _ := json.Marshal(v)
		if err != nil || string(raw) != want {
			t.Errorf("%s = %s, want %s (%v)", src, raw, want, err)
		}
	}
}

func TestRefused(t *testing.T) {
	for src, want := range map[string]string{
		`unknown > 1`:                  "unknown variable",
		`amount == 1`:                  "single =",
		`amount > "x"`:                 "compares number with string",
		`name + 1`:                     "cannot compute",
		`amount and ok`:                "needs bool",
		`foo(1)`:                       "unknown function",
		`count()`:                      "arguments",
		`round("x")`:                   "needs number",
		`amount >`:                     "expected a value",
		`(amount`:                      `expected ")"`,
		`1.5.2`:                        "unexpected \".2\"",
		`"abc`:                         "unfinished",
		`@"soon"`:                      "is not a date",
		`if ok then 1`:                 `expected "else"`,
		`today().hour`:                 "has no hour",
		`amount > 1 ; ok`:              "unexpected",
		strings.Repeat("(", 200) + "1": "too deeply",
	} {
		if _, err := Compile(src, schema); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %s", src, err, want)
		}
	}
	for src, want := range map[string]string{
		`amount / 0`:     "division by zero",
		`missing < "a"`:  "cannot compare null",
		`order.tags > 1`: "cannot compare array",
		`sum(for a in 1..1000, b in 1..1000 return a * b)`: "too long",
		`9 ** 999 ** 9`:     "out of range",
		`date(2026, 2, 30)`: "no such date",
	} {
		x, err := Compile(src, schema)
		if err != nil {
			t.Errorf("%s: %v", src, err)
			continue
		}
		if v, err := x.Eval(context.Background(), vars()); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s = %v, %v, want %s", src, v, err, want)
		}
	}
}

func TestMoments(t *testing.T) {
	x, err := Compile(`date(due) + duration("PT9H")`, schema)
	if err != nil {
		t.Fatal(err)
	}
	// A date plus hours stays a date: dates have no time of day.
	if got, err := x.Time(context.Background(), vars()); err != nil || got.Format(time.RFC3339) != "2026-12-25T00:00:00Z" {
		t.Fatal(got, err)
	}
	x, _ = Compile(`date and time(due) - now()`, schema)
	if s, err := x.Seconds(context.Background(), vars()); err != nil || s != 2*86400+15*3600 {
		t.Fatal(s, err)
	}
	if _, err := ParseTime("P1D"); err == nil {
		t.Fatal("a duration is not a moment")
	}
}

func FuzzCompile(f *testing.F) {
	for _, s := range []string{`amount in [1..2)`, `for a in [1] return a[a]`, `{a:{b:1}}.a.b`, `"\u00e1" + name`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		x, err := Compile(src, schema)
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			x.Eval(ctx, vars())
		}
	})
}
