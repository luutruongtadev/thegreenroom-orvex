package migration

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestReview(t *testing.T) {
	for _, tc := range []struct{ ns, feature, dialect string }{{c7, "class", "Camunda 7"}, {c8, "taskDefinition", "Camunda 8 / Zeebe"}} {
		src := `<definitions xmlns="` + model + `" xmlns:vendor="` + tc.ns + `"><process id="P">
 <serviceTask id="T"><extensionElements><vendor:` + tc.feature + `/></extensionElements></serviceTask>
 <sequenceFlow id="F"><conditionExpression>amount</conditionExpression></sequenceFlow></process></definitions>`
		r, err := Analyze(src, nil)
		if err != nil || r.Dialect != tc.dialect || r.CompileError == "" || len(r.Findings) != 2 || r.Findings[0].Node != "T" || r.Findings[0].Line != 2 || r.Findings[1].Node != "F" {
			t.Fatal(r, err)
		}
	}
	for _, src := range []string{"<broken", "<definitions/>", ""} {
		if _, err := Analyze(src, nil); err == nil {
			t.Fatal(src)
		}
	}
}

func TestCamunda7PublicModels(t *testing.T) {
	for _, tc := range []struct {
		file  string
		notes map[string]string
	}{
		{"invoiceApproval.bpmn", map[string]string{"StartEvent_1": "camunda:formKey", "UserTask_1": "camunda:assignee"}},
		{"loanApproval.bpmn", map[string]string{"ServiceTask_1": "camunda:delegateExpression"}},
		{"loan-granting.bpmn", map[string]string{
			"Task_1lvjtd4":         "camunda:script",
			"SequenceFlow_17zmvol": "JUEL condition", "SequenceFlow_0vpum3q": "JUEL condition",
		}},
	} {
		t.Run(tc.file, func(t *testing.T) {
			src, err := os.ReadFile(filepath.Join("testdata", "camunda7", tc.file))
			if err != nil {
				t.Fatal(err)
			}
			r, err := Analyze(string(src), nil)
			if err != nil || r.Dialect != "Camunda 7" || r.CompileError == "" {
				t.Fatal(r, err)
			}
			nodes := map[string]NodeAssessment{}
			for _, n := range r.Nodes {
				nodes[n.ID] = n
				if n.Status == "supported" {
					t.Fatalf("compiled support claimed on blocked model: %+v", n)
				}
				if n.ID == "" {
					t.Fatal("child metadata should be assessed on its owning node")
				}
			}
			for id, feature := range tc.notes {
				n := nodes[id]
				if n.Status != "needs-change" || n.Line < 2 || !slices.ContainsFunc(n.Notes, func(f Finding) bool {
					return f.Feature == feature && f.Line >= n.Line && f.Action != ""
				}) {
					t.Fatalf("%s missing %s: %+v", id, feature, n)
				}
			}
		})
	}
}

func TestCamunda7SupportedNodes(t *testing.T) {
	src := `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:c="http://camunda.org/schema/1.0/bpmn">
<process id="P"><startEvent id="S"/>
<sequenceFlow id="A" sourceRef="S" targetRef="T"/>
<serviceTask id="T" c:type="external" c:topic="orders"/>
<sequenceFlow id="B" sourceRef="T" targetRef="E"/><endEvent id="E"/></process></definitions>`
	r, err := Analyze(src, nil)
	if err != nil || r.CompileError != "" || len(r.Nodes) != 6 {
		t.Fatal(r, err)
	}
	for _, n := range r.Nodes {
		want := "supported"
		if n.ID == "T" {
			want = "needs-review"
		}
		if n.Status != want {
			t.Fatalf("%s status = %q, want %q", n.ID, n.Status, want)
		}
	}
}

