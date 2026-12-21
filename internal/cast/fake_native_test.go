//go:build !js

package cast

import (
	"os"
	"testing"
)

// fakeCommand starts this test binary as the fake MCP server.
func fakeCommand(t *testing.T) Server {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Server{Command: exe}
}
