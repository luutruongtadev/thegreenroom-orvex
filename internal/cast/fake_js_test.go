//go:build js

package cast

import (
	"os"
	"syscall/js"
	"testing"
)

// fakeCommand starts this test binary as the fake MCP server, on Node
// through castwork-node/test/go-test-exec.mjs as the test itself runs.
func fakeCommand(t *testing.T) Server {
	t.Helper()
	runner, wasm := os.Getenv("CASTWORK_GO_TEST_RUNNER"), os.Getenv("CASTWORK_WASM")
	if runner == "" || wasm == "" {
		t.Skip("run through castwork-node/test/go-test-exec.mjs")
	}
	return Server{Command: js.Global().Get("process").Get("execPath").String(), Args: []string{runner, wasm}}
}
