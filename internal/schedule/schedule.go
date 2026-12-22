// Package schedule works out when a process starts by itself: on a date,
// in a cycle, or on a cron expression.
package schedule

import (
	"fmt"
	"math/bits"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/feel"
)

// Spec is a parsed schedule.
type Spec struct {
	// Count is how many times it fires, or -1 for no end.
	Count int
	first time.Time
	every time.Duration
	cron  *cron
}

var cycle = regexp.MustCompile(`^R(\d*)/(?:([^/P]+)/)?(P[^/]+)$`)

// Parse reads what a timer start event may hold: 2026-12-24T09:00:00+07:00,
// R/P1D, R5/2026-01-01T08:00:00Z/PT1H, a cron expression of five fields or
// six with seconds, or @hourly, @daily, @weekly, @monthly and @yearly.
func Parse(s string) (Spec, error) {
	s = strings.TrimSpace(s)
	if m := cycle.FindStringSubmatch(s); m != nil {
		out := Spec{Count: -1}
		if m[1] != "" {
			n, err := strconv.Atoi(m[1])
			if err != nil || n < 1 || n > 1_000_000 {
				return out, fmt.Errorf("invalid repetition count in %q", s)
			}
			out.Count = n
		}
		x, err := feel.Compile(strconv.Quote(m[3]), nil)
		if err != nil {
			return out, err
		}
		seconds, err := x.Seconds(nil, nil)
		if err != nil {
			return out, fmt.Errorf("schedule %q: %w", s, err)
		}
		if seconds < 1 || seconds > 100*366*86400 {
			return out, fmt.Errorf("schedule %q: the interval must be between a second and a hundred years", s)
		}
		out.every = time.Duration(seconds) * time.Second
		if m[2] != "" {
			if out.first, err = feel.ParseTime(m[2]); err != nil {
				return out, fmt.Errorf("schedule %q: %w", s, err)
			}
		}
		return out, nil
	}
	if at, err := feel.ParseTime(s); err == nil {
		return Spec{Count: 1, first: at}, nil
	}
	c, err := parseCron(s)
	if err != nil {
		return Spec{}, fmt.Errorf("schedule %q is not a date, a cycle such as R/P1D or a cron expression: %w", s, err)
	}
	return Spec{Count: -1, cron: c}, nil
}

// First is when a schedule that begins now fires first.
func (s Spec) First(now time.Time) time.Time {
	if !s.first.IsZero() {
		return s.first
	}
	return s.Next(now, now)
}

// Next is the first firing after now, given the last one. Firings missed
// in between are skipped. It is zero when there is none.
func (s Spec) Next(last, now time.Time) time.Time {
	if s.cron != nil {
		return s.cron.next(now)
	}
	if s.every == 0 {
		return time.Time{}
	}
	next := last.Add(s.every)
	if !next.After(now) {
		next = next.Add(now.Sub(next).Truncate(s.every) + s.every)
	}
	return next
}

type cron struct {
	second, minute, hour, day, month, weekday uint64
	// anyDay and anyWeekday are fields left open. When both are set, a day
	// matching either fires, as cron does.
	anyDay, anyWeekday bool
}

var aliases = map[string]string{"@yearly": "0 0 1 1 *", "@annually": "0 0 1 1 *", "@monthly": "0 0 1 * *", "@weekly": "0 0 * * 0", "@daily": "0 0 * * *", "@midnight": "0 0 * * *", "@hourly": "0 * * * *"}

var (
	monthNames = []string{"", "JAN", "FEB", "MAR", "APR", "MAY", "JUN", "JUL", "AUG", "SEP", "OCT", "NOV", "DEC"}
	dayNames   = []string{"SUN", "MON", "TUE", "WED", "THU", "FRI", "SAT"}
)

