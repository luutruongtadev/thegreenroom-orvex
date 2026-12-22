package verify

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestAnalysis(t *testing.T) {
	data, err := os.ReadFile("../../examples/verify/before.yaml")
	if err != nil {
		t.Fatal(err)
	}
	src := Source{Format: ".yaml", Source: strings.Replace(string(data), "        - {next: Merge}", `        - {when: "amount > 50000000", next: Merge}
        - {when: "amount < 2 && amount > 3", next: Merge}
        - {when: "amount > 5", next: Merge}
        - {next: Merge}`, 1)}
	m, err := Compile(src, map[string]string{"amount": "int"})
	if err != nil {
		t.Fatal(err)
	}
	findings := m.analyze(context.Background(), "after")
	if len(findings) != 4 || findings[1].Status != "shadowed" || findings[2].Status != "contradiction" || findings[3].Status != "overlap" || !slices.Contains(findings[1].Boundaries, int64(49999999)) {
		t.Fatalf("%+v", findings)
	}
}

func TestFEELAndClock(t *testing.T) {
	src := Source{Format: ".bpmn", Source: `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:zeebe="http://camunda.org/schema/zeebe/1.0">
 <process id="p"><startEvent id="s"/><serviceTask id="pay"><extensionElements><zeebe:taskDefinition type="charge"/></extensionElements></serviceTask>
 <exclusiveGateway id="g" default="d"/><endEvent id="late"/><endEvent id="ok"/>
 <sequenceFlow id="a" sourceRef="s" targetRef="pay"/>
 <sequenceFlow id="b" sourceRef="pay" targetRef="g"/>
 <sequenceFlow id="d" sourceRef="g" targetRef="ok"/>
 <sequenceFlow id="c" sourceRef="g" targetRef="late"><conditionExpression>=now &gt; 10</conditionExpression></sequenceFlow>
 </process></definitions>`}
	suite := Suite{Mocks: map[string]Mock{"charge": {Seconds: 2}}, Cases: []Case{{ID: "at", Now: 8}, {ID: "over", Now: 9}}}
	report, err := Compare(context.Background(), Request{src, src, suite})
	if err != nil {
		t.Fatal(err)
	}
	if report.Cases[0].After.Path[3] != "ok" || report.Cases[1].After.Path[3] != "late" {
		t.Fatal(report)
	}
	src.Source = strings.Replace(src.Source, "=now", "=date(now)", 1)
	if _, err := Compare(context.Background(), Request{src, src, suite}); err == nil || !strings.Contains(err.Error(), "compares date with number") {
		t.Fatal(err)
	}
}
