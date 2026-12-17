package verify

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/expression"
)

// Generate preserves hand-authored cases and varies one integer at a time.
// The first case supplies the other inputs and the initial virtual clock.
func Generate(ctx context.Context, req Request) (Suite, error) {
	p, err := prepare(req)
	if err != nil {
		return Suite{}, err
	}
	points := map[string][]int64{}
	collect := func(test expression.Condition) {
		for _, t := range expression.Thresholds(test) {
			k := t.Variable
			if p.before.Types[k] == "int" && p.after.Types[k] == "int" {
				points[k] = appendBoundary(points[k], t.Value)
			}
		}
	}
	for _, m := range []Program{p.before, p.after} {
		for _, s := range m.plan.Steps {
			for _, r := range m.routes[s.ID] {
				collect(r.test)
			}
			for _, r := range m.rules[s.ID] {
				collect(r.test)
			}
		}
	}
	for _, test := range p.policies {
		collect(test)
	}
	if len(points) == 0 {
		return Suite{}, fmt.Errorf("no direct integer comparisons on variables declared in both versions")
	}

	out := req.Suite
	out.Cases = slices.Clone(out.Cases)
	seed := Case{Variables: map[string]any{}}
	ids := map[string]bool{}
	seen := map[[32]byte]bool{}
	record := func(c Case) (bool, error) {
		c.ID = ""
		data, err := json.Marshal(c)
		if err != nil {
			return false, err
		}
		key := sha256.Sum256(data)
		if seen[key] {
			return false, nil
		}
		seen[key] = true
		return true, nil
	}
	for i, c := range out.Cases {
		if c.ID == "" || ids[c.ID] {
			return Suite{}, fmt.Errorf("missing or duplicate case id %q", c.ID)
		}
		ids[c.ID] = true
		if _, err := Values(c.Variables, p.before.Types); err != nil {
			return Suite{}, fmt.Errorf("%s before: %w", c.ID, err)
		}
		c.Variables, err = Values(c.Variables, p.after.Types)
		if err != nil {
			return Suite{}, fmt.Errorf("%s after: %w", c.ID, err)
		}
		if _, err := record(c); err != nil {
			return Suite{}, err
		}
		if i == 0 {
			seed = c
		}
	}
	// Bound expansion even for a large seed with nested fields.
	budget := 4 << 20
	for _, k := range slices.Sorted(maps.Keys(points)) {
		values := points[k]
		slices.Sort(values)
		for _, v := range slices.Compact(values) {
			if err := ctx.Err(); err != nil {
				return Suite{}, err
			}
			c := Case{Now: seed.Now, Variables: maps.Clone(seed.Variables)}
			if k == "now" {
				c.Now = v
			} else {
				c.Variables[k] = v
			}
			fresh, err := record(c)
			if err != nil {
				return Suite{}, err
			}
			if !fresh {
				continue
			}
			base := fmt.Sprintf("boundary-%s-%d", k, v)
			c.ID = base
			for suffix := 2; ids[c.ID]; suffix++ {
				c.ID = fmt.Sprintf("%s-%d", base, suffix)
			}
			ids[c.ID] = true
			data, err := json.Marshal(c)
			if err != nil {
				return Suite{}, err
			}
			budget -= len(data)
			if budget < 0 {
				return Suite{}, fmt.Errorf("generated cases exceed 4 MiB, reduce the seed or split the workflow")
			}
			out.Cases = append(out.Cases, c)
		}
	}
	return out, nil
}
