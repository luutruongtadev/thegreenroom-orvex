package engine

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/google/uuid"
)

func TestTenantLimits(t *testing.T) {
	url := os.Getenv("ORVEX_TEST_DB")
	if url == "" {
		t.Skip("set ORVEX_TEST_DB")
	}
	ctx := context.Background()
	e, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	tenant := Tenant{ID: uuid.NewString(), Name: "Pilot", MaxActive: 1, MaxVersions: 1}
	if _, err = e.SaveTenant(ctx, tenant, true); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("../examples/payment.orvex.yaml")
	if err != nil {
		t.Fatal(err)
	}
	d := Definition{Format: ".yaml", Source: string(b)}
	dep, err := e.Deploy(ctx, tenant.ID, d)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.Deploy(ctx, tenant.ID, d); !errors.Is(err, ErrLimit) {
		t.Fatal(err)
	}
	ch := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := e.Start(ctx, tenant.ID, StartRequest{Deployment: dep, BusinessKey: uuid.NewString()})
			ch <- err
		}()
	}
	a, bErr := <-ch, <-ch
	if a == nil {
		a, bErr = bErr, a
	}
	if !errors.Is(a, ErrLimit) || bErr != nil {
		t.Fatal(a, bErr)
	}
	tenants, err := e.Tenants(ctx, tenant.ID)
	if err != nil || len(tenants) != 1 || tenants[0].Active != 1 || tenants[0].Jobs != 1 {
		t.Fatal(tenants, err)
	}
	tenant.Locked = true
	if _, err = e.SaveTenant(ctx, tenant, false); err != nil {
		t.Fatal(err)
	}
	if _, err = e.Claim(ctx, tenant.ID, "check-invoice"); !errors.Is(err, ErrLocked) {
		t.Fatal(err)
	}
}
