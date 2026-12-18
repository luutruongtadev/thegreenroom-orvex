//go:build windows

package devkit

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestWindowsRunLinesUseGitBash(t *testing.T) {
	if Shell() == "" {
		t.Skip("Git for Windows not installed")
	}
	var out bytes.Buffer
	env := append(os.Environ(), "ORVEX_VAR_GOAL=search")
	code, err := execute(context.Background(), time.Minute, t.TempDir(), `echo "$ORVEX_VAR_GOAL" > goal.txt && test -s goal.txt && cat goal.txt`, env, &out)
	if err != nil || code != 0 || strings.TrimSpace(out.String()) != "search" {
		t.Fatal(code, err, out.String())
	}
}

func TestWindowsRunLinesWithCmd(t *testing.T) {
	t.Setenv("ORVEX_SHELL", "cmd")
	var out bytes.Buffer
	code, err := execute(context.Background(), time.Minute, t.TempDir(), `echo "two words" && exit /b 3`, os.Environ(), &out)
	if err != nil || code != 3 || !strings.Contains(out.String(), `"two words"`) {
		t.Fatal(code, err, out.String())
	}
}

// A timeout ends the whole tree: ping, started by cmd.exe, holds the
// output pipe, and Wait would block on it if only cmd.exe ended.
func TestWindowsTimeoutStopsTheTree(t *testing.T) {
	t.Setenv("ORVEX_SHELL", "cmd")
	began := time.Now()
	_, err := execute(context.Background(), 2*time.Second, t.TempDir(), `ping -n 60 127.0.0.1`, os.Environ(), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "stopped after") {
		t.Fatal(err)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Fatal("tree kept running for", took)
	}
}

func TestWindowsHookCommand(t *testing.T) {
	if got := HookCommand(`C:\Program Files\Orvex\orvex.exe`); got != `"C:/Program Files/Orvex/orvex.exe" dev hook` {
		t.Fatal(got)
	}
}
