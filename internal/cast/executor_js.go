//go:build js

package cast

import (
	"context"
	"errors"
	"syscall/js"
)

// QuickJS runs code with QuickJS compiled to WebAssembly in a worker thread
// of Node (castwork-node/src/sandbox.mjs): no network, no file system and
// no Node objects. Tool calls are synchronous inside QuickJS, as in the
// native build. A run that passes its deadline or is aborted is stopped by
// terminating the worker.
type QuickJS struct {
	// Prelude defines the globals code sees; it calls the host through
	// __cast_call, __cast_meta and __cast_log.
	Prelude string
}

func (q QuickJS) Run(ctx context.Context, code string, host Host, limits Limits) (string, error) {
	src, err := Transpile(code)
	if err != nil {
		return "", err
	}
	// The deadline stops while the run waits for a person.
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	deadline := newClock(limits.Timeout, func() { cancel(errTimeout) })
	defer deadline.stop()
	ctx = context.WithValue(ctx, clockKey{}, deadline)

	type end struct {
		out string
		err error
	}
	ended := make(chan end, 1)
	finish := func(e end) {
		select {
		case ended <- e:
		default:
		}
	}
	answer := func(reply js.Value, ask func() (string, error)) {
		go func() {
			out, err := ask()
			if err != nil {
				var a *abort
				if errors.As(err, &a) {
					cancel(a.err)
				}
				reply.Invoke(err.Error(), js.Null())
				return
			}
			reply.Invoke(js.Null(), out)
		}()
	}
	var funcs []js.Func
	fn := func(f func(args []js.Value)) js.Func {
		g := js.FuncOf(func(_ js.Value, args []js.Value) any { f(args); return nil })
		funcs = append(funcs, g)
		return g
	}
	handlers := map[string]any{
		"call": fn(func(a []js.Value) {
			connector, method, args, reply := a[0].String(), a[1].String(), a[2].String(), a[3]
			answer(reply, func() (string, error) { return host.Call(ctx, connector, method, args) })
		}),
		"meta": fn(func(a []js.Value) {
			op, arg, reply := a[0].String(), a[1].String(), a[2]
			answer(reply, func() (string, error) { return host.Meta(ctx, op, arg) })
		}),
		"log":  fn(func(a []js.Value) { host.Log(a[0].String()) }),
		"done": fn(func(a []js.Value) { finish(end{out: a[0].String()}) }),
		"fail": fn(func(a []js.Value) { finish(end{err: errors.New(a[0].String())}) }),
	}
	run := jsHost().Call("sandbox", wrap(q.Prelude, src), limits.Memory, js.ValueOf(handlers))
	defer func() {
		run.Call("stop")
		for _, f := range funcs {
			f.Release()
		}
	}()
	select {
	case e := <-ended:
		if e.err != nil {
			return "", stopped(ctx, e.err, limits)
		}
		return e.out, nil
	case <-ctx.Done():
		return "", stopped(ctx, ctx.Err(), limits)
	}
}
