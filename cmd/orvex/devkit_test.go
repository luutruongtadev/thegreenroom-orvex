package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDevKitCommands(t *testing.T) {
	t.Setenv("ORVEX_HOME", t.TempDir())
	t.Setenv("DATABASE_URL", "postgres://example/db")
	var out bytes.Buffer
	if err := devKit(nil, &out); err != nil || !strings.Contains(out.String(), "orvex dev up") {
		t.Fatal("usage expected", err, out.String())
	}
	if err := devKit([]string{"nope"}, &out); err == nil || !strings.Contains(err.Error(), "unknown command") {
		t.Fatal(err)
	}
	out.Reset()
	if err := devKit([]string{"doctor"}, &out); err != nil {
		t.Fatal(err, out.String())
	}
	for _, want := range []string{"state directory", "DATABASE_URL", "not running"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("doctor output lacks %q:\n%s", want, out.String())
		}
	}
}

// A state file whose process is gone must not block the next "orvex dev up".
func TestDevStateIgnoresDeadProcess(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ORVEX_HOME", home)
	write := func(pid int) {
		data, _ := json.Marshal(devState{PID: pid, Addr: "127.0.0.1:1"})
		if err := os.WriteFile(filepath.Join(home, "engine.json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if s, err := readDevState(); s != nil || err != nil {
		t.Fatal("no file means no engine", s, err)
	}
	write(os.Getpid())
	if s, _ := readDevState(); s == nil {
		t.Fatal("a live process is an engine")
	}
	write(1 << 30)
	if s, _ := readDevState(); s != nil {
		t.Fatal("a dead process is not an engine")
	}
}
