package cast

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// identifier is a connector name code can use as a global.
var identifier = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

// reserved names a connector cannot take.
var reserved = map[string]bool{"cast": true, "snippet": true, "console": true, "globalThis": true, "JSON": true, "Object": true, "Promise": true}

// Prelude defines the globals of the sandbox: one object per connector,
// whose methods call its tools, plus cast and console. Tool results come
// back parsed; a tool error is thrown.
func Prelude(connectors []string) string {
	var b strings.Builder
	b.WriteString(`"use strict";
const __cast_text = (v) => typeof v === "string" ? v : JSON.stringify(v);
const __cast_tool = (connector, method, args) => {
  if (args !== undefined && (args === null || typeof args !== "object" || Array.isArray(args)))
    throw new TypeError(connector + "." + method + " takes one object of arguments");
  return Promise.resolve().then(() => JSON.parse(__cast_call(connector, method, JSON.stringify(args ?? {}))));
};
const __cast_namespace = (connector) => new Proxy(Object.freeze({}), {
  get: (_, method) => typeof method === "string" && method !== "then"
    ? (args) => __cast_tool(connector, method, args)
    : undefined,
});
globalThis.console = Object.freeze({
  log: (...a) => __cast_log(a.map(__cast_text).join(" ")),
  info: (...a) => __cast_log(a.map(__cast_text).join(" ")),
  warn: (...a) => __cast_log("warn: " + a.map(__cast_text).join(" ")),
  error: (...a) => __cast_log("error: " + a.map(__cast_text).join(" ")),
});
globalThis.cast = Object.freeze({
  search: async (q) => JSON.parse(__cast_meta("search", String(q ?? ""))),
  describe: async (path) => JSON.parse(__cast_meta("describe", String(path ?? ""))),
  peek: async (handle, opts) => JSON.parse(__cast_meta("peek", JSON.stringify({ ...(opts ?? {}), handle: String(handle ?? "") }))),
  load: async (handle) => JSON.parse(__cast_meta("load", String(handle ?? ""))),
  run: async (name, input) => {
    if (input !== undefined && (input === null || typeof input !== "object" || Array.isArray(input)))
      throw new TypeError("cast.run takes a snippet name and an input object");
    const src = __cast_meta("run", JSON.stringify({ name: String(name), input: input ?? {} }));
    return (0, eval)("(" + src + ")")(input ?? {});
  },
  step: async (name, fn) => {
    if (typeof fn !== "function") throw new TypeError("cast.step takes a name and a function");
    const s = JSON.parse(__cast_meta("step", String(name)));
    if (s.replay) {
      if (s.error !== undefined) throw new Error(s.error);
      return s.value;
    }
    if (s.untracked) return fn();
    let value;
    try {
      value = await fn();
    } catch (e) {
      __cast_meta("step:fail", String(e && e.message !== undefined ? e.message : e));
      throw e;
    }
    __cast_meta("step:end", JSON.stringify(value === undefined ? null : value));
    return value;
  },
});
`)
	for _, c := range connectors {
		name, _ := json.Marshal(c)
		fmt.Fprintf(&b, "globalThis[%s] = __cast_namespace(%s);\n", name, name)
	}
	return b.String()
}

// ValidConnector reports whether a configured name can be a namespace.
func ValidConnector(name string) error {
	if !identifier.MatchString(name) || reserved[name] || strings.HasPrefix(name, "__cast") {
		return fmt.Errorf("connector name %q must be a JavaScript identifier other than cast or console", name)
	}
	return nil
}
