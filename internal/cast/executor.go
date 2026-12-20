// Package cast runs code an agent writes against MCP tools in a local
// sandbox: Castwork, see docs/castwork.md.
package cast

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/fastschema/qjs"
)

// Host is what code in the sandbox reaches: the tools of the connectors
// and Castwork's own helpers. It returns JSON text, or an error the code
// sees as a thrown Error.
type Host interface {
	Call(ctx context.Context, connector, method, args string) (string, error)
	Meta(ctx context.Context, op, arg string) (string, error)
	Log(line string)
}

// Limits bound one run.
type Limits struct {
	Timeout time.Duration
	Memory  int // bytes of the JavaScript heap
}

// DefaultLimits suit code that mostly waits on tools.
var DefaultLimits = Limits{Timeout: 60 * time.Second, Memory: 64 << 20}

// Executor runs code and returns the JSON text of its result. It keeps no
// state between runs.
type Executor interface {
	Run(ctx context.Context, code string, host Host, limits Limits) (string, error)
}

// QuickJS runs code with QuickJS compiled to WebAssembly, inside wazero:
// no network, no host objects, and a file system that is an empty
// directory made for the run and removed after it.
type QuickJS struct {
	// Prelude defines the globals code sees; it calls the host through
	// __cast_call, __cast_meta and __cast_log.
	Prelude string
}

// Transpile turns the agent's TypeScript, an async function expression,
// into JavaScript.
func Transpile(code string) (string, error) {
	r := api.Transform("const __main = ("+code+"\n);", api.TransformOptions{
		Loader: api.LoaderTS,
		Target: api.ES2020,
	})
	if len(r.Errors) > 0 {
		var msgs []string
		for _, e := range r.Errors {
			at := ""
			if e.Location != nil {
				at = fmt.Sprintf("line %d col %d: ", e.Location.Line, e.Location.Column)
			}
			msgs = append(msgs, at+e.Text)
		}
		return "", fmt.Errorf("code does not compile: %s", strings.Join(msgs, "; "))
	}
	return string(r.Code), nil
}

func (q QuickJS) Run(ctx context.Context, code string, host Host, limits Limits) (result string, err error) {
	js, err := Transpile(code)
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "castwork-sandbox-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	// The deadline stops while the run waits for a person.
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	deadline := newClock(limits.Timeout, func() { cancel(errTimeout) })
	defer deadline.stop()
	ctx = context.WithValue(ctx, clockKey{}, deadline)
	var output strings.Builder
	rt, err := qjs.New(qjs.Option{
		CWD:                dir,
		Context:            ctx,
		CloseOnContextDone: true,
		MemoryLimit:        limits.Memory,
		Stdout:             &output,
		Stderr:             &output,
	})
	if err != nil {
		return "", err
	}
	// QuickJS's own heap limit does not hold inside WebAssembly: watch the
	// linear memory instead, and stop the run once it grows past the limit.
	ceiling := uint64(rt.Mem().Size()) + uint64(limits.Memory)
	watched := make(chan struct{})
	defer close(watched)
	go func() {
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-watched:
				return
			case <-ctx.Done():
				return
			case <-tick.C:
				if uint64(rt.Mem().Size()) > ceiling {
					cancel(errMemory)
					return
				}
			}
		}
	}()
	defer func() {
		// A run stopped by its deadline closes the module under the runtime.
		defer func() { _ = recover() }()
		rt.Close()
	}()
	defer func() {
		if r := recover(); r != nil {
			err = stopped(ctx, fmt.Errorf("sandbox: %v", r), limits)
		}
	}()
	c := rt.Context()
	c.SetFunc("__cast_call", func(this *qjs.This) (*qjs.Value, error) {
		a := this.Args()
		if len(a) != 3 {
			return nil, errors.New("__cast_call takes connector, method and args")
		}
		out, err := host.Call(ctx, a[0].String(), a[1].String(), a[2].String())
		if err != nil {
			var a *abort
			if errors.As(err, &a) {
				cancel(a.err)
			}
			return nil, err
		}
		return this.Context().NewString(out), nil
	})
	c.SetFunc("__cast_meta", func(this *qjs.This) (*qjs.Value, error) {
		a := this.Args()
		if len(a) != 2 {
			return nil, errors.New("__cast_meta takes op and arg")
		}
		out, err := host.Meta(ctx, a[0].String(), a[1].String())
		if err != nil {
			var a *abort
			if errors.As(err, &a) {
				cancel(a.err)
			}
			return nil, err
		}
		return this.Context().NewString(out), nil
	})
	c.SetFunc("__cast_log", func(this *qjs.This) (*qjs.Value, error) {
		if a := this.Args(); len(a) > 0 {
			host.Log(a[0].String())
		}
		return this.Context().NewUndefined(), nil
	})
	script := q.Prelude + "\n" + js + `
(async () => {
  if (typeof __main !== "function") throw new Error("code must be a function, such as async () => { ... }");
  const value = await __main();
  return JSON.stringify(value === undefined ? null : value);
})()`
	v, err := c.Eval("codemode.js", qjs.Code(script))
	if err != nil {
		return "", stopped(ctx, err, limits)
	}
	out := v
	if v.IsPromise() {
		if out, err = v.Await(); err != nil {
			return "", stopped(ctx, err, limits)
		}
	}
	defer out.Free()
	if output.Len() > 0 {
		host.Log(strings.TrimSpace(output.String()))
	}
	return out.String(), nil
}

var errMemory = errors.New("out of memory")

// stopped names the limit that ended a run, if one did.
func stopped(ctx context.Context, err error, limits Limits) error {
	var a *abort
	if errors.As(err, &a) {
		return a.err
	}
	cause := context.Cause(ctx)
	if cause != nil && !errors.Is(cause, errMemory) && !errors.Is(cause, errTimeout) && !errors.Is(cause, context.Canceled) && !errors.Is(cause, context.DeadlineExceeded) {
		return cause
	}
	if errors.Is(cause, errTimeout) {
		return fmt.Errorf("stopped after %s", limits.Timeout)
	}
	if errors.Is(cause, errMemory) {
		return fmt.Errorf("out of memory (limit %d MB)", limits.Memory>>20)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("stopped after %s", limits.Timeout)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if strings.Contains(err.Error(), "out of memory") {
		return fmt.Errorf("out of memory (limit %d MB)", limits.Memory>>20)
	}
	return err
}
