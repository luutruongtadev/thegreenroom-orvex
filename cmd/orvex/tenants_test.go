package main

import (
	"context"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
)

func TestManagedAccess(t *testing.T) {
	db := os.Getenv("ORVEX_TEST_DB")
	if db == "" {
		t.Skip("set ORVEX_TEST_DB")
	}
	e, err := engine.Open(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	id := uuid.NewString()
	t.Setenv("ORVEX_PLATFORM_ADMINS", "owner")
	router := engineRouter(e, func(ctx context.Context, s string) (identity, error) {
		return identity{Subject: s, Tenant: id, Roles: []string{"admin"}}, nil
	})
	check := func(who, method, path, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/tenants"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+who)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s got %d: %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	check("member", "POST", "", "{}", 403)
	check("owner", "POST", "", `{"ID":"`+id+`","Name":"A"}`, 200)
	base := "/" + id
	check("member", "PUT", base+"/members", "{}", 403)
	check("owner", "PUT", base+"/members", `{"Subject":"member","Roles":["approver"]}`, 200)
	check("member", "GET", base+"/tasks", "", 200)
	check("member", "GET", base+"/definitions", "", 403)
	check("owner", "PUT", base+"/members", `{"Subject":"member","Disabled":true}`, 200)
	check("member", "GET", base+"/tasks", "", 403)
	check("owner", "PUT", base, `{"Name":"B","Locked":true}`, 200)
	check("owner", "GET", base+"/tasks", "", 403)
	check("owner", "PUT", base, `{"Name":"B"}`, 200)
	check("owner", "GET", base+"/tasks", "", 200)
}
