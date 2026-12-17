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
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"github.com/google/uuid"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
)

func TestTaskAssignmentHTTP(t *testing.T) {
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
	e, err := engine.Open(ctx, url)
	check(err)
	defer e.Close()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	check(err)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithHeader("kid", "k"))
	check(err)
	mux := http.NewServeMux()
	provider := httptest.NewTLSServer(mux)
	defer provider.Close()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"issuer": provider.URL, "jwks_uri": provider.URL + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k", Algorithm: "RS256", Use: "sig"}}})
	})
	t.Setenv("ORVEX_ISSUER", provider.URL)
	t.Setenv("ORVEX_AUDIENCE", "orvex")
	auth, err := authentication(oidc.ClientContext(ctx, provider.Client()))
	check(err)
	router := engineRouter(e, auth)
	person := func(sub, role string, groups ...string) string {
		b, _ := json.Marshal(map[string]any{"iss": provider.URL, "aud": "orvex", "sub": sub, "tenant": tenant, "roles": []string{role}, "groups": groups, "exp": time.Now().Add(time.Minute).Unix()})
		obj, err := signer.Sign(b)
		check(err)
		raw, err := obj.CompactSerialize()
		check(err)
		return raw
	}
	request := func(auth, path string, input any, status int) string {
		t.Helper()
		method := "GET"
		if input != nil {
			method = "POST"
		}
		data, _ := json.Marshal(input)
		req := httptest.NewRequest(method, "/api/v1/tenants/"+tenant+path, bytes.NewReader(data))
		req.Header.Set("Authorization", "Bearer "+auth)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s got %d expected %d %s", path, w.Code, status, w.Body.String())
		}
		return w.Body.String()
	}
	_, err = e.SaveTenant(ctx, engine.Tenant{ID: tenant, Name: "Assign"}, true)
	check(err)
	dep, err := e.Deploy(ctx, tenant, engine.Definition{Format: ".yaml", Source: `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Expense}
spec:
  start: Approve
  steps:
    Approve: {type: human, candidateGroups: [finance], next: Done}
    Done: {type: end}
`})
	check(err)
	i, err := e.Start(ctx, tenant, engine.StartRequest{Deployment: dep, BusinessKey: "E"})
	check(err)
	alice, dave := person("alice", "approver", "finance"), person("dave", "approver", "sales")
	if s := request(dave, "/tasks", nil, 200); s != "[]" {
		t.Fatal(s)
	}
	if s := request(alice, "/me", nil, 200); !strings.Contains(s, `"Groups":["finance"]`) || !strings.Contains(s, `"Supervisor":false`) {
		t.Fatal(s)
	}
	cmd := engine.Command{Step: "Approve", Revision: i.Revision}
	request(person("w", "worker", "finance"), "/instances/"+i.ID+"/claim", cmd, 403)
	request(dave, "/instances/"+i.ID+"/claim", cmd, 409)
	request(alice, "/instances/"+i.ID+"/claim", cmd, 200)
	// The database member record overrides the token groups.
	_, err = e.SaveMember(ctx, tenant, engine.Member{Subject: "dave", Roles: []string{"approver"}, Groups: []string{"finance"}})
	check(err)
	var task []engine.Instance
	check(json.Unmarshal([]byte(request(alice, "/tasks", nil, 200)), &task))
	if len(task) != 1 || task[0].Assignee != "alice" || request(dave, "/tasks", nil, 200) != "[]" {
		t.Fatal(task)
	}
	cmd.Revision = task[0].Revision
	request(dave, "/instances/"+i.ID+"/assign", engine.Command{Step: "Approve", Revision: cmd.Revision, Assignee: "dave"}, 409)
	var moved engine.Instance
	check(json.Unmarshal([]byte(request(person("ops", "operator"), "/instances/"+i.ID+"/assign", engine.Command{Step: "Approve", Revision: cmd.Revision, Assignee: "dave"}, 200)), &moved))
	if moved.Assignee != "dave" || moved.Actor != "ops" {
		t.Fatal(moved)
	}
	request(dave, "/instances/"+i.ID+"/complete", engine.Command{Step: "Approve", Revision: moved.Revision}, 200)

	// Messages need the publisher role and never return process data.
	src, err := os.ReadFile("../../examples/order-events.yaml")
	check(err)
	dep, err = e.Deploy(ctx, tenant, engine.Definition{Format: ".yaml", Source: string(src)})
	check(err)
	_, err = e.Start(ctx, tenant, engine.StartRequest{Deployment: dep, BusinessKey: "O", Variables: map[string]any{"orderId": "O-1"}})
	check(err)
	msg := engine.Message{Name: "payment-received", CorrelationKey: "O-1", Variables: map[string]any{"amount": 5}}
	request(alice, "/messages", msg, 403)
	if s := request(person("bus", "publisher"), "/messages", msg, 200); strings.Contains(s, "Variables") || !strings.Contains(s, `"BusinessKey":"O"`) {
		t.Fatal(s)
	}
	request(person("bus", "publisher"), "/messages", msg, 404)

	// With timeToLive an early message is buffered: 202, then 409 for the same ID.
	early := map[string]any{"name": "payment-received", "correlationKey": "O-2", "variables": map[string]any{"amount": 9}, "timeToLive": 60, "messageId": "m-2"}
	if s := request(person("bus", "publisher"), "/messages", early, 202); !strings.Contains(s, `"Buffered":true`) {
		t.Fatal(s)
	}
	request(person("bus", "publisher"), "/messages", early, 409)
	request(person("bus", "publisher"), "/messages", nil, 403)
	if s := request(person("ops", "operator"), "/messages", nil, 200); !strings.Contains(s, `"MessageID":"m-2"`) || strings.Contains(s, "amount") {
		t.Fatal(s)
	}
	started, err := e.Start(ctx, tenant, engine.StartRequest{Deployment: dep, BusinessKey: "O2", Variables: map[string]any{"orderId": "O-2"}})
	check(err)
	if started.Variables["paid"] != int64(9) {
		t.Fatal(started.Variables)
	}
}
