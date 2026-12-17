package workflow

import (
	"os"
	"strings"
	"testing"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/bpmn"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
)

func TestInvalidNative(t *testing.T) {
	data, err := os.ReadFile("../../examples/payment.orvex.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range [][3]string{
		{"orvex/v1", "orvex/v2", "apiVersion"},
		{"Done:", "Check:", "duplicate"},
		{"next: Done", "next: Missing", "Missing"},
		{"retries: 3", "retries: -1", "retries"},
		{"worker:", "workerr:", "workerr"},
	} {
		_, err := Compile(strings.NewReader(strings.Replace(string(data), tc[0], tc[1], 1)), ".yaml")
		if err == nil || !strings.Contains(err.Error(), tc[2]) {
			t.Errorf("%v: %v", tc, err)
		}
	}
}

func TestConditionsPreservedButBlocked(t *testing.T) {
	native, err := parseNative(strings.NewReader(`apiVersion: orvex/v1
kind: Workflow
metadata: {id: w}
spec:
  start: a
  steps:
    a: {type: task, next: b, when: 'amount > 10'}
    b: {type: end}`))
	if err != nil {
		t.Fatal(err)
	}
	xml, err := bpmn.Parse(strings.NewReader(`<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:zeebe="http://camunda.org/schema/zeebe/1.0">
<process id="w"><startEvent id="a"/><endEvent id="b"/>
<sequenceFlow id="f" sourceRef="a" targetRef="b"><conditionExpression>=amount &gt; 10</conditionExpression></sequenceFlow>
</process></definitions>`))
	if err != nil {
		t.Fatal(err)
	}
	for i, g := range []*ir.Workflow{native, xml} {
		x := g.Edges[0].Condition
		if x == nil || x.Language != []string{"cel", "feel"}[i] || x.Source != []string{"amount > 10", "=amount > 10"}[i] || x.Line <= 0 || x.Column <= 0 {
			t.Fatalf("condition: %+v", x)
		}
		if _, err := g.Compile(); err == nil || !strings.Contains(err.Error(), x.Language) {
			t.Fatalf("expected unsupported condition, got %v", err)
		}
	}
}
