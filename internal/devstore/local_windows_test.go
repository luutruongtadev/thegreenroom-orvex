//go:build windows

package devstore

import (
	"net"
	"strconv"
	"testing"
	"time"
)

// pg_ctl hands its handles to the server it starts. Start must still return.
func TestWindowsLocalStartReturns(t *testing.T) {
	if !HasLocalPostgres() {
		t.Skip("no PostgreSQL installed")
	}
	t.Setenv("DATABASE_URL", "")
	t.Setenv("ORVEX_HOME", t.TempDir())
	t.Setenv("ORVEX_DEV_PG_PORT", "54391")
	done := make(chan error, 1)
	var store *Store
	go func() {
		var err error
		store, err = Start(nil)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Minute):
		t.Fatal("Start did not return: pg_ctl output is held open by the server")
	}
	defer func() {
		if err := store.Stop(); err != nil {
			t.Error(err)
		}
	}()
	c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(54391), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
}
