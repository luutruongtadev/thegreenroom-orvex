package workflow

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
)

func TestNativeProjection(t *testing.T) {
	for _, file := range []string{"payment.bpmn", "verify/before.yaml"} {
		b, err := os.ReadFile("../../examples/" + file)
		if err != nil {
			t.Fatal(err)
		}
		g, err := Parse(bytes.NewReader(b), file[strings.LastIndex(file, "."):])
		if err != nil {
			t.Fatal(err)
		}
		model, err := Native(g)
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(model)
		if err != nil {
			t.Fatal(err)
		}
		round, err := Parse(bytes.NewReader(data), ".json")
		if err != nil {
			t.Fatal(err)
		}
		again, err := Native(round)
		if err != nil {
			t.Fatal(err)
		}
		actual, err := json.Marshal(again)
		if err != nil || !bytes.Equal(actual, data) {
			t.Fatalf("%s: %s != %s (%v)", file, data, actual, err)
		}
		if file == "payment.bpmn" && (!bytes.Contains(data, []byte(`"worker":"check-invoice"`)) || !bytes.Contains(data, []byte(`"retries":3`))) {
			t.Fatal(string(data))
		}
	}
}

func TestTimerProjection(t *testing.T) {
	const src = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="P"><startEvent id="A"/><intermediateCatchEvent id="B"><timerEventDefinition><timeDuration>PT60S</timeDuration></timerEventDefinition></intermediateCatchEvent><endEvent id="C"/><sequenceFlow id="F1" sourceRef="A" targetRef="B"/><sequenceFlow id="F2" sourceRef="B" targetRef="C"/></process></definitions>`
	g, err := Parse(strings.NewReader(src), ".bpmn")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Native(g); err != nil || g.Nodes[1].Seconds != 60 {
		t.Fatal(err, g)
	}
	// Camunda models use any ISO 8601 duration with a fixed length.
	for value, seconds := range map[string]int64{"PT1H": 3600, "PT1H30M": 5400, "P1D": 86400, "P1W": 604800, "P1DT2S": 86402} {
		g, err := Parse(strings.NewReader(strings.Replace(src, "PT60S", value, 1)), ".bpmn")
		if err != nil || g.Nodes[1].Seconds != seconds {
			t.Error(value, err)
		}
	}
	if g, err := Parse(strings.NewReader(strings.Replace(src, "PT60S", "= wait", 1)), ".bpmn"); err != nil || g.Nodes[1].After != "= wait" {
		t.Error("a duration may be an expression", err)
	}
	for _, bad := range []string{"PT0S", "PT-2S", "P1M", "P1Y", "PT", "P", "PT1.5S"} {
		if _, err := Parse(strings.NewReader(strings.Replace(src, "PT60S", bad, 1)), ".bpmn"); err == nil {
			t.Error(bad)
		}
	}
}

func TestCandidates(t *testing.T) {
	src := `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" targetNamespace="x">
<process id="P"><startEvent id="S"/><sequenceFlow id="a" sourceRef="S" targetRef="T"/>
<userTask id="T"><extensionElements><zeebe:assignmentDefinition candidateGroups="finance, audit" candidateUsers="carol"/></extensionElements></userTask>
<sequenceFlow id="b" sourceRef="T" targetRef="E"/><endEvent id="E"/></process></definitions>`
	g, err := Parse(strings.NewReader(src), ".bpmn")
	if err != nil {
		t.Fatal(err)
	}
	model, err := Native(g)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(model)
	if !strings.Contains(string(data), `"candidateGroups":["finance","audit"],"candidateUsers":["carol"]`) {
		t.Fatal(string(data))
	}
	round, err := Parse(bytes.NewReader(data), ".json")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range round.Nodes {
		if n.ID == "T" && (len(n.CandidateGroups) != 2 || n.CandidateUsers[0] != "carol") {
			t.Fatal(n)
		}
	}
	for _, bad := range []string{"candidateGroups: finance", "candidateGroups: []", "candidateGroups: [1]", "type: message, message: m, correlation: k, timeout: {seconds: 1, next: E}"} {
		y := "apiVersion: orvex/v1\nkind: Workflow\nmetadata: {id: P}\nspec:\n  start: T\n  steps:\n    T: {" + strings.Replace("type: human, "+bad, "type: human, type: message", "type: message", 1) + ", next: E}\n    E: {type: end}\n"
		if _, err := Parse(strings.NewReader(y), ".yaml"); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func TestMessageBPMN(t *testing.T) {
	src := `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" targetNamespace="x">
<message id="M1" name="payment-received"><extensionElements><zeebe:subscription correlationKey="= orderId"/></extensionElements></message>
<process id="P"><startEvent id="S"/><sequenceFlow id="a" sourceRef="S" targetRef="W"/>
<intermediateCatchEvent id="W"><messageEventDefinition id="D" messageRef="M1"/></intermediateCatchEvent>
<sequenceFlow id="b" sourceRef="W" targetRef="E"/><endEvent id="E"/></process></definitions>`
	g, err := Parse(strings.NewReader(src), ".bpmn")
	if err != nil {
		t.Fatal(err)
	}
	model, err := Native(g)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(model)
	if !strings.Contains(string(data), `"W":{"correlation":"= orderId","message":"payment-received","next":"E","type":"message"}`) {
		t.Fatal(string(data))
	}
	if _, err := Parse(strings.NewReader(strings.Replace(src, `messageRef="M1"`, `messageRef="M2"`, 1)), ".bpmn"); err == nil {
		t.Fatal("accepted unknown message")
	}
}

func TestBoundaryBPMN(t *testing.T) {
	src := `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" targetNamespace="x">
<process id="P"><startEvent id="S"/><sequenceFlow id="a" sourceRef="S" targetRef="T"/>
<userTask id="T"/><boundaryEvent id="B" attachedToRef="T"><timerEventDefinition><timeDuration>PT60S</timeDuration></timerEventDefinition></boundaryEvent>
<sequenceFlow id="b" sourceRef="T" targetRef="E"/><sequenceFlow id="c" sourceRef="B" targetRef="X"/><endEvent id="E"/><endEvent id="X"/></process></definitions>`
	g, err := Parse(strings.NewReader(src), ".bpmn")
	if err != nil {
		t.Fatal(err)
	}
	model, err := Native(g)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(model)
	if !strings.Contains(string(data), `"T":{"next":"E","timeout":{"next":"X","seconds":60},"type":"human"}`) {
		t.Fatal(string(data))
	}
	if _, err := Parse(bytes.NewReader(data), ".json"); err != nil {
		t.Fatal(err)
	}
	// Boundary timers attach to tasks only.
	if g, err := Parse(strings.NewReader(strings.Replace(src, `attachedToRef="T"`, `attachedToRef="S"`, 1)), ".bpmn"); err == nil {
		if _, err = g.Topology(); err == nil {
			t.Fatal("accepted a timer on the start event")
		}
	}
	// cancelActivity="false" becomes a non-interrupting timeout and back.
	g, err = Parse(strings.NewReader(strings.Replace(src, `attachedToRef="T"`, `attachedToRef="T" cancelActivity="false"`, 1)), ".bpmn")
	if err != nil {
		t.Fatal(err)
	}
	if model, err = Native(g); err != nil {
		t.Fatal(err)
	}
	data, _ = json.Marshal(model)
	if !strings.Contains(string(data), `"timeout":{"interrupting":false,"next":"X","seconds":60}`) {
		t.Fatal(string(data))
	}
	back, err := Parse(bytes.NewReader(data), ".json")
	if err != nil {
		t.Fatal(err)
	}
	if p, err := back.Topology(); err != nil || !slices.ContainsFunc(p.Steps, func(s *ir.Step) bool { return s.NonInterrupting }) {
		t.Fatal(err)
	}
}

func TestEventGatewayBPMN(t *testing.T) {
	src := `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" targetNamespace="x">
<message id="M1" name="payment-received"><extensionElements><zeebe:subscription correlationKey="= orderId"/></extensionElements></message>
<process id="P"><startEvent id="S"/><sequenceFlow id="a" sourceRef="S" targetRef="G"/>
<eventBasedGateway id="G"/><sequenceFlow id="b" sourceRef="G" targetRef="W"/><sequenceFlow id="c" sourceRef="G" targetRef="T"/>
<intermediateCatchEvent id="W"><messageEventDefinition messageRef="M1"/></intermediateCatchEvent>
<intermediateCatchEvent id="T"><timerEventDefinition><timeDuration>PT60S</timeDuration></timerEventDefinition></intermediateCatchEvent>
<sequenceFlow id="d" sourceRef="W" targetRef="E"/><sequenceFlow id="e" sourceRef="T" targetRef="X"/><endEvent id="E"/><endEvent id="X"/></process></definitions>`
	g, err := Parse(strings.NewReader(src), ".bpmn")
	if err != nil {
		t.Fatal(err)
	}
	model, err := Native(g)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(model)
	if !strings.Contains(string(data), `"G":{"next":["W","T"],"type":"event"}`) {
		t.Fatal(string(data))
	}
	back, err := Parse(bytes.NewReader(data), ".json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := back.Topology(); err != nil {
		t.Fatal(err)
	}
	// A task cannot follow an event-based gateway.
	bad := strings.Replace(src, `<intermediateCatchEvent id="T"><timerEventDefinition><timeDuration>PT60S</timeDuration></timerEventDefinition></intermediateCatchEvent>`, `<userTask id="T"/>`, 1)
	if g, err := Parse(strings.NewReader(bad), ".bpmn"); err == nil {
		if _, err := g.Topology(); err == nil {
			t.Fatal("accepted a task after an event gateway")
		}
	}
}

func TestDecisionBPMN(t *testing.T) {
	src := `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" targetNamespace="x">
<process id="P"><startEvent id="S"/><sequenceFlow id="a" sourceRef="S" targetRef="D"/>
<businessRuleTask id="D"><extensionElements><zeebe:properties>
<zeebe:property name="orvex.results" value='{"tier":"string"}'/>
<zeebe:property name="orvex.rules" value='[{"when":"= amount &gt; 10","then":{"tier":"big"}},{"then":{"tier":"small"}}]'/>
</zeebe:properties></extensionElements></businessRuleTask>
<sequenceFlow id="b" sourceRef="D" targetRef="E"/><endEvent id="E"/></process></definitions>`
	g, err := Parse(strings.NewReader(src), ".bpmn")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.Topology(); err != nil {
		t.Fatal(err)
	}
	model, err := Native(g)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(model)
	if !strings.Contains(string(data), `"type":"decision"`) || !strings.Contains(string(data), `"rules":[`) {
		t.Fatal(string(data))
	}
	back, err := Parse(bytes.NewReader(data), ".json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := back.Topology(); err != nil {
		t.Fatal(err)
	}
	// A called decision needs its DMN file.
	bad := strings.Replace(src, `<zeebe:properties>`, `<zeebe:calledDecision decisionId="x" resultVariable="r"/><zeebe:properties>`, 1)
	if _, err := ParseWith(strings.NewReader(bad), ".bpmn", nil, nil); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatal("linked a missing decision", err)
	}
}
