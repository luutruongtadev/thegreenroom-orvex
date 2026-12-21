package verify

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func camundaModel(task string) Request {
	src := Source{Format: ".bpmn", Source: `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:c="http://camunda.org/schema/1.0/bpmn">
 <process id="P" isExecutable="true"><documentation>Example</documentation><startEvent id="S"/>
 <sequenceFlow id="f" sourceRef="S" targetRef="T"/>` + task + `
 <sequenceFlow id="g" sourceRef="T" targetRef="E"/><endEvent id="E"/></process></definitions>`}
	return Request{Before: src, After: src, Suite: Suite{Cases: []Case{{ID: "demo", Assert: []string{"endedAt('E')"}}}}}
}

func TestCamundaDelegateMockIsolation(t *testing.T) {
	for _, binding := range []string{`c:class="example.Work"`, `c:delegateExpression="${worker}"`} {
		q := camundaModel(`<serviceTask id="T" ` + binding + `/>`)
		if _, err := Compile(q.After, nil); err == nil {
			t.Fatal("runtime accepted Java")
		}
		if r, err := Compare(context.Background(), q); err == nil || r.Status != Inconclusive || !strings.Contains(err.Error(), "missing mock") {
			t.Fatal(r.Status, err)
		}
		q.Suite.Mocks = map[string]Mock{"T": {Seconds: 3}}
		r := compareV2(t, q)
		if r.Cases[0].After.Now != 3 || len(r.Cases[0].After.Warnings) == 0 {
			t.Fatal(r.Cases)
		}
		q.After.Source = strings.Replace(q.After.Source, binding, `c:class="example.Replacement"`, 1)
		if compareV2(t, q).Changed != 1 {
			t.Fatal("mock hid handler change")
		}
	}
}
func TestCamundaLiteralIdentityAndForm(t *testing.T) {
	q := camundaModel(`<userTask id="T" c:assignee="demo" c:candidateUsers="a, b" c:candidateGroups="finance"/>`)
	p, err := Compile(q.After, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.nodes["T"].CandidateUsers, []string{"a", "b"}) || !slices.Equal(p.nodes["T"].CandidateGroups, []string{"finance"}) {
		t.Fatal(p.nodes["T"])
	}
	q.After.Source = strings.Replace(q.After.Source, `id="T"`, `id="T" c:formKey="embedded:form"`, 1)
	if _, err := Compile(q.After, nil); err == nil {
		t.Fatal("runtime ignored form")
	}
	r := compareV2(t, q).Cases[0].After
	if r.Executions[1].Assignee != "demo" || len(r.Warnings) != 1 {
		t.Fatal(r)
	}
}
func TestCamundaRejectUnsupportedSemantics(t *testing.T) {
	for _, task := range []string{
		`<userTask id="T" c:assignee="${user}"/>`,
		`<userTask id="T" c:candidateUsers="a,#{users}"/>`,
		`<userTask id="T" c:formKey="${form}"/>`,
		`<serviceTask id="T" c:class="X" c:asyncBefore="true"/>`,
		`<serviceTask id="T" c:class="X" c:delegateExpression="Y"/>`,
		`<serviceTask id="T" c:class="X"><extensionElements><c:executionListener/></extensionElements></serviceTask>`,
	} {
		q := camundaModel(task)
		q.Suite.Mocks = map[string]Mock{"T": {}}
		if _, err := Compare(context.Background(), q); err == nil {
			t.Fatal(task)
		}
	}
}
func TestVerifyOnlyPassivePool(t *testing.T) {
	q := camundaModel(`<userTask id="T"/>`)
	src := q.Before.Source
	for _, tc := range []struct {
		body string
		ok   bool
	}{
		{`<collaboration><participant processRef="P"/></collaboration><process id="Q" isExecutable="false"/>`, true},
		{`<collaboration><participant processRef="missing"/></collaboration>`, false},
		{`<collaboration><messageFlow id="m"/></collaboration>`, false},
		{`<process id="Q" isExecutable="true"/>`, false},
	} {
		q.After.Source = strings.Replace(src, "<process", tc.body+"<process", 1)
		if _, err := Compare(context.Background(), q); (err == nil) != tc.ok {
			t.Fatal(tc, err)
		}
	}
	q.After.Source = strings.Replace(src, `isExecutable="true"`, `isExecutable="false"`, 1)
	if _, err := Compare(context.Background(), q); err == nil {
		t.Fatal("non executable")
	}
}

func TestLocalDiagnostic(t *testing.T) {
	for _, tc := range []struct{ task, reason string }{
		{`<userTask id="T"></task>`, "INVALID_XML"},
		{`<serviceTask id="T" c:class="UnsupportedExample"/>`, "NEEDS_MOCK"},
		{`<callActivity id="T"/>`, "UNSUPPORTED_FEATURE"},
		{"", "NO_EXECUTABLE"},
	} {
		q := camundaModel(tc.task)
		if tc.task == "" {
			q.Before.Source = strings.Replace(q.Before.Source, `isExecutable="true"`, `isExecutable="false"`, 1)
		}
		r, err := Compare(context.Background(), q)
		if err == nil {
			t.Fatal(tc)
		}
		if d := Diagnose(err); d.Reason != tc.reason || d.Status != r.Status || d.Hint == "" {
			t.Fatal(tc, d)
		}
	}
}
