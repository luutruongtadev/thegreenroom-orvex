import { useState } from "react";
import type { ScopeVar } from "./expression";

type Data = Record<string, unknown>;
type Step = { ID: string; Kind: string; Worker?: string; Name?: string };
const modes = {
  isNodeExecuted: "Must execute",
  not: "Must not execute",
  isNodeSkipped: "Must be skipped",
  endedAt: "Must end here",
  isWaitingAt: "Must wait here",
  timerFired: "Timer must fire",
  executedBefore: "Must complete before",
  sla: "Maximum time (seconds)",
  variable: "Final variable equals",
};
const key = (d: Data, k: string) =>
  Object.keys(d).find((v) => v.toLowerCase() === k.toLowerCase()) ?? k;
const get = (d: Data, k: string) => d[key(d, k)];
const edit = (d: Data, k: string, v: unknown) => ({ ...d, [key(d, k)]: v });
const dict = (v: unknown): Data =>
  v && typeof v === "object" && !Array.isArray(v) ? (v as Data) : {};
const str = JSON.stringify;
function parse(text: string) {
  const v = JSON.parse(text, (_, x) => {
    if (
      typeof x === "number" &&
      Number.isInteger(x) &&
      !Number.isSafeInteger(x)
    )
      throw Error("Use CLI for large integers.");
    return x;
  });
  if (v !== dict(v)) throw Error("Expected a JSON object");
  return v as Data;
}
function scalar(text: string, type: string) {
  if (type === "string") return text;
  if (type === "bool" && text !== "true" && text !== "false")
    throw Error("Enter true or false");
  if (
    type === "int" &&
    (!/^-?\d+$/.test(text) || !Number.isSafeInteger(Number(text)))
  )
    throw Error("Enter a safe integer");
  if (type === "array" || type === "object") {
    const v = JSON.parse(text);
    if (!v || typeof v !== "object" || Array.isArray(v) !== (type === "array"))
      throw Error("Expected " + type);
    return v;
  }
  if (type === "number" && (!text.trim() || !Number.isFinite(Number(text))))
    throw Error("Enter a number");
  if (type === "int" || type === "number") return Number(text);
  if (type === "bool") return text === "true";
  try {
    return JSON.parse(text);
  } catch {
    return text;
  }
}
function remove(d: Data, k: string) {
  const copy = { ...d };
  delete copy[k];
  return copy;
}
function Entries({
  values,
  set,
  schema,
  label,
}: {
  values: Data;
  set: (v: Data) => void;
  schema: Data;
  label: string;
}) {
  const [name, choose] = useState(""),
    [value, write] = useState(""),
    [error, warn] = useState("");
  const type = String(schema[name] || "auto");
  return (
    <div className="case-fields">
      {Object.entries(values).map(([k, v]) => (
        <div className="row" key={k}>
          <button
            title="Edit value"
            onClick={() => {
              choose(k);
              write(
                typeof v === "string" && schema[k] === "string" ? v : str(v),
              );
            }}
          >
            {k} = {str(v)}
          </button>
          <button
            aria-label={"Remove " + k}
            onClick={() => set(remove(values, k))}
          >
            ×
          </button>
        </div>
      ))}
      <div className="row">
        <input
          list="case-fields"
          placeholder={label}
          aria-label={label}
          value={name}
          onChange={(e) => choose(e.target.value)}
        />
        <input
          placeholder={type}
          aria-label={label + " value"}
          value={value}
          onChange={(e) => write(e.target.value)}
        />
        <button
          disabled={!name.trim()}
          onClick={() => {
            try {
              set({ ...values, [name]: scalar(value, type) });
              write("");
              choose("");
              warn("");
            } catch (e) {
              warn(String(e));
            }
          }}
        >
          Set {label.toLowerCase()}
        </button>
      </div>
      {error && <small className="bad">{error}</small>}
    </div>
  );
}
type Props = {
  source: string;
  save: (s: string) => void;
  steps: Step[];
  focus?: string;
  schema: Data;
  scope: ScopeVar[];
  initial: Data;
  mocks: Data;
};
export function CaseEditor({
  source,
  save,
  steps,
  focus,
  schema,
  scope,
  initial,
  mocks,
}: Props) {
  const [idx, select] = useState(0),
    [mode, rule] = useState("isNodeExecuted"),
    [target, pick] = useState(""),
    [value, write] = useState(""),
    [field, choose] = useState(""),
    [error, warn] = useState(""),
    [raw, toggle] = useState(false);
  let suite: Data = {},
    cases: Data[] = [],
    issue = "";
  try {
    suite = parse(source);
    const rows = get(suite, "cases") ?? [];
    if (!Array.isArray(rows) || rows.some((v) => v !== dict(v)))
      throw Error("Expected a cases array");
    cases = rows;
  } catch (e) {
    issue = String(e);
  }
  const pos = Math.min(idx, Math.max(0, cases.length - 1)),
    c = cases[pos];
  function update(next: Data[]) {
    save(JSON.stringify(edit(suite, "cases", next), null, 2));
  }
  function patch(k: string, v: unknown) {
    update(cases.map((row, i) => (i === pos ? edit(row, k, v) : row)));
  }
  function add(seed: Data) {
    let n = cases.length + 1;
    while (cases.some((x) => get(x, "id") === "case-" + n)) n++;
    update([...cases, edit(seed, "id", "case-" + n)]);
    select(cases.length);
  }
  const node = steps.find((s) => s.ID === focus);
  const options = steps.map((s) => (
    <option key={s.ID} value={s.ID}>
      {s.Name || s.ID}
      {s.Name ? " · " + s.ID : ""}
    </option>
  ));
  const id = target || node?.ID || steps[0]?.ID || "";
  const names: Data = { ...schema, ...dict(get(suite, "types")) };
  for (const [k, v] of Object.entries(dict(get(suite, "variables"))))
    names[k] = get(dict(v), "type");
  for (const v of scope) names[v.Path] = v.Type;
  const overrides = dict(c && get(c, "mocks"));
  const task = node?.ID || "";
  const shared = dict(get(suite, "mocks") ?? mocks);
  const mock = dict(
    overrides[task] ?? shared[task] ?? shared[node?.Worker || ""],
  );
  const assertions = c && get(c, "assert");
  const checks = Array.isArray(assertions) ? assertions : [];
  function append() {
    try {
      let expr = mode + "(" + str(id) + ")";
      if (mode === "not") expr = "!isNodeExecuted(" + str(id) + ")";
      if (mode === "sla")
        expr = "totalDuration() <= duration('PT" + scalar(value, "int") + "S')";
      if (mode === "executedBefore")
        expr = "executedBefore(" + str(id) + "," + str(field) + ")";
      if (mode === "variable")
        expr =
          "global" +
          field
            .split(".")
            .map((k) => "[" + str(k) + "]")
            .join("") +
          " == " +
          str(scalar(value, String(names[field])));
      patch("assert", [...checks, expr]);
      warn("");
    } catch (e) {
      warn(String(e));
    }
  }
  return (
    <div className="case-studio">
      <div className="row">
        <strong>Test cases</strong>
        <span className="spacer" />
        <button aria-pressed={!raw} onClick={() => toggle(false)}>
          Visual cases
        </button>
        <button aria-pressed={raw} onClick={() => toggle(true)}>
          Suite JSON
        </button>
        <label className="filePick">
          Import suite
          <input
            type="file"
            accept=".json"
            onChange={async (e) => {
              const f = e.target.files?.[0];
              e.target.value = "";
              if (!f) return;
              try {
                const s = await f.text();
                parse(s);
                save(s);
                select(0);
                warn("");
              } catch (e) {
                warn(String(e));
              }
            }}
          />
        </label>
        <button
          disabled={!!issue}
          onClick={() => {
            let bundle = suite;
            if (get(bundle, "types") === undefined)
              bundle = edit(bundle, "types", schema);
            if (get(bundle, "mocks") === undefined)
              bundle = edit(bundle, "mocks", mocks);
            if (get(bundle, "cases") === undefined)
              bundle = edit(bundle, "cases", [
                { id: "preview", variables: initial },
              ]);
            const a = document.createElement("a");
            a.href = URL.createObjectURL(
              new Blob([str(bundle, null, 2)], { type: "application/json" }),
            );
            a.download = "suite.json";
            a.click();
            setTimeout(() => URL.revokeObjectURL(a.href), 1000);
          }}
        >
          Export suite
        </button>
      </div>
      {error && (
        <p role="alert" className="bad">
          {error}
        </p>
      )}
      {issue && <p className="bad">{issue}</p>}
      {raw || issue ? (
        <textarea
          aria-label="Verify suite JSON"
          spellCheck={false}
          value={source}
          onChange={(e) => save(e.target.value)}
        />
      ) : (
        <div className="case-work">
          <aside>
            <button onClick={() => add({ variables: initial })}>
              + New case
            </button>
            {cases.map((row, i) => (
              <button
                key={i}
                className={i === pos ? "picked" : ""}
                onClick={() => select(i)}
              >
                {String(get(row, "id") || "Untitled")}
              </button>
            ))}
          </aside>
          {!c ? (
            <p>
              Create a case to choose its start, worker responses and expected
              outcome. The current inputs will be copied.
            </p>
          ) : (
            <div>
              <div className="row">
                <input
                  aria-label="Case ID"
                  value={String(get(c, "id") ?? "")}
                  onChange={(e) => patch("id", e.target.value)}
                />
                <button onClick={() => add(c)}>Duplicate</button>
                <button
                  onClick={() => {
                    if (confirm("Delete this case?"))
                      update(cases.filter((_, i) => i !== pos));
                  }}
                >
                  Delete case
                </button>
              </div>
              <div className="row">
                {["start", "stop"].map((k) => {
                  const v = get(c, k);
                  return (
                    <label key={k}>
                      {k === "start" ? "Start at" : "Stop before"}
                      {Array.isArray(v) ? (
                        <span>{v.join(", ")} · edit in JSON</span>
                      ) : (
                        <select
                          value={String(v ?? "")}
                          onChange={(e) =>
                            patch(k, e.target.value || undefined)
                          }
                        >
                          <option value="">
                            {k === "start" ? "Process start" : "Process end"}
                          </option>
                          {options}
                        </select>
                      )}
                    </label>
                  );
                })}
              </div>
              <div className="row case-focus">
                <b>{node?.Name || task || "Select a task on the canvas"}</b>
                {task && (
                  <>
                    <button onClick={() => patch("start", task)}>
                      Start here
                    </button>
                    <button onClick={() => patch("stop", task)}>
                      Stop before this
                    </button>
                  </>
                )}
              </div>
              <datalist id="case-fields">
                {Object.keys(names).map((k) => (
                  <option key={k} value={k}>
                    {String(names[k])}
                  </option>
                ))}
              </datalist>
              <h3>Inputs</h3>
              <Entries
                label="Variable"
                key={"input" + pos}
                values={dict(get(c, "variables"))}
                set={(v) => patch("variables", v)}
                schema={names}
              />
              {node &&
                ["serviceTask", "userTask", "job", "human", "message"].includes(
                  node.Kind,
                ) && (
                  <>
                    <h3>Mock · {task}</h3>
                    <div className="row">
                      <label>
                        Seconds
                        <input
                          type="number"
                          min="0"
                          value={Number(get(mock, "seconds") ?? 0)}
                          onChange={(e) =>
                            patch("mocks", {
                              ...overrides,
                              [task]: edit(
                                mock,
                                "seconds",
                                Number(e.target.value),
                              ),
                            })
                          }
                        />
                      </label>
                      <button
                        onClick={() => patch("mocks", remove(overrides, task))}
                      >
                        Use suite mock
                      </button>
                    </div>
                    <Entries
                      label="Output"
                      key={task + pos}
                      values={dict(get(mock, "output"))}
                      set={(v) =>
                        patch("mocks", {
                          ...overrides,
                          [task]: edit(mock, "output", v),
                        })
                      }
                      schema={names}
                    />
                  </>
                )}
              <h3>Expected outcome</h3>
              {checks.map((a, i) => (
                <div key={i} className="row">
                  <code>{String(a)}</code>
                  <button
                    onClick={() =>
                      patch(
                        "assert",
                        checks.filter((_, j) => i !== j),
                      )
                    }
                  >
                    Remove
                  </button>
                </div>
              ))}
              <div className="row">
                <select
                  aria-label="Assertion"
                  value={mode}
                  onChange={(e) => {
                    rule(e.target.value);
                    choose("");
                    write("");
                  }}
                >
                  {Object.entries(modes).map(([k, v]) => (
                    <option key={k} value={k}>
                      {v}
                    </option>
                  ))}
                </select>
                {mode === "variable" ? (
                  <input
                    list="case-fields"
                    value={field}
                    placeholder="Variable"
                    onChange={(e) => choose(e.target.value)}
                  />
                ) : (
                  mode !== "sla" && (
                    <select
                      aria-label="Assertion node"
                      value={id}
                      onChange={(e) => pick(e.target.value)}
                    >
                      {options}
                    </select>
                  )
                )}
                {mode === "executedBefore" && (
                  <select
                    aria-label="Second node"
                    value={field}
                    onChange={(e) => choose(e.target.value)}
                  >
                    <option value="">Select next step</option>
                    {options}
                  </select>
                )}
                {["variable", "sla"].includes(mode) && (
                  <input
                    aria-label="Expected value"
                    value={value}
                    onChange={(e) => write(e.target.value)}
                  />
                )}
                <button
                  disabled={
                    (!id && mode !== "sla" && mode !== "variable") ||
                    (["executedBefore", "variable"].includes(mode) && !field)
                  }
                  onClick={append}
                >
                  Add assertion
                </button>
              </div>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
