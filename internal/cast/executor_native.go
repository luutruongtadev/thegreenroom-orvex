//go:build !js

package cast

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/fastschema/qjs"
)

// QuickJS runs code with QuickJS compiled to WebAssembly, inside wazero:
// no network, no host objects, and a file system that is an empty
// directory made for the run and removed after it.
type QuickJS struct {
	// Prelude defines the globals code sees; it calls the host through
	// __cast_call, __cast_meta and __cast_log.
	Prelude string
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
	script := wrap(q.Prelude, js)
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
