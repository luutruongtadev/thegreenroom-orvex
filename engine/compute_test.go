package engine

import (
	"reflect"
	"strings"
	"testing"
)

func TestDecimalsAndMappings(t *testing.T) {
	f := newFlow(t)
	d := yamlFlow("Price", "lines: array, rate: number, total: number, due: string, ok: bool", `
    A:
      type: job
      worker: quote
      inputs: {subtotal: "= sum(for l in lines return l.price * l.qty)", big: "= count(lines) > 1"}
      results: {discount: number}
      outputs: {total: "= round(sum(for l in lines return l.price * l.qty) * (1 + rate) - discount, 2)", due: "= today() + duration(\"P7D\")"}
      next: G
    G: {type: choice, routes: [{when: "total > 100.5 and date(due) > today()", next: Done}, {next: Low}]}
    Low: {type: end}
    Done: {type: end}
`)
	d.Source = strings.Replace(d.Source, "spec:\n", "spec:\n  expressionLanguage: feel\n", 1)
	dep := f.deploy(d)
	vars := map[string]any{"rate": 0.1, "lines": []any{map[string]any{"price": 10.05, "qty": 10}, map[string]any{"price": 0.1, "qty": 3}}}
	i := f.start(dep, vars)
	c, err := f.e.ClaimStep(f.ctx, f.tenant, i.ID, "A", "quote")
	f.check(err)
	// 100.5 + 0.3, exactly.
	if !reflect.DeepEqual(c.Variables, map[string]any{"subtotal": 100.8, "big": true}) {
		t.Fatal(c.Variables)
	}
	_, err = f.e.Complete(f.ctx, f.tenant, i.ID, Command{Step: "A", Revision: c.Revision, Lease: c.Lease, Output: map[string]any{"discount": 1.375}})
	f.check(err)
	i = f.ended(i.ID, d, nil, "S", "A", "G", "Done")
	if i.Variables["total"] != 109.51 || len(i.Variables["due"].(string)) != 10 {
		t.Fatal(i.Variables)
	}
}
