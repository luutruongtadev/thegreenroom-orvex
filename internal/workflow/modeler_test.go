package workflow

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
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
	for _, bad := range []string{"PT0S", "PT-2S", "P2D", "=now"} {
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
	for _, bad := range []string{"candidateGroups: finance", "candidateGroups: []", "candidateGroups: [1]"} {
		y := "apiVersion: orvex/v1\nkind: Workflow\nmetadata: {id: P}\nspec:\n  start: T\n  steps:\n    T: {type: human, " + bad + ", next: E}\n    E: {type: end}\n"
		if _, err := Parse(strings.NewReader(y), ".yaml"); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}
