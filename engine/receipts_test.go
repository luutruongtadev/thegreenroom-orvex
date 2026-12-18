package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"
)

func TestStartOnceConcurrent(t *testing.T) {
	db := os.Getenv("ORVEX_TEST_DB")
	if db == "" {
		t.Skip("set ORVEX_TEST_DB")
	}
	ctx := context.Background()
	e, err := Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	tenant := fmt.Sprint(time.Now().UnixNano())
	source, err := os.ReadFile("../examples/verify/before.yaml")
	if err != nil {
		t.Fatal(err)
	}
	d, err := e.Deploy(ctx, tenant, Definition{Format: ".yaml", Source: string(source), Types: map[string]string{"amount": "int"}})
	if err != nil {
		t.Fatal(err)
	}
	req := StartRequest{d, "sale", map[string]any{"amount": int64(123)}}
	bad := req
	bad.Version += 1000
	if _, err = e.StartOnce(ctx, tenant, "evt", bad); err == nil {
		t.Fatal("missing deployment should roll back")
	}
	ids := make(chan string, 8)
	for range cap(ids) {
		go func() {
			id, err := e.StartOnce(ctx, tenant, "evt", req)
			if err != nil {
				t.Error(err)
			}
			ids <- id
		}()
	}
	first := <-ids
	for range cap(ids) - 1 {
		if id := <-ids; id != first || id == "" {
			t.Errorf("conflicting IDs %q %q", first, id)
		}
	}
	req.BusinessKey = "another"
	if _, err = e.StartOnce(ctx, tenant, "evt", req); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}
