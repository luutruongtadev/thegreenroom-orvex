package main

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifyJUnitVersions(t *testing.T) {
	dir := t.TempDir()
	write := func(name, data string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	model := write("tier.bpmn", `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" targetNamespace="x">
<process id="P"><extensionElements><zeebe:properties><zeebe:property name="orvex.variables" value='{"amount":"int","customer":"object","customer.country":"string"}'/></zeebe:properties></extensionElements>
<startEvent id="S"/><sequenceFlow id="a" sourceRef="S" targetRef="Tier"/>
<businessRuleTask id="Tier"><extensionElements><zeebe:calledDecision decisionId="tier" resultVariable="offer"/></extensionElements></businessRuleTask>
<sequenceFlow id="b" sourceRef="Tier" targetRef="E"/><endEvent id="E"/></process></definitions>`)
	suite := write("suite.json", `{"failOnMappingChange":true,"cases":[{"id":"A<&","variables":{"amount":5000,"customer":{"country":"VN"}},"expect":{"decisions":["Tier.rules[0]"],"variables":{"offer.tier":"gold"}}}]}`)
	old := "../../internal/verify/testdata/tiers.dmn"
	data, err := os.ReadFile(old)
	if err != nil {
		t.Fatal(err)
	}
	changed := write("changed.dmn", strings.Replace(string(data), ">50<", ">51<", 1))
	path := filepath.Join(dir, "verify.xml")
	for _, test := range []struct {
		dmn              string
		failures, errors int
	}{{old, 0, 0}, {changed, 1, 0}, {filepath.Join(dir, "absent.dmn"), 0, 1}} {
		err := verifyCLI([]string{"-junit", path, "-before-dmn", old, "-after-dmn", test.dmn, model, model, suite})
		if (err != nil) != (test.failures+test.errors > 0) {
			t.Fatal(test, err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var s testSuite
		if err = xml.Unmarshal(data, &s); err != nil || s.Tests != 1 || s.Failures != test.failures || s.Errors != test.errors || len(s.Cases) != 1 {
			t.Fatal(string(data), err)
		}
		if test.errors == 0 && s.Cases[0].Name != "A<&" {
			t.Fatal(s)
		}
	}
}
