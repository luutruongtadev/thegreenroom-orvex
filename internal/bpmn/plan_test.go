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
		// An event subprocess needs a timer or message start.
		strings.Replace(src, `<subProcess id="Inner">`, `<subProcess id="Inner" triggeredByEvent="true">`, 1),
		// A subprocess boundary needs a path of its own.
		strings.Replace(src, `<endEvent id="E"/>`, `<endEvent id="E"/><boundaryEvent id="B" attachedToRef="Sub"><timerEventDefinition><timeDuration>PT5S</timeDuration></timerEventDefinition></boundaryEvent>`, 1),
	} {
		if _, err := Compile(strings.NewReader(bad)); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func TestEventSubprocess(t *testing.T) {
	src := `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" targetNamespace="x">
<process id="P"><startEvent id="S"/><sequenceFlow id="a" sourceRef="S" targetRef="Sub"/>
<subProcess id="Sub"><startEvent id="In"/><sequenceFlow id="b" sourceRef="In" targetRef="Work"/><userTask id="Work"/><sequenceFlow id="c" sourceRef="Work" targetRef="Out"/><endEvent id="Out"/>
<subProcess id="Expire" triggeredByEvent="true"><startEvent id="T"><timerEventDefinition><timeDuration>PT60S</timeDuration></timerEventDefinition></startEvent><sequenceFlow id="d" sourceRef="T" targetRef="TE"/><endEvent id="TE"/></subProcess>
</subProcess><sequenceFlow id="e" sourceRef="Sub" targetRef="E"/><endEvent id="E"/>
<subProcess id="Audit" triggeredByEvent="true"><startEvent id="A" isInterrupting="false"><timerEventDefinition><timeDuration>PT30S</timeDuration></timerEventDefinition></startEvent><sequenceFlow id="f" sourceRef="A" targetRef="AE"/><endEvent id="AE"/></subProcess>
</process></definitions>`
	g, err := Parse(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	p, err := g.Topology()
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, s := range p.Steps {
		kinds[s.ID] = s.Kind + "@" + s.AttachedTo + "/" + s.Scope
	}
	// The interrupting end completes Sub through its exit, now a merge.
	for id, want := range map[string]string{
		"T": "boundaryTimer@Sub/Expire", "TE": "task@/Expire", "Out": "exclusiveGateway@/Sub",
		"A": "boundaryTimer@P/Audit", "AE": "endEvent@/Audit",
	} {
		if kinds[id] != want {
			t.Fatal(id, kinds[id])
		}
	}
	if len(p.Scopes) != 3 {
		t.Fatal(p.Scopes)
	}
	for _, bad := range []string{
		// Message boundaries attach to subprocesses only.
		strings.Replace(src, `<endEvent id="E"/>`, `<endEvent id="E"/><boundaryEvent id="B" attachedToRef="Work"><messageEventDefinition messageRef="M"/></boundaryEvent>`, 1),
		// Events cannot attach to an event subprocess.
		strings.Replace(src, `<endEvent id="E"/>`, `<endEvent id="E"/><boundaryEvent id="B" attachedToRef="Audit"><timerEventDefinition><timeDuration>PT5S</timeDuration></timerEventDefinition></boundaryEvent><sequenceFlow id="x" sourceRef="B" targetRef="BE"/><endEvent id="BE"/>`, 1),
		// A flow cannot enter an event subprocess.
		strings.Replace(src, `targetRef="E"/>`, `targetRef="Audit"/>`, 1),
	} {
		if g, err := Parse(strings.NewReader(bad)); err == nil {
			if _, err := g.Topology(); err == nil {
				t.Fatal("accepted", bad)
			}
		}
	}
}

func TestDiagramColorNamespace(t *testing.T) {
	source := `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:di="http://www.omg.org/spec/BPMN/20100524/DI" xmlns:bioc="http://bpmn.io/schema/bpmn/biocolor/1.0"><process id="P"><startEvent id="S"/><sequenceFlow id="F" sourceRef="S" targetRef="E"/><endEvent id="E"/></process><di:BPMNDiagram id="D"><di:BPMNPlane id="Plane" bpmnElement="P" bioc:stroke="#fff"/></di:BPMNDiagram></definitions>`
	if _, err := Parse(strings.NewReader(source)); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(strings.NewReader(strings.Replace(source, "bioc:stroke", "stroke", 1))); err == nil || !strings.Contains(err.Error(), "stroke") {
		t.Fatal(err)
	}
}

// A flow drawn from a later step back to an earlier task loops: the task
// takes both its flows without a merging gateway.
func TestFlowBackToAnEarlierTask(t *testing.T) {
	const diagram = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="p">
 <startEvent id="s"/><userTask id="code"/><userTask id="review"/>
 <exclusiveGateway id="ok"/><endEvent id="e"/>
 <sequenceFlow id="a" sourceRef="s" targetRef="code"/>
 <sequenceFlow id="b" sourceRef="code" targetRef="review"/>
 <sequenceFlow id="c" sourceRef="review" targetRef="ok"/>
 <sequenceFlow id="d" sourceRef="ok" targetRef="e"><conditionExpression>= approved</conditionExpression></sequenceFlow>
 <sequenceFlow id="f" sourceRef="ok" targetRef="code"/>
 </process></definitions>`
	plan, err := Compile(strings.NewReader(diagram))
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Cyclic || plan.Steps[0].ID != "s" || len(plan.Steps) != 5 {
		t.Fatalf("%+v", plan)
	}
	parallel := strings.Replace(diagram, `exclusiveGateway id="ok"`, `parallelGateway id="ok"`, 1)
	if _, err := Compile(strings.NewReader(parallel)); err == nil || !strings.Contains(err.Error(), "single token") {
		t.Fatal(err)
	}
}
