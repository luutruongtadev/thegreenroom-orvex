// Package migration inventories BPMN migration risks without executing user code.
package migration

import (
	"encoding/xml"
	"fmt"
	"io"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/engine"
)

const (
	model = "http://www.omg.org/spec/BPMN/20100524/MODEL"
	c7    = "http://camunda.org/schema/1.0/bpmn"
	c8    = "http://camunda.org/schema/zeebe/1.0"
)

type Finding struct {
	Line                  int
	Node, Feature, Action string
}
type Report struct {
	Dialect      string
	Processes    []string
	Inventory    map[string]int
	Findings     []Finding
	CompileError string
}

func Analyze(source string, types map[string]string) (Report, error) {
	r := Report{Dialect: "BPMN", Inventory: map[string]int{}, Findings: []Finding{}, Processes: []string{}}
	d := xml.NewDecoder(strings.NewReader(source))
	var ids []string
	var seven, eight, root bool
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return r, err
		}
		t, ok := tok.(xml.StartElement)
		if !ok {
			if _, end := tok.(xml.EndElement); end {
				ids = ids[:len(ids)-1]
			}
			continue
		}
		if len(ids) == 0 {
			if root || t.Name != (xml.Name{Space: model, Local: "definitions"}) {
				return r, fmt.Errorf("expected BPMN definitions")
			}
			root = true
		}
		node := "definitions"
		if len(ids) > 0 {
			node = ids[len(ids)-1]
		}
		for _, a := range t.Attr {
			if a.Name.Space == "" && a.Name.Local == "id" {
				node = a.Value
			}
		}
		ids = append(ids, node)
		line, _ := d.InputPos()
		add := func(f, action string) { r.Findings = append(r.Findings, Finding{line, node, f, action}) }
		vendor := func(ns, k string) {
			if ns != c7 && ns != c8 {
				return
			}
			prefix := "zeebe:"
			if ns == c7 {
				seven = true
				prefix = "camunda:"
			} else {
				eight = true
			}
			action := "Review extension semantics and verify on both engines."
			switch k {
			case "class", "delegateExpression", "expression", "executionListener", "taskListener":
				action = "Port the Java handler or listener to an idempotent worker."
			case "topic", "type", "taskDefinition":
				action = "Register the worker and test retry, timeout and delivery behavior."
			case "ioMapping", "inputOutput", "inputParameter", "outputParameter":
				action = "Declare result types and compare mapped payloads in Verify."
			case "formKey", "formRef", "formDefinition", "assignmentDefinition", "assignee", "candidateGroups":
				action = "Map form fields and identities. Test assignment with real subjects."
			case "asyncBefore", "asyncAfter", "exclusive":
				action = "Check transaction boundaries, ordering and retry semantics."
			case "decisionRef", "calledDecision":
				action = "Inventory the decision table, version binding and result shape."
			}
			add(prefix+k, action)
		}
		vendor(t.Name.Space, t.Name.Local)
		for _, a := range t.Attr {
			vendor(a.Name.Space, a.Name.Local)
			if a.Name.Space == "xmlns" {
				seven = seven || a.Value == c7
				eight = eight || a.Value == c8
			}
		}
		if t.Name.Space == model {
			k := t.Name.Local
			r.Inventory[k]++
			switch k {
			case "process":
				r.Processes = append(r.Processes, node)
			case "conditionExpression":
				add(k, "Check JUEL or FEEL syntax, variable types and default route against boundary cases.")
			case "parallelGateway", "inclusiveGateway", "eventBasedGateway":
				add(k, "Verify branch activation, synchronization and competing events.")
			case "boundaryEvent", "timerEventDefinition", "messageEventDefinition":
				add(k, "Test correlation, delivery order and timeout behavior across restart.")
			case "subProcess", "callActivity", "businessRuleTask", "multiInstanceLoopCharacteristics", "scriptTask", "complexGateway":
				add(k, "Check execution support, scope and external dependencies before migration.")
			}
		}
	}
	if !root || len(r.Processes) == 0 {
		return r, fmt.Errorf("no BPMN process")
	}
	switch {
	case seven && eight:
		r.Dialect = "Camunda 7 + Zeebe"
	case seven:
		r.Dialect = "Camunda 7"
	case eight:
		r.Dialect = "Camunda 8 / Zeebe"
	}
	if _, err := (engine.Definition{Format: ".bpmn", Source: source, Types: types}).Check(); err != nil {
		r.CompileError = err.Error()
	}
	return r, nil
}
