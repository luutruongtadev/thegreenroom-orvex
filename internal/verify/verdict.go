package verify

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	Pass         = "PASS"
	Fail         = "FAIL"
	Unsupported  = "UNSUPPORTED"
	Inconclusive = "INCONCLUSIVE"
)

// Blocked runs never convey a successful verdict. Distinguish unsupported
// model constructs from incomplete inputs, invalid assertions and timeouts.
func Blocked(err error) string {
	text := strings.ToLower(err.Error())
	for _, word := range []string{"unsupported", "not supported", "not implemented", "only supports", "only a single decision table"} {
		if strings.Contains(text, word) {
			return Unsupported
		}
	}
	return Inconclusive
}

type Impact struct {
	Element
	Added       bool     `json:"added"`
	Explanation string   `json:"explanation,omitempty"`
	Cases       []string `json:"cases"`
}

var bound = regexp.MustCompile(`^([a-zA-Z_][a-zA-Z_0-9]*)\s*(>=|>)\s*(-?[0-9]+)$`)

func lowerBound(expr string) (string, int64, bool) {
	m := bound.FindStringSubmatch(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(expr), "=")))
	if m == nil {
		return "", 0, false
	}
	v, err := strconv.ParseInt(m[3], 10, 64)
	if err != nil || m[2] == ">" && v == math.MaxInt64 {
		return "", 0, false
	}
	if m[2] == ">" {
		v++
	}
	return m[1], v, true
}

// Only describe a routing interval when there is no earlier condition
// that might mask it. Variables refer to the value at the gateway.
func explain(a, b Program, e Element) string {
	if e.Kind != "flow" || e.Removed || len(a.routes[e.Source]) != 2 || len(b.routes[e.Source]) != 2 {
		return ""
	}
	old, next := a.routes[e.Source][0], b.routes[e.Source][0]
	if a.routes[e.Source][1].test != nil || b.routes[e.Source][1].test != nil || old.ID != e.ID || next.ID != e.ID || old.Target != next.Target {
		return ""
	}
	x, l, ok := lowerBound(e.Previous)
	y, h, valid := lowerBound(e.Condition)
	if !ok || !valid || x != y || l == h || a.Types[x] != "int" || b.Types[x] != "int" {
		return ""
	}
	target := e.Target
	if l < h {
		target = b.routes[e.Source][1].Target
	}
	return fmt.Sprintf("At %s, %s from %d through %d now routes to %s.", e.Source, x, min(l, h), max(l, h)-1, target)
}
func (r *Report) impact(a, b Program, old, next map[string]item) {
	for _, e := range changes(old, next) {
		_, exists := old[e.Kind+":"+e.ID]
		var affected []string
		for _, c := range r.Cases {
			if c.BeforeSkipped {
				continue
			}
			hitA, hitB := exists && touched(e, c.Before, old), !e.Removed && touched(e, c.After, next)
			if hitA != hitB || hitA && hitB && c.Changed {
				affected = append(affected, c.ID)
			}
		}
		r.Impacts = append(r.Impacts, Impact{e, !exists, explain(a, b, e), affected})
	}
}

func (r *Result) verdict(policies []Policy) {
	r.Status = Pass
	if len(r.After.Missing) == 0 {
		return
	}
	r.Status = Fail
	mark := func(id string) {
		if id != "" && !slices.Contains(r.FailedElements, id) {
			r.FailedElements = append(r.FailedElements, id)
		}
	}
	for _, a := range r.Asserts {
		if !a.Pass {
			for _, id := range a.Elements {
				mark(id)
			}
		}
	}
	for _, p := range policies {
		for _, reason := range r.After.Missing {
			if p.Forbid != "" && reason == "forbidden "+p.Forbid {
				mark(p.Forbid)
			}
			if p.Require != "" && (reason == p.Require || strings.HasPrefix(reason, p.Require+" must ") || reason == p.Require+" exceeded execution limit") {
				mark(p.Require)
				if reason == p.Require+" must complete before "+p.Before {
					mark(p.Before)
				}
			}
			if p.At != "" && (strings.HasPrefix(reason, p.At+" variable ") || reason == "missing checkpoint "+p.At) {
				mark(p.At)
			}
		}
	}
	if r.After.Incident != "" {
		mark(r.After.Incident)
	}
	for _, id := range r.Stop {
		if len(r.After.Waiting) == 0 {
			mark(id)
		}
	}
}