func TestAnalyzeErrorEndAndCall(t *testing.T) {
	r, err := Analyze(`<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">
<error id="E" errorCode="X"/><process id="P" isExecutable="true"><startEvent id="S"/><sequenceFlow id="a" sourceRef="S" targetRef="Sub"/>
<subProcess id="Sub"><startEvent id="A"/><sequenceFlow id="b" sourceRef="A" targetRef="G"/><exclusiveGateway id="G" default="d"/>
<sequenceFlow id="c" sourceRef="G" targetRef="Bad"><conditionExpression xsi:type="tFormalExpression">= n > 1</conditionExpression></sequenceFlow><sequenceFlow id="d" sourceRef="G" targetRef="Ok"/>
<endEvent id="Bad"><errorEventDefinition errorRef="E"/></endEvent><endEvent id="Ok"/></subProcess>
<boundaryEvent id="B" attachedToRef="Sub"><errorEventDefinition errorRef="E"/></boundaryEvent><sequenceFlow id="e" sourceRef="B" targetRef="Call"/>
<callActivity id="Call"><extensionElements><zeebe:calledElement processId="Q"/></extensionElements></callActivity><sequenceFlow id="f" sourceRef="Call" targetRef="Z"/><endEvent id="Z"/>
<sequenceFlow id="g" sourceRef="Sub" targetRef="Y"/><endEvent id="Y"/></process></definitions>`, map[string]string{"n": "int"})
	if err != nil || r.CompileError != "" {
		t.Fatal(err, r.CompileError)
	}
	for _, n := range r.Nodes {
		if n.Status == "needs-change" {
			t.Errorf("%+v", n)
		}
	}
}

// What the engine runs is not reported as work to do.
func TestAnalyzeEvents(t *testing.T) {
	r, err := Analyze(`<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:zeebe="http://camunda.org/schema/zeebe/1.0">
<signal id="Sig" name="PRICE"/><escalation id="Esc" escalationCode="LATE"/><process id="P" isExecutable="true">
<startEvent id="S"><timerEventDefinition><timeCycle>0 8 * * *</timeCycle></timerEventDefinition></startEvent><sequenceFlow id="a" sourceRef="S" targetRef="Sub"/>
<subProcess id="Sub"><multiInstanceLoopCharacteristics><extensionElements><zeebe:loopCharacteristics inputCollection="=[1,2]"/></extensionElements></multiInstanceLoopCharacteristics>
<startEvent id="A"/><sequenceFlow id="b" sourceRef="A" targetRef="T"/><endEvent id="T"><terminateEventDefinition/></endEvent></subProcess>
<sequenceFlow id="c" sourceRef="Sub" targetRef="Pay"/><userTask id="Pay"/><boundaryEvent id="C" attachedToRef="Pay"><compensateEventDefinition/></boundaryEvent>
<userTask id="Refund" isForCompensation="true"/><association id="as" sourceRef="C" targetRef="Refund"/><textAnnotation id="note"/>
<sequenceFlow id="d" sourceRef="Pay" targetRef="Wait"/><intermediateCatchEvent id="Wait"><timerEventDefinition><timeDate>2030-01-01T00:00:00Z</timeDate></timerEventDefinition></intermediateCatchEvent>
<sequenceFlow id="e" sourceRef="Wait" targetRef="Send"/><intermediateThrowEvent id="Send"><signalEventDefinition signalRef="Sig"/></intermediateThrowEvent>
<sequenceFlow id="f" sourceRef="Send" targetRef="Up"/><intermediateThrowEvent id="Up"><escalationEventDefinition escalationRef="Esc"/></intermediateThrowEvent>
<sequenceFlow id="g" sourceRef="Up" targetRef="Z"/><endEvent id="Z"><compensateEventDefinition/></endEvent></process></definitions>`, nil)
	if err != nil || r.CompileError != "" {
		t.Fatal(err, r.CompileError)
	}
	for _, n := range r.Nodes {
		if n.Status == "needs-change" {
			t.Errorf("%+v", n)
		}
	}
}
