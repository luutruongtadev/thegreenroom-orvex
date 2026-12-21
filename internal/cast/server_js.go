//go:build js

package cast

import (
	"errors"
	"io"
	"os"
	"sync"
	"syscall/js"
)

// server is a started MCP server: its stdin and stdout, a way to stop it,
// and a channel closed once it has exited.
type server struct {
	in   io.WriteCloser
	out  io.Reader
	kill func()
	done chan struct{}
}

// startServer starts s through Node's child_process, with Node's
// environment plus the server's own, in which $VAR and ${VAR} name
// variables of the Node process.
func startServer(s Server, stderr io.Writer) (*server, error) {
	h := jsHost()
	env := map[string]any{}
	for k, v := range s.Env {
		env[k] = os.Expand(v, func(name string) string {
			if v := h.Call("getenv", name); v.Type() == js.TypeString {
				return v.String()
			}
			return ""
		})
	}
	args := make([]any, len(s.Args))
	for i, a := range s.Args {
		args[i] = a
	}
	out := newQueue()
	p := &server{out: out, done: make(chan struct{})}
	var funcs []js.Func
	fn := func(f func(args []js.Value)) js.Func {
		g := js.FuncOf(func(_ js.Value, args []js.Value) any { f(args); return nil })
		funcs = append(funcs, g)
		return g
	}
	var once sync.Once
	onOut := fn(func(a []js.Value) { out.push(jsBytes(a[0])) })
	onErr := fn(func(a []js.Value) { b := jsBytes(a[0]); go stderr.Write(b) })
	onExit := fn(func(a []js.Value) {
		once.Do(func() {
			out.close()
			close(p.done)
			go func() {
				for _, f := range funcs {
					f.Release()
				}
			}()
		})
	})
	child := h.Call("spawn", s.Command, js.ValueOf(args), s.Cwd, js.ValueOf(env), onOut, onErr, onExit)
	if e := child.Get("error"); e.Type() == js.TypeString {
		for _, f := range funcs {
			f.Release()
		}
		return nil, errors.New(e.String())
	}
	p.in = &childStdin{child: child}
	p.kill = func() { child.Call("kill") }
	return p, nil
}

// childStdin writes to the server's stdin and waits until Node has
// handed the bytes on.
type childStdin struct{ child js.Value }

func (w *childStdin) Write(b []byte) (int, error) {
	done := make(chan string, 1)
	var f js.Func
	f = js.FuncOf(func(_ js.Value, a []js.Value) any {
		done <- jsError(a[0])
		go f.Release()
		return nil
	})
	w.child.Call("write", jsArray(b), f)
	if e := <-done; e != "" {
		return 0, errors.New(e)
	}
	return len(b), nil
}

func (w *childStdin) Close() error {
	w.child.Call("closeStdin")
	return nil
}

// queue is a pipe whose writer never blocks: Node hands over output in
// callbacks, which must return at once.
type queue struct {
	mu     sync.Mutex
	more   *sync.Cond
	buf    []byte
	closed bool
}

func newQueue() *queue {
	q := &queue{}
	q.more = sync.NewCond(&q.mu)
	return q
}

func (q *queue) push(b []byte) {
	q.mu.Lock()
	q.buf = append(q.buf, b...)
	q.mu.Unlock()
	q.more.Broadcast()
}

func (q *queue) close() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.more.Broadcast()
}

func (q *queue) Read(p []byte) (int, error) {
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
