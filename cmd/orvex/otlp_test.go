package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/otlp"
	"google.golang.org/protobuf/proto"
)

func TestTracesOverHTTP(t *testing.T) {
	url := os.Getenv("ORVEX_TEST_DB")
	if url == "" {
		t.Skip("set ORVEX_TEST_DB")
	}
	ctx := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	e, err := engine.Open(ctx, url)
	check(err)
	defer e.Close()
	tenant := uuid.NewString()
	dep, err := e.Deploy(ctx, tenant, engine.Definition{Format: ".yaml", Source: payment})
	check(err)
	i, err := e.Start(ctx, tenant, engine.StartRequest{Deployment: dep, BusinessKey: "k", Variables: map[string]any{"amount": 1}})
	check(err)
	c, err := e.Claim(ctx, tenant, "pay")
	check(err)
	router := engineRouter(e, nil)
	send := func(kind string, body []byte, zip bool) *httptest.ResponseRecorder {
		if zip {
			var b bytes.Buffer
			z := gzip.NewWriter(&b)
			z.Write(body)
			z.Close()
			body = b.Bytes()
		}
		r := httptest.NewRequest("POST", "/api/v1/tenants/"+tenant+"/otlp/v1/traces", bytes.NewReader(body))
		r.Header.Set("Content-Type", kind)
		if zip {
			r.Header.Set("Content-Encoding", "gzip")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	trace := func(span string, revision int64) []byte {
		return []byte(fmt.Sprintf(`{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"0123456789abcdef0123456789abcdef","spanId":%q,"name":"chat","startTimeUnixNano":"1000000000","endTimeUnixNano":"2000000000",
"attributes":[{"key":"gen_ai.operation.name","value":{"stringValue":"chat"}},{"key":"orvex.instance_id","value":{"stringValue":%q}},{"key":"orvex.step","value":{"stringValue":"Pay"}},{"key":"orvex.revision","value":{"intValue":"%d"}}]}]}]}]}`, span, i.ID, revision))
	}
	if w := send("application/json", trace("00000000000000a1", c.Revision), true); w.Code != 200 || w.Body.String() != "{}" {
		t.Fatal(w.Code, w.Body)
	}
	data, err := otlp.Decode("application/json", trace("00000000000000a2", c.Revision))
	check(err)
	raw, err := proto.Marshal(data)
	check(err)
	if w := send("application/x-protobuf", raw, false); w.Code != 200 || w.Body.Len() != 0 {
		t.Fatal(w.Code, w.Body)
	}
	if w := send("application/json", trace("00000000000000a3", 99), false); w.Code != 200 || !strings.Contains(w.Body.String(), `"rejectedSpans":1`) {
		t.Fatal(w.Code, w.Body)
	}
	if w := send("text/plain", nil, false); w.Code != 400 {
		t.Fatal(w.Code)
	}
	acts, err := e.Activities(ctx, tenant, i.ID, 0)
	check(err)
	if len(acts) != 2 {
		t.Fatal(acts)
	}
}
