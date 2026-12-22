// Pure logic behind OrvexExpressionEditor. It has no editor or DOM
// dependency so completions and diagnostics can be tested with Node.

export type ScopeVar = {
  Path: string;
  Type: string;
  Status: string;
  Sources: string[];
};
export type Scope = {
  vars: ScopeVar[];
  // Input variables typed in the Modeler, used for live evaluation.
  sample?: Record<string, unknown>;
  // Final variables of the selected Simulate case.
  simulated?: Record<string, unknown>;
  labels?: Record<string, string>;
  // Result or form fields of the selected task, for output sources.
  fields?: [string, string][];
};
export type Mode = "condition" | "path" | "assignee" | "result" | "target";
export type Language = "cel" | "feel";
export type Entry = {
  path: string;
  type: string;
  status: string;
  sources: string[];
  source: string;
};
export type Problem = {
  from: number;
  to: number;
  severity: "error" | "warning";
  message: string;
};
export type Reference = { path: string; from: number; to: number };
export type Row = {
  path: string;
  type: string;
  value: unknown;
  source: string;
};

const segment = /^[A-Za-z_]\w*$/;
export const pathPattern = /^[A-Za-z_]\w*(?:\.[A-Za-z_]\w*)*$/;
const own = (o: unknown, k: string) =>
  !!o && typeof o === "object" && Object.hasOwn(o, k);

export function typeOf(v: unknown): string {
  if (typeof v === "string") return "string";
  if (typeof v === "boolean") return "bool";
  if (Number.isInteger(v)) return "int";
  if (typeof v === "number") return "number";
  if (Array.isArray(v)) return "array";
  if (v && typeof v === "object") return "object";
  return "";
}

export function lookup(vars: unknown, path: string): unknown {
  let v = vars;
  for (const k of path.split(".")) {
    if (!own(v, k) || Array.isArray(v)) return undefined;
    v = (v as Record<string, unknown>)[k];
  }
  return v;
}

function label(sources: string[], labels: Record<string, string> = {}) {
  return sources.map((s) => (s === "Process" ? s : labels[s] || s)).join(", ");
}

// Every path the editor knows: scope from the IR first, then sample values
// that are not declared anywhere.
export function entries(scope: Scope): Map<string, Entry> {
  const out = new Map<string, Entry>();
  for (const v of scope.vars)
    out.set(v.Path, {
      path: v.Path,
      type: v.Type,
      status: v.Status,
      sources: v.Sources || [],
      source: label(v.Sources || [], scope.labels),
    });
  function walk(o: unknown, prefix: string, depth: number) {
    if (!o || typeof o !== "object" || Array.isArray(o) || depth > 4) return;
    for (const [k, v] of Object.entries(o)) {
      if (!segment.test(k)) continue;
      const path = prefix + k;
      if (!out.has(path))
        out.set(path, {
          path,
          type: typeOf(v),
          status: "sample",
          sources: [],
          source: "Process Input",
        });
      walk(v, path + ".", depth + 1);
    }
  }
  walk(scope.sample, "", 0);
  return out;
}

export function members(all: Map<string, Entry>, parent: string): Entry[] {
  const prefix = parent ? parent + "." : "";
  const rank: Record<string, number> = {
    available: 0,
    sample: 1,
    partial: 2,
    later: 3,
    elsewhere: 4,
  };
  return [...all.values()]
    .filter(
      (e) =>
        e.path.startsWith(prefix) && !e.path.slice(prefix.length).includes("."),
    )
    .sort(
      (a, b) =>
        (rank[a.status] ?? 5) - (rank[b.status] ?? 5) ||
        a.path.localeCompare(b.path),
    );
}

export type Operator = { label: string; detail: string; insert?: string };
export function operators(type: string, lang: Language): Operator[] {
  const compare = [
    { label: ">", detail: "Greater than" },
    { label: ">=", detail: "Greater or equal" },
    { label: "<", detail: "Less than" },
    { label: "<=", detail: "Less or equal" },
  ];
  if (lang === "feel") {
    const equality = [
      { label: "=", detail: "Equal" },
      { label: "!=", detail: "Not equal" },
    ];
    if (type === "int" || type === "number") return [...compare, ...equality];
    // Dates are text; compare them after date("2026-12-31").
    if (type === "string" || type === "bool") return equality;
    return [];
  }
  const equal = [
    { label: "==", detail: "Equal" },
    { label: "!=", detail: "Not equal" },
  ];
  switch (type) {
    case "int":
    case "number":
      return [...compare, ...equal];
    case "string":
      return [
        ...equal,
        {
          label: "startsWith",
          detail: "Starts with",
          insert: '.startsWith("")',
        },
        { label: "endsWith", detail: "Ends with", insert: '.endsWith("")' },
        { label: "contains", detail: "Contains", insert: '.contains("")' },
        { label: "in", detail: "One of", insert: 'in [""]' },
      ];
    case "bool":
      return [
        ...equal,
        { label: "&&", detail: "And" },
        { label: "||", detail: "Or" },
      ];
    case "array":
      return [
        { label: "size", detail: "Number of items", insert: ".size() > 0" },
        {
          label: "exists",
          detail: "Any item matches",
          insert: ".exists(x, x)",
        },
      ];
  }
  return [];
}

