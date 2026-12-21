//go:build js

package cast

import "syscall/js"

// In Castwork's build for Node, castwork-node/src/host.mjs lends the Go
// code what WebAssembly lacks: the sandbox, SQLite, child processes and
// the environment. See docs/castwork.md, "Castwork cho Node.js".
func jsHost() js.Value { return js.Global().Get("castworkHost") }

func jsBytes(v js.Value) []byte {
	b := make([]byte, v.Get("length").Int())
	js.CopyBytesToGo(b, v)
	return b
}

func jsArray(b []byte) js.Value {
	a := js.Global().Get("Uint8Array").New(len(b))
	js.CopyBytesToJS(a, b)
	return a
}

// jsError is the text of a JavaScript error argument, or "" for none.
func jsError(v js.Value) string {
	if v.IsUndefined() || v.IsNull() || v.String() == "" {
		return ""
	}
	return v.String()
}
