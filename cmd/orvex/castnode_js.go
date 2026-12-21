//go:build js

// Castwork's build for Node: only the cast commands of the orvex binary,
// compiled to WebAssembly and run by castwork-node/src/host.mjs. Build it
// with castwork-node/build.mjs, which names the files of this package that
// it takes (this one, cast*.go, mcpwire.go, hookfile.go and version.go).

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"syscall/js"
)

func main() {
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "cast" {
		args = args[1:]
	}
	var err error
	switch {
	case len(args) == 1 && (args[0] == "version" || args[0] == "--version"):
		fmt.Println("castwork", buildVersion, "(Node.js)")
	default:
		err = castCLI(args, nodeStdin(), nodeStdout{})
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Exit(0)
}

// castCommand is how a client starts this program: node and host.mjs.
func castCommand() ([]string, error) {
	c := js.Global().Get("castworkHost").Get("command")
	if c.Type() != js.TypeObject || c.Length() == 0 {
		return nil, errors.New("castwork: the Node host did not say how it was started")
	}
	cmd := make([]string, c.Length())
	for i := range cmd {
		cmd[i] = c.Index(i).String()
	}
	return cmd, nil
}

// nodeStdin reads Node's process.stdin, which hands over data in callbacks.
func nodeStdin() io.Reader {
	q := &stdinQueue{}
	q.more = sync.NewCond(&q.mu)
	data := js.FuncOf(func(_ js.Value, a []js.Value) any {
		b := make([]byte, a[0].Get("length").Int())
		js.CopyBytesToGo(b, a[0])
		q.mu.Lock()
		q.buf = append(q.buf, b...)
		q.mu.Unlock()
		q.more.Broadcast()
		return nil
	})
	end := js.FuncOf(func(js.Value, []js.Value) any {
		q.mu.Lock()
		q.closed = true
		q.mu.Unlock()
		q.more.Broadcast()
		return nil
	})
	js.Global().Get("castworkHost").Get("stdin").Call("listen", data, end)
	return q
}

type stdinQueue struct {
	mu     sync.Mutex
	more   *sync.Cond
	buf    []byte
	closed bool
}

func (q *stdinQueue) Read(p []byte) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.buf) == 0 && !q.closed {
		q.more.Wait()
	}
	if len(q.buf) == 0 {
		return 0, io.EOF
	}
	n := copy(p, q.buf)
	q.buf = q.buf[n:]
	return n, nil
}

// nodeStdout writes through process.stdout and waits until Node took it.
type nodeStdout struct{}

func (nodeStdout) Write(b []byte) (int, error) {
	a := js.Global().Get("Uint8Array").New(len(b))
	js.CopyBytesToJS(a, b)
	done := make(chan string, 1)
	var f js.Func
	f = js.FuncOf(func(_ js.Value, r []js.Value) any {
		e := ""
		if s := r[0]; s.Type() == js.TypeString {
			e = s.String()
		}
		done <- e
		go f.Release()
		return nil
	})
	js.Global().Get("castworkHost").Call("writeStdout", a, f)
	if e := <-done; e != "" {
		return 0, errors.New(e)
	}
	return len(b), nil
}
