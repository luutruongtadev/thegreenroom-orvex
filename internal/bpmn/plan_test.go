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

func TestEmbeddedSubprocess(t *testing.T) {
	src := `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" targetNamespace="x">
<process id="P"><startEvent id="S"/><sequenceFlow id="a" sourceRef="S" targetRef="Sub"/>
<subProcess id="Sub" name="Review"><incoming>a</incoming><outgoing>b</outgoing>
<startEvent id="SubStart"/><sequenceFlow id="c" sourceRef="SubStart" targetRef="Inner"/>
<subProcess id="Inner"><startEvent id="InnerStart"/><sequenceFlow id="e" sourceRef="InnerStart" targetRef="Work"/><task id="Work"/><sequenceFlow id="f" sourceRef="Work" targetRef="InnerEnd"/><endEvent id="InnerEnd"/></subProcess>
<sequenceFlow id="d" sourceRef="Inner" targetRef="SubEnd"/><endEvent id="SubEnd"/></subProcess>
<sequenceFlow id="b" sourceRef="Sub" targetRef="E"/><endEvent id="E"/></process></definitions>`
	p, err := Compile(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, s := range p.Steps {
		order = append(order, s.ID+":"+s.Kind)
	}
	if got := strings.Join(order, " "); got != "S:startEvent SubStart:task InnerStart:task Work:task InnerEnd:task SubEnd:task E:endEvent" {
		t.Fatal(got)
	}
	for _, bad := range []string{
		strings.Replace(src, `<endEvent id="SubEnd"/>`, `<endEvent id="SubEnd"/><endEvent id="Extra"/>`, 1),
		strings.Replace(src, `<subProcess id="Inner">`, `<subProcess id="Inner" triggeredByEvent="true">`, 1),
		strings.Replace(src, `<endEvent id="E"/>`, `<endEvent id="E"/><boundaryEvent id="B" attachedToRef="Sub"><timerEventDefinition><timeDuration>PT5S</timeDuration></timerEventDefinition></boundaryEvent>`, 1),
	} {
		if _, err := Compile(strings.NewReader(bad)); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}
