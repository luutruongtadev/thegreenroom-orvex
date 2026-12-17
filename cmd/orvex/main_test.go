package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestPreviewInvoice(t *testing.T) {
	router := gin.New()
	router.POST("/api/v1/preview", preview)
	var expected string
	for _, tc := range [][2]string{{"bpmn", "application/xml"}, {"orvex.yaml", "application/yaml"}, {"orvex.json", "application/json; charset=utf-8"}} {
		data, err := os.ReadFile("../../examples/payment." + tc[0])
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", "/api/v1/preview", bytes.NewReader(data))
		req.Header.Set("Content-Type", tc[1])
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != 200 || (expected != "" && expected != w.Body.String()) {
			t.Fatalf("%s: %d %s", tc[0], w.Code, w.Body)
		}
		expected = w.Body.String()
	}
}

func TestExpressionEditorAPI(t *testing.T) {
	router := gin.New()
	modelerAPI(router.Group("", func(c *gin.Context) { c.Set("roles", []string{"designer"}) }), nil)
	review, err := os.ReadFile("../../examples/review.yaml")
	if err != nil {
		t.Fatal(err)
	}
	call := func(path string, body any) string {
		data, _ := json.Marshal(body)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("POST", path, bytes.NewReader(data)))
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return w.Body.String()
	}
	if s := call("/modeler/scope", scopeRequest{Format: ".yaml", Source: string(review), Step: "Review"}); !strings.Contains(s, `{"Path":"score","Type":"int","Status":"available","Sources":["Risk"]}`) {
		t.Fatal(s)
	}
	types := map[string]string{"amount": "int"}
	for src, want := range map[string]string{
		"amount > 10000000": `{"Result":true}`,
		"amount < 10":       `{"Result":false}`,
		"amount > 'x'":      `"Stage":"compile"`,
		"missing > 1":       `"Stage":"compile"`,
	} {
		if s := call("/modeler/evaluate", testExpression{Language: "cel", Source: src, Types: types, Variables: map[string]any{"amount": 25000000}}); !strings.Contains(s, want) {
			t.Fatal(src, s)
		}
	}
	if s := call("/modeler/evaluate", testExpression{Language: "cel", Source: "amount > 1", Types: types, Variables: map[string]any{}}); !strings.Contains(s, `"Stage":"evaluate"`) {
		t.Fatal(s)
	}
}
