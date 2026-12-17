package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

func TestVerifyReviewAPI(t *testing.T) {
	db := os.Getenv("ORVEX_TEST_DB")
	if db == "" {
		t.Skip("set ORVEX_TEST_DB")
	}
	e, err := engine.Open(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	tenant := uuid.NewString()
	if _, err = e.SaveTenant(context.Background(), engine.Tenant{ID: tenant, Name: "Verify"}, true); err != nil {
		t.Fatal(err)
	}
	router := engineRouter(e, func(ctx context.Context, s string) (identity, error) {
		return identity{Subject: s, Tenant: tenant, Roles: []string{s}}, nil
	})
	call := func(who, path, body string, status int) string {
		t.Helper()
		method := "POST"
		if body == "" {
			method = "GET"
		}
		req := httptest.NewRequest(method, "/api/v1/tenants/"+tenant+"/modeler/verify/runs"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+who)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("got %d: %.160s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	read := func(f string) string {
		b, err := os.ReadFile("../../examples/verify/" + f)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	src := verify.Source{Format: ".yaml", Source: read("before.yaml")}
	in := engine.VerificationInput{Name: "orders", Request: verify.Request{Before: src, After: src}}
	if err := decode(strings.NewReader(read("suite.json")), &in.Request.Suite); err != nil {
		t.Fatal(err)
	}
	save := func(who string, code int) string {
		t.Helper()
		b, _ := json.Marshal(in)
		return strings.Trim(call(who, "", string(b), code), "\"")
	}
	id := save("admin", 200)
	approve := `{"approved":true,"reason":"reviewed"}`
	path := "/" + id + "/review"
	call("admin", path, approve, 409)
	call("designer", path, approve, 403)
	call("approver", "", "", 403)
	call("verify-reviewer", path, approve, 200)
	call("verify-reviewer", path, approve, 409)
	call("designer", "", "", 200)
	in.Baseline = id
	in.Request.Before.Source = "ignored"
	in.Request.After.Source = read("after.yaml")
	next := save("designer", 200)
	var v engine.Verification
	if err = json.Unmarshal([]byte(call("verify-reviewer", "/"+next, "", 200)), &v); err != nil || v.Violations != 2 || v.Baseline != id {
		t.Fatal(err, v.Violations)
	}
	call("verify-reviewer", "/"+next+"/review", approve, 409)
	call("verify-reviewer", "/"+next+"/review", `{"approved":false,"reason":"skips approval"}`, 200)
	in.Baseline = next
	save("designer", 404)
	if _, err = e.Verification(context.Background(), "other", id); err == nil {
		t.Fatal("cross tenant disclosure")
	}
}
