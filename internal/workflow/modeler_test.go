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
