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

// Generate preserves hand-authored cases and combines boundaries and explicit domains.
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
	for _, m := range append(p.before.All(), p.after.All()...) {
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
	if len(points) == 0 && len(req.Suite.Domains) == 0 {
		return Suite{}, fmt.Errorf("no direct integer comparisons on variables declared in both versions")
	}

	out := req.Suite
	out.Cases = slices.Clone(out.Cases)
	seed := Case{Variables: map[string]any{}}
	ids := map[string]bool{}
	seen := map[[32]byte]bool{}
	record := func(c Case) (bool, error) {
		c.ID = ""
		c.Expect = nil // Expectations do not change the input scenario.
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
	domains := maps.Clone(out.Domains)
	if domains == nil {
		domains = map[string][]any{}
	}
	for k, values := range points {
		slices.Sort(values)
		domains[k] = slices.Clone(domains[k])
		for _, v := range slices.Compact(values) {
			domains[k] = append(domains[k], v)
		}
	}
	keys := slices.Sorted(maps.Keys(domains))
	total := 1
	for _, k := range keys {
		if len(domains[k]) == 0 || len(domains[k]) > 512/total {
			return Suite{}, fmt.Errorf("use nonempty domains with at most 512 combinations")
		}
		total *= len(domains[k])
	}
	for index := 0; index < total; index++ {
		if err := ctx.Err(); err != nil {
			return Suite{}, err
		}
		c := Case{Now: seed.Now, Variables: maps.Clone(seed.Variables)}
		base := fmt.Sprintf("combination-%d", index+1)
		n := index
		for _, k := range keys {
			d := domains[k]
			v, err := Normalize(d[n%len(d)])
			if err != nil {
				return Suite{}, err
			}
			n /= len(d)
			if k == "now" {
				sec, ok := v.(int64)
				if !ok {
					return Suite{}, fmt.Errorf("now must be integer")
				}
				c.Now = sec
			} else {
				c.Variables[k] = v
			}
			if len(keys) == 1 && len(out.Domains) == 0 {
				base = fmt.Sprintf("boundary-%s-%d", k, v)
			}
		}
		for _, types := range []map[string]string{p.before.Types, p.after.Types} {
			if _, err := Values(c.Variables, types); err != nil {
				return Suite{}, err
			}
		}
		fresh, err := record(c)
		if err != nil {
			return Suite{}, err
		}
		if !fresh {
			continue
		}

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
	return out, nil
}
