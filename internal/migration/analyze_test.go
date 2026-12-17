package migration

import "testing"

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