const reserved = new Set([
  "true",
  "false",
  "null",
  "in",
  "and",
  "or",
  "not",
  "has",
  "size",
  "int",
  "uint",
  "double",
  "string",
  "bool",
  "bytes",
  "dyn",
  "type",
  "now",
]);

// Variable references in a CEL or FEEL condition, skipping string literals,
// method names and comprehension variables such as x in items.all(x, x > 0).
export function references(src: string): Reference[] {
  const local = new Set(
    [
      ...src.matchAll(
        /\.(?:all|exists|exists_one|map|filter)\(\s*([A-Za-z_]\w*)\s*,/g,
      ),
    ].map((m) => m[1]),
  );
  const out: Reference[] = [];
  for (let i = 0; i < src.length;) {
    const c = src[i];
    if (c === '"' || c === "'") {
      for (i++; i < src.length && src[i] !== c; i++) if (src[i] === "\\") i++;
      i++;
      continue;
    }
    if (/[A-Za-z_]/.test(c) && (i === 0 || !/[\w.]/.test(src[i - 1]))) {
      let path = /^[A-Za-z_]\w*(?:\.[A-Za-z_]\w*)*/.exec(src.slice(i))![0];
      const end = i + path.length;
      if (/^\s*\(/.test(src.slice(end))) {
        const dot = path.lastIndexOf(".");
        path = dot < 0 ? "" : path.slice(0, dot);
      }
      const root = path.split(".")[0];
      if (path && !reserved.has(root) && !local.has(root))
        out.push({ path, from: i, to: i + path.length });
      i = end;
      continue;
    }
    i++;
  }
  return out;
}

// References in a FEEL expression. Its functions have names with spaces,
// and loops name their items.
function computed(src: string): Reference[] {
  const text = src.replace(
    /\b(?:date and time|days and time duration|years and months duration|string length|upper case|lower case|starts with|ends with|list contains|day of week|week of year)(?=\s*\()/g,
    (name) => " ".repeat(name.length),
  );
  const words = new Set(
    "if then else for return some every satisfies between instance of".split(
      " ",
    ),
  );
  for (const m of text.matchAll(
    /\b(?:for|some|every|,)\s*([A-Za-z_]\w*)\s+in\b/g,
  ))
    words.add(m[1]);
  return references(text).filter((r) => !words.has(r.path.split(".")[0]));
}

function availability(
  all: Map<string, Entry>,
  ref: Reference,
): Problem | undefined {
  const at = (severity: Problem["severity"], message: string): Problem => ({
    from: ref.from,
    to: ref.to,
    severity,
    message,
  });
  const e = all.get(ref.path);
  if (!e) {
    const parts = ref.path.split(".");
    for (let n = parts.length - 1; n > 0; n--) {
      const parent = all.get(parts.slice(0, n).join("."));
      if (!parent) continue;
      if (parent.type === "object")
        return at(
          "warning",
          `${ref.path} is not declared. Declare it to check its type.`,
        );
      return at("error", `${parent.path} is ${parent.type}, not an object`);
    }
    return at("error", `${ref.path} is not declared`);
  }
  switch (e.status) {
    case "partial":
      return at(
        "warning",
        `${e.path} is only set on some paths, by ${e.source}`,
      );
    case "later":
      return at(
        "error",
        `${e.path} is written by ${e.source}, which has not run at this point`,
      );
    case "elsewhere":
      return at(
        "error",
        `${e.path} is written only on another branch, by ${e.source}`,
      );
    case "sample":
      return at(
        "warning",
        `${e.path} exists only in Input variables. Declare it before deploying.`,
      );
  }
}

// A path optionally prefixed with "=", as used by mappings and assignees.
function pathAt(src: string): Reference | undefined {
  const m = /^(\s*(?:=\s*)?)(.*?)\s*$/s.exec(src);
  if (!m || !m[2]) return;
  return { path: m[2], from: m[1].length, to: m[1].length + m[2].length };
}

export function diagnose(
  src: string,
  mode: Mode,
  all: Map<string, Entry>,
  fields: [string, string][] = [],
): Problem[] {
  if (mode === "condition")
    return references(src)
      .map((r) => availability(all, r))
      .filter((p): p is Problem => !!p);
  if (mode === "assignee" && !src.trim().startsWith("=")) return [];
  const ref = pathAt(src);
  if (!ref) return [];
  const problem = (severity: Problem["severity"], message: string) => [
    { from: ref.from, to: ref.to, severity, message },
  ];
  if (ref.from > 0 && src.includes("=") && !pathPattern.test(ref.path)) {
    // A FEEL expression. Results of the task come before process variables;
    // names the editor cannot place are left to Validate.
    return computed(src)
      .filter((r) => !fields.some(([k]) => k === r.path.split(".")[0]))
      .map((r) => all.has(r.path) && availability(all, r))
      .filter((p): p is Problem => !!p);
  }
  if (!pathPattern.test(ref.path))
    return problem("error", "Expected a variable path such as customer.id");
  if (mode === "result")
    return fields.some(([k]) => k === ref.path)
      ? []
      : problem(
          "error",
          `${ref.path} is not a declared result. Add it under Result types or Form fields.`,
        );
  if (mode === "target")
    return all.has(ref.path) && all.get(ref.path)!.status !== "sample"
      ? []
      : problem(
          "error",
          `Declare ${ref.path} in process variables or Variable types.`,
        );
  const p = availability(all, ref);
  if (p) return [p];
  const e = all.get(ref.path);
  if (mode === "assignee" && e && e.type !== "string")
    return problem(
      "error",
      `Assignee must be a string, ${e.path} is ${e.type}`,
    );
  return [];
}

// Types sent with a live evaluation: every known path, top-level only
// because the compiler checks nested fields through their parent object.
export function typesFor(all: Map<string, Entry>): Record<string, string> {
  const out: Record<string, string> = {};
  for (const e of all.values())
    if (e.type && !e.path.includes(".") && e.path !== "now")
      out[e.path] = e.type;
  return out;
}

function put(target: Record<string, unknown>, path: string, value: unknown) {
  const parts = path.split(".");
  let o = target;
  for (const k of parts.slice(0, -1)) {
    const next = o[k];
    o[k] =
      next && typeof next === "object" && !Array.isArray(next)
        ? { ...(next as object) }
        : {};
    o = o[k] as Record<string, unknown>;
  }
  o[parts.at(-1)!] = value;
}

// Sample values for a live evaluation. Values written by an earlier task
// come from the selected Simulate case when Input variables lack them.
export function sampleFor(scope: Scope, src: string) {
  const all = entries(scope);
  const vars: Record<string, unknown> = { ...(scope.sample || {}) };
  const rows: Row[] = [];
  const seen = new Set<string>();
  for (const r of references(src)) {
    if (seen.has(r.path)) continue;
    seen.add(r.path);
    const e = all.get(r.path);
    let value = lookup(scope.sample, r.path);
    const task = e && e.status !== "sample" && e.sources[0] !== "Process";
    let source = task ? e.source + " output" : "Process Input";
    if (value === undefined && task) {
      value = lookup(scope.simulated, r.path);
      if (value !== undefined) {
        put(vars, r.path, value);
        source = "Simulated · " + e.source;
      }
    }
    if (value === undefined) source = "No sample value";
    rows.push({ path: r.path, type: e?.type || typeOf(value), value, source });
  }
  return { vars, rows };
}

export function format(v: unknown): string {
  if (v === undefined) return "—";
  if (Number.isInteger(v)) return (v as number).toLocaleString("en-US");
  return JSON.stringify(v);
}

// CEL reports "ERROR: <input>:1:9: message". Map it back to a range.
export function compileProblem(src: string, error: string): Problem {
  const m = /<input>:(\d+):(\d+):\s*([^\n]*)/.exec(error);
  if (!m) return { from: 0, to: src.length, severity: "error", message: error };
  const lines = src.split("\n");
  let from = Math.max(0, Number(m[2]) - 1);
  for (let i = 0; i < Number(m[1]) - 1 && i < lines.length; i++)
    from += lines[i].length + 1;
  from = Math.min(from, src.length);
  const word = /^[\w.]+/.exec(src.slice(from))?.[0].length || 1;
  return {
    from,
    to: Math.min(src.length, from + word),
    severity: "error",
    message: m[3],
  };
}
