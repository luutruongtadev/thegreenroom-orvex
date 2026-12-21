package verify

import (
	"context"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type Finding struct {
	Version, Step, Route, Status, Variable string
	Boundaries                             []int64
}

var atom = regexp.MustCompile(`^([A-Za-z_][A-Za-z_0-9]*)\s*(?:>=|<=|>|<|==|=|!=)\s*(-?(?:0|[1-9][0-9]*))$`)

// Between consecutive integer thresholds every supported predicate is constant.
// Testing each threshold and its neighbors therefore covers every truth pattern.
func boundaries(rs []route) (string, []int64) {
	var name string
	var points []int64
	for _, r := range rs {
		src := strings.TrimSpace(r.Condition.Source)
		if strings.EqualFold(r.Condition.Language, "feel") {
			src = strings.TrimPrefix(src, "=")
		}
		for _, part := range strings.Split(src, "&&") {
			match := atom.FindStringSubmatch(strings.TrimSpace(part))
			if match == nil || (name != "" && name != match[1]) || len(points) >= 192 {
				return "", nil
			}
			name = match[1]
			n, err := strconv.ParseInt(match[2], 10, 64)
			if err != nil {
				return "", nil
			}
			points = appendBoundary(points, n)
		}
	}
	slices.Sort(points)
	return name, slices.Compact(points)
}

func (m Program) analyze(ctx context.Context, version string) []Finding {
	var findings []Finding
	for _, s := range m.plan.Steps {
		rs := m.routes[s.ID]
		if s.Kind != "exclusiveGateway" || len(rs) < 2 {
			continue
		}
		guards := rs[:len(rs)-1]
		name, points := boundaries(guards)
		if name == "" {
			findings = append(findings, Finding{Version: version, Step: s.ID, Status: "unanalyzed"})
			continue
		}
		covered := map[int64]bool{}
		for _, r := range guards {
			matched, overlap, reachable := false, false, false
			status := "clear"
			for _, v := range points {
				ok, err := r.test.Evaluate(ctx, map[string]any{name: v})
				if err != nil {
					status = "unanalyzed"
					break
				}
				if ok {
					matched = true
					overlap = overlap || covered[v]
					reachable = reachable || !covered[v]
					covered[v] = true
				}
			}
			if status != "unanalyzed" {
				switch {
				case !matched:
					status = "contradiction"
				case !reachable:
					status = "shadowed"
				case overlap:
					status = "overlap"
				}
			}
			findings = append(findings, Finding{version, s.ID, r.ID, status, name, points})
			if status == "unanalyzed" {
				break
			}
		}
	}
	return findings
}

func appendBoundary(points []int64, n int64) []int64 {
	if n > math.MinInt64 {
		points = append(points, n-1)
	}
	points = append(points, n)
	if n < math.MaxInt64 {
		points = append(points, n+1)
	}
	return points
}
