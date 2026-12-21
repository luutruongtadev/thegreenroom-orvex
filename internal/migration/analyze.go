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
	Nodes        []NodeAssessment
}

func Analyze(source string, types map[string]string) (Report, error) {
	r := Report{Dialect: "BPMN", Inventory: map[string]int{}, Findings: []Finding{}, Processes: []string{}, Nodes: []NodeAssessment{}}
	d := xml.NewDecoder(strings.NewReader(source))
	type frame struct {
		name               xml.Name
		id                 string
		owner              int
		line, starts, ends int
		eventSubprocess    bool
	}
	var stack []frame
	var condition strings.Builder
	var seven, eight, root bool
	for {
		startLine, _ := d.InputPos()
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return r, err
		}
		t, ok := tok.(xml.StartElement)
		if !ok {
			switch t := tok.(type) {
			case xml.CharData:
				if len(stack) > 0 && stack[len(stack)-1].name == (xml.Name{Space: model, Local: "conditionExpression"}) {
					condition.Write(t)
				}
			case xml.EndElement:
				f := stack[len(stack)-1]
				if f.name == (xml.Name{Space: model, Local: "conditionExpression"}) {
					expr := strings.TrimSpace(condition.String())
					if strings.HasPrefix(expr, "${") || strings.HasPrefix(expr, "#{") {
						r.note(f.owner, "needs-change", f.line, "JUEL condition", "Rewrite as CEL with declared variable types. Move Java bean calls into a worker and test boundary values and the default route.")
					}
					condition.Reset()
				}
				if f.name == (xml.Name{Space: model, Local: "subProcess"}) && (f.starts != 1 || f.ends != 1) {
					r.note(f.owner, "needs-change", f.line, "Subprocess entry/exit", "Use one start and one end within this subprocess. Merge alternate completion paths before its end and verify that outputs and interruptions still match.")
				}
				stack = stack[:len(stack)-1]
			}
			continue
		}
		if len(stack) == 0 {
			if root || t.Name != (xml.Name{Space: model, Local: "definitions"}) {
				return r, fmt.Errorf("expected BPMN definitions")
			}
			root = true
		}
		node := "definitions"
		if len(stack) > 0 {
			node = stack[len(stack)-1].id
		}
		for _, a := range t.Attr {
			if a.Name.Space == "" && a.Name.Local == "id" {
				node = a.Value
			}
		}
		owner := -1
		var parent xml.Name
		if len(stack) > 0 {
			f := stack[len(stack)-1]
			owner, parent = f.owner, f.name
		}
		k := t.Name.Local
		if t.Name.Space == model && parent.Space == model && isNode(parent.Local, k) {
			owner = len(r.Nodes)
			id := attribute(t, "", "id")
			r.Nodes = append(r.Nodes, NodeAssessment{ID: id, Name: attribute(t, "", "name"), Kind: k, Line: startLine, Status: "unverified", Notes: []Finding{}})
			if id == "" {
				r.note(owner, "needs-change", startLine, "Missing id", "Assign a unique BPMN id and update its references.")
			}
			if action := elementAction(k); action != "" {
				r.note(owner, "needs-change", startLine, k, action)
			}
		}
		if t.Name.Space == model {
			if action := childAction(k, parent.Local); action != "" {
				r.note(owner, "needs-change", startLine, k, action)
			}
		}
		if parent == (xml.Name{Space: model, Local: "subProcess"}) && t.Name.Space == model {
			f := &stack[len(stack)-1]
			if k == "startEvent" {
				f.starts++
			}
			if k == "endEvent" {
				f.ends++
			}
		}
		// An error end leaves a subprocess by its error event and does not
		// count as a second way out.
		if t.Name.Space == model && k == "errorEventDefinition" && parent == (xml.Name{Space: model, Local: "endEvent"}) && len(stack) > 1 && stack[len(stack)-2].name == (xml.Name{Space: model, Local: "subProcess"}) {
			stack[len(stack)-2].ends--
		}
		if t.Name.Space == model && (k == "timerEventDefinition" || k == "messageEventDefinition") && parent == (xml.Name{Space: model, Local: "startEvent"}) &&
			(len(stack) < 2 || !stack[len(stack)-2].eventSubprocess) {
			r.note(owner, "needs-change", startLine, k, "Use an external scheduler or message adapter to start the workflow. Test duplicate delivery and correlation.")
		}
		stack = append(stack, frame{name: t.Name, id: node, owner: owner, line: startLine, eventSubprocess: t.Name == (xml.Name{Space: model, Local: "subProcess"}) && attribute(t, "", "triggeredByEvent") == "true"})
		line, _ := d.InputPos()
		add := func(f, action string) { r.Findings = append(r.Findings, Finding{line, node, f, action}) }
		vendor := func(ns, k, value string, element bool) {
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
			if ns == c7 {
				status, next := camunda7Action(r.nodeKind(owner), k, value, element)
				r.note(owner, status, line, prefix+k, next)
			}
		}
		vendor(t.Name.Space, t.Name.Local, "", true)
		for _, a := range t.Attr {
			vendor(a.Name.Space, a.Name.Local, a.Value, false)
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
		id, _, _ := strings.Cut(r.CompileError, ":")
		for i, n := range r.Nodes {
			if n.ID == id && n.Status != "needs-change" {
				r.note(i, "needs-change", n.Line, "Compiler diagnostic", r.CompileError+". Resolve this diagnostic and run analyze again.")
			}
		}
	} else {
		for i := range r.Nodes {
			if r.Nodes[i].Status == "unverified" {
				r.Nodes[i].Status = "supported"
			}
		}
	}
	return r, nil
}
