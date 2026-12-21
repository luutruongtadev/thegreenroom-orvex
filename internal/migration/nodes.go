package migration

import (
	"encoding/xml"
	"strings"
)

// NodeAssessment combines local findings with the whole-model compile result.
type NodeAssessment struct {
	ID, Name, Kind string
	Line           int
	Status         string
	Notes          []Finding
}

func (r *Report) nodeKind(index int) string {
	if index < 0 {
		return ""
	}
	return r.Nodes[index].Kind
}

func (r *Report) note(index int, status string, line int, feature, action string) {
	if index < 0 {
		return
	}
	n := &r.Nodes[index]
	if n.Status != "needs-change" {
		n.Status = status
	}
	n.Notes = append(n.Notes, Finding{line, n.ID, feature, action})
}

func attribute(t xml.StartElement, namespace, name string) string {
	for _, a := range t.Attr {
		if a.Name.Space == namespace && a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func elementAction(kind string) string {
	switch kind {
	case "process", "message", "subProcess", "sequenceFlow", "intermediateCatchEvent", "boundaryEvent",
		"startEvent", "endEvent", "serviceTask", "userTask", "task", "parallelGateway", "exclusiveGateway",
		"inclusiveGateway", "eventBasedGateway", "businessRuleTask", "callActivity", "error":
		return ""
	case "complexGateway":
		return "Model supported branch combinations explicitly and test activation and join behavior."
	case "scriptTask", "sendTask", "manualTask":
		return "Replace with a service or user task as appropriate. Port side effects and verify the results."
	case "receiveTask":
		return "Model the wait as an intermediate message catch and define its correlation key."
	case "textAnnotation", "association", "laneSet", "group":
		return "Keep the original diagram. Remove this presentation element from the executable migration copy and revalidate."
	default:
		return "Check this element against the supported BPMN subset. Redesign or isolate it before deploying."
	}
}

func childAction(kind, parent string) string {
	if kind == "multiInstanceLoopCharacteristics" && (parent == "userTask" || parent == "serviceTask" || parent == "callActivity") {
		return ""
	}
	switch kind {
	case "multiInstanceLoopCharacteristics", "standardLoopCharacteristics":
		return "Move the repeated steps into their own process and repeat a call activity instead. Test empty collections, ordering and partial failures."
	case "timeDate":
		return "Model the absolute deadline with an external scheduler or a supported duration. Test timezone and overdue cases."
	case "signalEventDefinition", "escalationEventDefinition", "conditionalEventDefinition", "terminateEventDefinition", "compensateEventDefinition":
		return "Replace the event with explicit routing or an adapter that preserves its scope and delivery semantics. Compare on staging."
	}
	return ""
}

func camunda7Action(kind, feature, value string, element bool) (status, action string) {
	if kind == "process" && !element {
		return "needs-review", "Check process-level settings such as history retention and execution policy in the target deployment."
	}
	switch feature {
	case "topic", "type":
		if !element && kind == "serviceTask" && ((feature == "topic" && strings.TrimSpace(value) != "" && !strings.Contains(value, "${") && !strings.Contains(value, "#{")) || (feature == "type" && value == "external")) {
			return "needs-review", "Register an Orvex worker for the literal topic. Verify its input, output, retries and idempotency."
		}
		return "needs-change", "Use a literal external-task topic with camunda:type=\"external\" and register the corresponding Orvex worker."
	case "class", "delegateExpression":
		if kind == "serviceTask" && !element {
			return "needs-change", "Verify can simulate this Java handler with an explicit mock keyed by task ID. Port it to a worker before deployment."
		}
		fallthrough
	case "expression", "executionListener", "taskListener", "script":
		return "needs-change", "Port the Java or script behavior to an idempotent worker or explicit task. Capture variable writes and verify behavior on staging."
	case "assignee", "candidateGroups", "candidateUsers":
		if kind == "userTask" && !element && strings.TrimSpace(value) != "" && !strings.ContainsAny(value, "{}=") {
			return "needs-review", "Literal assignment is supported. Check identities and candidate membership in your tenant."
		}
		return "needs-change", "Map the dynamic assignment to a supported identity binding."
	case "formKey":
		return "needs-change", "Verify skips static form keys with a warning. Provide form values in the suite and migrate the form before deployment."
	case "formRef", "formData", "dueDate", "followUpDate", "priority":
		return "needs-change", "Migrate the form and assignment settings to Orvex form and identity mappings. Test who can see and complete the task."
	case "inputOutput", "inputParameter", "outputParameter":
		return "needs-change", "Rewrite the mapping with declared variable types and test the exact worker payload and result."
	case "asyncBefore", "asyncAfter", "exclusive", "failedJobRetryTimeCycle":
		return "needs-change", "Recreate retry and transaction boundaries in Orvex. Test ordering, idempotency and failure recovery."
	case "decisionRef":
		return "needs-change", "Supply the DMN and use a supported decision binding. Check version selection, hit policy and result shape."
	case "collection", "elementVariable":
		return "needs-review", "Repeated tasks and call activities are supported. Test how element variables are scoped."
	default:
		return "needs-change", "Review this Camunda extension. Replace its behavior or confirm it is safe to remove from a migration copy."
	}
}

func isNode(parent, kind string) bool {
	if parent == "definitions" {
		return kind == "process" || kind == "message" || kind == "error"
	}
	if parent != "process" && parent != "subProcess" {
		return false
	}
	switch kind {
	case "extensionElements", "documentation", "incoming", "outgoing",
		"multiInstanceLoopCharacteristics", "standardLoopCharacteristics",
		"ioSpecification", "dataInputAssociation", "dataOutputAssociation":
		return false
	default:
		return true
	}
}
