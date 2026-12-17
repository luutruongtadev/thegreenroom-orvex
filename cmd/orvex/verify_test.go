package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

func TestVerifyHTTP(t *testing.T) {
	read := func(file string) []byte {
		b, err := os.ReadFile("../../examples/verify/" + file)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	var req verify.Request
	req.Before = verify.Source{Format: ".yaml", Source: string(read("before.yaml"))}
	req.After = verify.Source{Format: ".yaml", Source: string(read("after.yaml"))}
	if err := decode(bytes.NewReader(read("suite.json")), &req.Suite); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.POST("/api/v1/verify", verifyHTTP)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/verify", bytes.NewReader(body)))
	var r verify.Report
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || r.Changed != 4 || r.Violations != 2 || len(r.Cases) != 6 {
		t.Fatal(w.Body.String())
	}
	for _, c := range r.Cases {
		if (len(c.After.Missing) > 0) != (c.ID == "25M" || c.ID == "50M") || c.After.Now != 2 {
			t.Fatal(c)
		}
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/verify?html=1", bytes.NewReader(body)))
	var export struct {
		Report verify.Report
		HTML   string
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &export) != nil || export.Report.Violations != r.Violations || !strings.Contains(export.HTML, "25M") {
		t.Fatal("inconsistent HTML export", w.Code)
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/verify?generate=1", bytes.NewReader(body)))
	var generated verify.Suite
	if w.Code != 200 || decode(w.Body, &generated) != nil || len(generated.Cases) != 12 || len(generated.Policies) != 1 || generated.Mocks["pay"].Seconds != 2 {
		t.Fatal(w.Code, generated)
	}
}
