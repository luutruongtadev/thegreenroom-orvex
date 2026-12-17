package main

import (
	"bytes"
	"net/http/httptest"
	"os"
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
