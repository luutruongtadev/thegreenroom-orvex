// Package cast runs code an agent writes against MCP tools in a local
// sandbox: Castwork, see docs/castwork.md.
package cast

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/evanw/esbuild/pkg/api"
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

// wrap is the script one run evaluates: the prelude, the agent's code as
// __main, and a call of it whose promise settles to the JSON text of its
// result.
func wrap(prelude, js string) string {
	return prelude + "\n" + js + `
(async () => {
  if (typeof __main !== "function") throw new Error("code must be a function, such as async () => { ... }");
  const value = await __main();
  return JSON.stringify(value === undefined ? null : value);
})()`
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
