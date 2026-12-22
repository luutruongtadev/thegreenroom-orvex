package schedule

import (
	"testing"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/feel"
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestSchedules(t *testing.T) {
	now := at("2026-12-22T09:30:15Z") // a Tuesday
	for spec, want := range map[string][2]string{
		"2026-12-24T09:00:00+07:00":   {"2026-12-24T02:00:00Z", ""},
		"2020-01-01":                  {"2020-01-01T00:00:00Z", ""},
		"R/PT1H":                      {"2026-12-22T10:30:15Z", "2026-12-22T11:30:15Z"},
		"R3/2026-12-22T08:00:00Z/P1D": {"2026-12-22T08:00:00Z", "2026-12-23T08:00:00Z"},
		"0 8 * * MON-FRI":             {"2026-12-23T08:00:00Z", "2026-12-24T08:00:00Z"},
		"*/15 * * * *":                {"2026-12-22T09:45:00Z", "2026-12-22T10:00:00Z"},
		"30 0 9 1 * ?":                {"2027-01-01T09:00:30Z", "2027-02-01T09:00:30Z"},
		"0 0 29 2 *":                  {"2028-02-29T00:00:00Z", "2032-02-29T00:00:00Z"},
		"0 0 13 * 5":                  {"2026-12-25T00:00:00Z", "2027-01-01T00:00:00Z"},
		"0 0 * * 7":                   {"2026-12-27T00:00:00Z", "2027-01-03T00:00:00Z"},
		"@monthly":                    {"2027-01-01T00:00:00Z", "2027-02-01T00:00:00Z"},
	} {
		s, err := Parse(spec)
		if err != nil {
			t.Errorf("%s: %v", spec, err)
			continue
		}
		first := s.First(now)
		if first.UTC().Format(time.RFC3339) != want[0] {
			t.Errorf("%s first %s, want %s", spec, first.UTC(), want[0])
		}
		from := now
		if first.After(now) {
			from = first
		}
		next := s.Next(first, from)
		if got := next.UTC().Format(time.RFC3339); next.IsZero() != (want[1] == "") || want[1] != "" && got != want[1] {
			t.Errorf("%s next %s, want %s", spec, got, want[1])
		}
	}
	s, _ := Parse("R/PT1H")
	if got := s.Next(now, now.Add(5*time.Hour+time.Minute)); !got.Equal(now.Add(6 * time.Hour)) {
		t.Error("missed firings must collapse into one", got)
	}
	for _, bad := range []string{"", "soon", "R/PT0S", "R0/PT1H", "* * *", "61 * * * *", "0 0 30 2 *", "0 0 * * MON-", "R/P1M", "*/0 * * * *"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestCronInZone(t *testing.T) {
	old := feel.Zone
	defer func() { feel.Zone = old }()
	feel.Zone, _ = time.LoadLocation("Asia/Ho_Chi_Minh")
	s, _ := Parse("0 8 * * *")
	if got := s.First(at("2026-12-22T00:30:00Z")); !got.Equal(at("2026-12-22T01:00:00Z")) {
		t.Fatal(got)
	}
	// 02:30 does not exist on the night clocks go forward.
	feel.Zone, _ = time.LoadLocation("America/New_York")
	s, _ = Parse("30 2 * * *")
	if got := s.First(at("2026-03-08T05:00:00Z")); !got.Equal(at("2026-03-09T06:30:00Z")) {
		t.Fatal(got)
	}
}
