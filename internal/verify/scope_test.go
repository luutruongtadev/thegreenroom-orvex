package verify

import (
	"os"
	"testing"
)

func status(t *testing.T, vars []Variable) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, v := range vars {
		out[v.Path] = v.Status + ":" + v.Type + ":" + v.Sources[0]
	}
	return out
}

func TestScopeParallel(t *testing.T) {
	b, err := os.ReadFile("../../examples/review.yaml")
	if err != nil {
		t.Fatal(err)
	}
	src := Source{Format: ".yaml", Source: string(b)}
	for at, want := range map[string]map[string]string{
		"Fork":   {"score": "later:int:Risk", "customer.id": "available:string:Process", "approved": "later:bool:Review"},
		"Risk":   {"customer.level": "elsewhere:string:Loyalty", "score": "later:int:Risk"},
		"Review": {"score": "available:int:Risk", "customer.level": "available:string:Loyalty", "approved": "later:bool:Review"},
		"Done":   {"approved": "available:bool:Review"},
	} {
		vars, err := Scope(src, nil, at)
		if err != nil {
			t.Fatal(err)
		}
		got := status(t, vars)
		for k, v := range want {
			if got[k] != v {
				t.Fatalf("%s %s: got %s want %s", at, k, got[k], v)
			}
		}
	}
}

func TestScopeExclusive(t *testing.T) {
	src := Source{Format: ".yaml", Source: `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Pay}
spec:
  variables: {amount: int, discount: int, payment: object, payment.status: string}
  start: Check
  steps:
    Check:
      type: choice
      routes:
        - {when: "amount > 10", next: Discount}
        - {next: Merge}
    Discount: {type: job, worker: discount, results: {discount: int}, next: Merge}
    Merge: {type: choice, next: Gate}
    Gate:
      type: choice
      routes:
        - {when: "discount > 0", next: Payment}
        - {next: Done}
    Payment: {type: job, worker: pay, results: {status: string}, outputs: {payment.status: status}, next: Done}
    Done: {type: end}
`}
	vars, err := Scope(src, map[string]string{"extra": "bool"}, "Gate")
	if err != nil {
		t.Fatal(err)
	}
	got := status(t, vars)
	for k, v := range map[string]string{"amount": "available:int:Process", "discount": "partial:int:Discount", "payment.status": "later:string:Payment", "extra": "available:bool:Process"} {
		if got[k] != v {
			t.Fatalf("%s: got %s want %s", k, got[k], v)
		}
	}
	if _, err := Scope(src, nil, "Missing"); err == nil {
		t.Fatal("accepted unknown step")
	}
	if _, err := Scope(src, map[string]string{"amount": "string"}, "Gate"); err == nil {
		t.Fatal("accepted conflicting declaration")
	}
}
