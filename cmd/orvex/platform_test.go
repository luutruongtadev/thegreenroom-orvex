package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"github.com/google/uuid"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
)

func TestPlatform(t *testing.T) {
	url := os.Getenv("ORVEX_TEST_DB")
	if url == "" {
		t.Skip("set ORVEX_TEST_DB")
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	tenant := uuid.NewString()
	other := uuid.NewString()
	e, err := engine.OpenWithPolicies(ctx, url, map[string]engine.Policy{tenant: {Approval: "Manager", Workers: []string{"pay"}}})
	check(err)
	defer e.Close()
	_, err = e.SaveTenant(ctx, engine.Tenant{ID: tenant, Name: "Test"}, true)
	check(err)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	check(err)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithHeader("kid", "test"))
	check(err)
	mux := http.NewServeMux()
	provider := httptest.NewTLSServer(mux)
	defer provider.Close()
	issuer := provider.URL
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"issuer": issuer, "jwks_uri": issuer + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "test", Algorithm: "RS256", Use: "sig"}}})
	})
	t.Setenv("ORVEX_ISSUER", issuer)
	t.Setenv("ORVEX_AUDIENCE", "orvex")
	auth, err := authentication(oidc.ClientContext(ctx, provider.Client()))
	check(err)
	router := engineRouter(e, auth)
	token := func(tid, role, aud string) string {
		b, err := json.Marshal(map[string]any{"iss": issuer, "aud": aud, "sub": "operator-1", "tenant": tid, "roles": []string{role}, "exp": time.Now().Add(time.Minute).Unix()})
		check(err)
		obj, err := signer.Sign(b)
		check(err)
		raw, err := obj.CompactSerialize()
		check(err)
		return raw
	}
	request := func(auth, path string, input any, status int) []byte {
		t.Helper()
		method := "GET"
		if input != nil {
			method = "POST"
		}
		data, err := json.Marshal(input)
		check(err)
		req := httptest.NewRequest(method, "/api/v1/tenants/"+tenant+path, bytes.NewReader(data))
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s got %d expected %d %s", path, w.Code, status, w.Body.String())
		}
		return w.Body.Bytes()
	}
	author := token(tenant, "designer", "orvex")
	approver := token(tenant, "approver", "orvex")
	request("", "/tasks", nil, 401)
	request(token(tenant, "admin", "wrong"), "/tasks", nil, 401)
	request(token(other, "admin", "orvex"), "/tasks", nil, 403)
	request(author, "/tasks", nil, 403)
	request(author, "/releases/production", engine.ReleaseRequest{}, 403)
	request(approver, "/releases?process=Review", nil, 403)
	request(approver, "/tasks?status=job", nil, 403)
	request(approver, "/definitions", struct{}{}, 403)
	request(approver, "/instances/test/fixture", nil, 403)
	request(author, "/instances/test/fork", engine.ForkRequest{}, 403)
	request(author, "/instances/test/decisions", nil, 403)
	request(author, "/metrics", nil, 403)
	request(token(tenant, "operator", "orvex"), "/metrics", nil, 200)
	b, err := os.ReadFile("../../examples/verify/before.yaml")
	check(err)
	bypass := engine.Definition{Format: ".yaml", Source: string(b), Types: map[string]string{"amount": "int"}}
	request(author, "/modeler/validate", bypass, 400)
	request(approver, "/modeler/native", bypass, 403)
	request(author, "/modeler/native", bypass, 200)
	request(author, "/modeler/expression", testExpression{Language: "cel", Source: "42 > 1"}, 200)
	request(author, "/definitions", bypass, 400)
	_, err = e.Deploy(ctx, other, bypass)
	check(err)
	// Existing versions must also pass new policy on start.
	legacy, err := engine.Open(ctx, url)
	check(err)
	old, err := legacy.Deploy(ctx, tenant, bypass)
	legacy.Close()
	check(err)
	starter := token(tenant, "starter", "orvex")
	request(starter, "/instances", engine.StartRequest{Deployment: old, BusinessKey: "legacy", Variables: map[string]any{"amount": 1}}, 400)
	d := engine.Definition{Format: ".yaml", Source: `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Order}
spec:
  start: Manager
  steps:
    Manager: {type: human, next: Done}
    Done: {type: end}`}
	request(author, "/modeler/validate", d, 200)
	request(author, "/modeler/preview", d, 200)
	var dep engine.Deployment
	check(json.Unmarshal(request(author, "/definitions", d, 200), &dep))
	var i engine.Instance
	check(json.Unmarshal(request(starter, "/instances", engine.StartRequest{Deployment: dep, BusinessKey: "valid"}, 200), &i))
	diagramPath := "/instances/" + i.ID + "/diagram"
	request(author, diagramPath, nil, 403)
	request(approver, "/processes", nil, 403)
	request(token(other, "operator", "orvex"), "/processes", nil, 403)
	request(token(tenant, "operator", "orvex"), "/processes", nil, 200)
	request(token(other, "admin", "orvex"), diagramPath, nil, 403)
	var graph engine.Diagram
	check(json.Unmarshal(request(approver, diagramPath, nil, 200), &graph))
	if graph.Instance.Step != "Manager" || graph.Instance.Version != dep.Version || len(graph.Nodes) != 3 {
		t.Fatal(graph)
	}
	path := "/instances/" + i.ID + "/complete"
	request(token(tenant, "worker", "orvex"), path, engine.Command{Revision: 1, Lease: "fake"}, 409)
	check(json.Unmarshal(request(approver, path, engine.Command{Revision: 1}, 200), &i))
	request(approver, diagramPath, nil, 409)
	request(token(tenant, "operator", "orvex"), diagramPath, nil, 200)
	if i.Actor != "operator-1" || i.Status != "completed" {
		t.Fatal(i)
	}
}