func parseCron(s string) (*cron, error) {
	if full, ok := aliases[strings.ToLower(s)]; ok {
		s = full
	}
	f := strings.Fields(s)
	if len(f) == 5 {
		f = append([]string{"0"}, f...)
	}
	if len(f) != 6 {
		return nil, fmt.Errorf("cron needs five fields, or six with seconds")
	}
	c := &cron{anyDay: open(f[3]), anyWeekday: open(f[5])}
	for i, x := range []struct {
		dst      *uint64
		min, max int
		names    []string
	}{{&c.second, 0, 59, nil}, {&c.minute, 0, 59, nil}, {&c.hour, 0, 23, nil}, {&c.day, 1, 31, nil}, {&c.month, 1, 12, monthNames}, {&c.weekday, 0, 7, dayNames}} {
		set, err := field(f[i], x.min, x.max, x.names)
		if err != nil {
			return nil, err
		}
		*x.dst = set
	}
	if c.weekday&(1<<7) != 0 {
		c.weekday |= 1 // 7 is Sunday too
	}
	if c.next(time.Unix(0, 0)).IsZero() {
		return nil, fmt.Errorf("cron names a day that never comes")
	}
	return c, nil
}

func open(f string) bool { return f == "*" || f == "?" }

func field(f string, low, high int, names []string) (uint64, error) {
	bad := fmt.Errorf("invalid cron field %q", f)
	number := func(s string) (int, bool) {
		for i, name := range names {
			if name != "" && strings.EqualFold(s, name) {
				return i, true
			}
		}
		n, err := strconv.Atoi(s)
		return n, err == nil && n >= low && n <= high
	}
	var set uint64
	for _, part := range strings.Split(f, ",") {
		body, stride, stepped := strings.Cut(part, "/")
		step := 1
		if stepped {
			n, err := strconv.Atoi(stride)
			if err != nil || n < 1 || n > high {
				return 0, bad
			}
			step = n
		}
		from, to := low, high
		if !open(body) {
			a, b, ranged := strings.Cut(body, "-")
			var ok bool
			if from, ok = number(a); !ok {
				return 0, bad
			}
			if to = from; ranged {
				if to, ok = number(b); !ok || to < from {
					return 0, bad
				}
			} else if stepped {
				to = high
			}
		}
		for n := from; n <= to; n += step {
			set |= 1 << n
		}
	}
	return set, nil
}

// next walks forward from the largest unit that does not match. Local
// times a clock change skips do not exist and do not fire.
func (c *cron) next(now time.Time) time.Time {
	t := now.In(feel.Zone).Truncate(time.Second).Add(time.Second)
	limit := t.AddDate(9, 0, 0) // 29 February at a century's turn
	for t.Before(limit) {
		y, m, d := t.Date()
		switch {
		case c.month&(1<<m) == 0:
			t = forward(t, time.Date(y, m+1, 1, 0, 0, 0, 0, feel.Zone))
		case !c.onDay(t):
			t = forward(t, time.Date(y, m, d+1, 0, 0, 0, 0, feel.Zone))
		case c.hour&(1<<t.Hour()) == 0:
			t = t.Truncate(time.Minute).Add(time.Duration(60-t.Minute()) * time.Minute)
		case c.minute&(1<<t.Minute()) == 0:
			t = t.Truncate(time.Minute).Add(time.Minute)
		case c.second&(1<<t.Second()) == 0:
			rest := c.second >> t.Second()
			if rest == 0 {
				t = t.Truncate(time.Minute).Add(time.Minute)
			} else {
				t = t.Add(time.Duration(bits.TrailingZeros64(rest)) * time.Second)
			}
		default:
			return t
		}
	}
	return time.Time{}
}

// forward keeps the search moving when midnight itself does not exist.
func forward(from, to time.Time) time.Time {
	if to.After(from) {
		return to
	}
	return from.Add(time.Hour)
}

func (c *cron) onDay(t time.Time) bool {
	day, weekday := c.day&(1<<t.Day()) != 0, c.weekday&(1<<t.Weekday()) != 0
	switch {
	case c.anyDay:
		return weekday
	case c.anyWeekday:
		return day
	}
	return day || weekday
}
