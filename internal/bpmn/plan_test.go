package bpmn

import (
	"os"
	"strings"
	"testing"
)

func TestInvoice(t *testing.T) {
	data, err := os.ReadFile("../../examples/payment.bpmn")
	if err != nil {
		t.Fatal(err)
	}
	xml := string(data)
	plan, err := Compile(strings.NewReader(xml))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Steps) != 4 || plan.Steps[1].Worker != "check-invoice" || plan.Steps[1].Retries != "3" {
		t.Fatalf("unexpected trace: %+v", plan)
	}
	for _, change := range [][2]string{
		{"targetRef=\"Done\"", "targetRef=\"Missing\""},
		{"id=\"Done\"", "id=\"Check\""},
		{"userTask", "eventBasedGateway"},
		{"zeebe:taskDefinition", "zeebe:ioMapping"},
	} {
		if _, err := Compile(strings.NewReader(strings.Replace(xml, change[0], change[1], 1))); err == nil {
			t.Errorf("accepted %s", change[1])
		}
	}
}

func TestJoinWaitsForBothBranches(t *testing.T) {
	const diagram = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="p">
 <startEvent id="s"/><parallelGateway id="fork"/><task id="work"/>
 <parallelGateway id="join"/><endEvent id="e"/>
 <sequenceFlow id="a" sourceRef="s" targetRef="fork"/>
 <sequenceFlow id="b" sourceRef="fork" targetRef="join"/>
 <sequenceFlow id="c" sourceRef="fork" targetRef="work"/>
 <sequenceFlow id="d" sourceRef="work" targetRef="join"/>
 <sequenceFlow id="f" sourceRef="join" targetRef="e"/>
 </process></definitions>`
	plan, err := Compile(strings.NewReader(diagram))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Steps) != 5 || plan.Steps[3].ID != "join" {
		t.Fatal("join must follow work exactly once")
	}
}
