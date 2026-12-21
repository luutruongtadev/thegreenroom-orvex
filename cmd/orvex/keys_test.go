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
	"github.com/luutruongtadev/thegreenroom-orvex/api/workerpb"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestAPIKeys(t *testing.T) {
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
	tenant, other := uuid.NewString(), uuid.NewString()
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
	person := func(sub, tenant, role string) string {
		b, _ := json.Marshal(map[string]any{"iss": provider.URL, "aud": "orvex", "sub": sub, "tenant": tenant, "roles": []string{role}, "exp": time.Now().Add(time.Minute).Unix()})
		obj, err := signer.Sign(b)
		check(err)
		raw, err := obj.CompactSerialize()
		check(err)
		return raw
	}
	request := func(token, method, tenant, path string, input any, code int) string {
		t.Helper()
		var body []byte
		if input != nil {
			body, _ = json.Marshal(input)
		}
		req := httptest.NewRequest(method, "/api/v1/tenants/"+tenant+path, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != code {
			t.Fatalf("%s %s got %d expected %d %s", method, path, w.Code, code, w.Body.String())
		}
		return w.Body.String()
	}
	for _, id := range []string{tenant, other} {
		_, err = e.SaveTenant(ctx, engine.Tenant{ID: id, Name: "Keys"}, true)
		check(err)
	}
	admin := person("ann", tenant, "admin")
	dep, err := e.Deploy(ctx, tenant, engine.Definition{Format: ".yaml", Source: payment})
	check(err)

	// Only tenant admins manage keys, and only machine roles are allowed.
	request(person("op", tenant, "operator"), "POST", tenant, "/keys", map[string]any{"name": "pay", "roles": []string{"worker"}}, 403)
	request(admin, "POST", tenant, "/keys", map[string]any{"name": "pay", "roles": []string{"admin"}}, 400)
	request(admin, "POST", tenant, "/keys", map[string]any{"name": "pay", "roles": []string{}}, 400)
	var created struct {
		Key    engine.APIKey
		Secret string
	}
	check(json.Unmarshal([]byte(request(admin, "POST", tenant, "/keys", map[string]any{"name": "pay", "roles": []string{"worker", "starter"}}, 200)), &created))
	secret := created.Secret
	if !strings.HasPrefix(secret, "orvex_"+created.Key.ID+"_") {
		t.Fatal(created)
	}
	list := request(admin, "GET", tenant, "/keys", nil, 200)
	if !strings.Contains(list, created.Key.ID) || strings.Contains(list, secret) || strings.Contains(list, "hash") {
		t.Fatal(list)
	}

	// The key works for its roles in its tenant only.
	request(secret, "POST", tenant, "/instances", map[string]any{"process": dep.Process, "version": dep.Version, "businessKey": "K1", "variables": map[string]any{"amount": 3}}, 200)
	claim := request(secret, "POST", tenant, "/jobs/activate", map[string]any{"worker": "pay"}, 200)
	if !strings.Contains(claim, `"BusinessKey":"K1"`) {
		t.Fatal(claim)
	}
	request(secret, "GET", tenant, "/tasks?status=job", nil, 403)
	request(secret, "POST", tenant, "/messages", map[string]any{"name": "x", "correlationKey": "y"}, 403)
	request(secret, "GET", tenant, "/keys", nil, 403)
	request(secret, "POST", other, "/jobs/activate", map[string]any{"worker": "pay"}, 403)
	suffix := "0"
	if strings.HasSuffix(secret, "0") {
		suffix = "1"
	}
	request(secret[:len(secret)-1]+suffix, "POST", tenant, "/jobs/activate", map[string]any{"worker": "pay"}, 401)

	// gRPC accepts the same key.
	w := &workerServer{e: e, auth: auth}
	as := metadata.NewIncomingContext(ctx, metadata.Pairs("authorization", "Bearer "+secret))
	if _, err := w.ActivateJobs(as, &workerpb.ActivateJobsRequest{Tenant: tenant, Worker: "pay"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.ActivateJobs(as, &workerpb.ActivateJobsRequest{Tenant: other, Worker: "pay"}); status.Code(err) != codes.PermissionDenied {
		t.Fatal(err)
	}
	keys, err := e.Keys(ctx, tenant)
	check(err)
	if len(keys) != 1 || keys[0].LastUsed == nil {
		t.Fatal(keys)
	}

	// Revoking stops it at once.
	request(admin, "DELETE", tenant, "/keys/"+created.Key.ID, nil, 200)
	request(admin, "DELETE", tenant, "/keys/"+created.Key.ID, nil, 404)
	request(secret, "POST", tenant, "/jobs/activate", map[string]any{"worker": "pay"}, 401)
	if _, err := w.ActivateJobs(as, &workerpb.ActivateJobsRequest{Tenant: tenant, Worker: "pay"}); status.Code(err) != codes.Unauthenticated {
		t.Fatal(err)
	}
}
