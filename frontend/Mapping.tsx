import { useState } from "react";
import type { Element } from "bpmn-js/lib/model/Types";

type BO = Element["businessObject"];
type Pair = [string, string];
type Rule = { target: string; source: string };
const extension = (bo: BO, name: string) =>
  bo.extensionElements?.values?.find((e: BO) => e.$type === "zeebe:" + name);
function property(bo: BO, name: string): Record<string, string> {
  const value = extension(bo, "Properties")?.properties?.find(
    (p: BO) => p.name === "orvex." + name,
  )?.value;
  try {
    const data = JSON.parse(value || "{}");
    return data && typeof data === "object" ? data : {};
  } catch {
    return {};
  }
}
const rules = (bo: BO, key: string): Pair[] =>
  (extension(bo, "IoMapping")?.[key + "Parameters"] || []).map((r: Rule) => [
    r.target,
    r.source,
  ]);
export function useBinding(bo: BO) {
  const [inputs, setInputs] = useState(() => rules(bo, "input"));
  const [outputs, setOutputs] = useState(() => rules(bo, "output"));
  const field =
    bo.$type === "bpmn:Process"
      ? "variables"
      : bo.$type === "bpmn:UserTask"
        ? "form"
        : "results";
  const [schema, setSchema] = useState(() =>
    Object.entries(property(bo, field)),
  );
  const [assignee, assign] = useState<string>(
    extension(bo, "AssignmentDefinition")?.assignee || "",
  );
  return {
    inputs,
    setInputs,
    outputs,
    setOutputs,
    schema,
    setSchema,
    assignee,
    assign,
    field,
  };
}
type Binding = ReturnType<typeof useBinding>;
type Factory = { create: (name: string, props: Record<string, unknown>) => BO };
export function writeBinding(bo: BO, b: Binding, m: Factory, worker?: BO) {
  const values: BO[] = (bo.extensionElements?.values || []).filter(
    (e: BO) =>
      ![
        "zeebe:Properties",
        "zeebe:AssignmentDefinition",
        "zeebe:IoMapping",
        "zeebe:TaskDefinition",
      ].includes(e.$type),
  );
  const create = (name: string, props: Record<string, unknown>) =>
    m.create("zeebe:" + name, props);
  for (const pairs of [b.inputs, b.outputs, b.schema]) {
    if (
      new Set(pairs.map(([k]) => k)).size !== pairs.length ||
      pairs.some(([k, v]) => !k.trim() || !v.trim())
    )
      throw Error("Complete each mapping and use unique targets.");
  }
  if (worker) values.push(worker);
  if (b.assignee)
    values.push(create("AssignmentDefinition", { assignee: b.assignee }));
  if (b.inputs.length || b.outputs.length) {
    const params = (name: string, pairs: Pair[]) =>
      pairs.map(([target, source]) => create(name, { target, source }));
    const io = create("IoMapping", {
      inputParameters: params("Input", b.inputs),
      outputParameters: params("Output", b.outputs),
    });
    for (const p of [...io.inputParameters, ...io.outputParameters])
      p.$parent = io;
    values.push(io);
  }
  const properties = (extension(bo, "Properties")?.properties || []).filter(
    (p: BO) => p.name !== "orvex." + b.field,
  );
  if (b.schema.length)
    properties.push(
      create("Property", {
        name: "orvex." + b.field,
        value: JSON.stringify(Object.fromEntries(b.schema)),
      }),
    );
  if (properties.length) {
    const group = create("Properties", { properties });
    for (const p of properties) p.$parent = group;
    values.push(group);
  }
  if (!values.length) return undefined;
  const ext = m.create("bpmn:ExtensionElements", { values });
  ext.$parent = bo;
  for (const e of values) e.$parent = ext;
  return ext;
}
export function Mapping({
  node,
  b,
  types,
  variables,
  simulated,
}: {
  node: Element;
  b: Binding;
  types: string;
  variables: string;
  simulated?: Record<string, unknown>;
}) {
  const bo = node.businessObject;
  const tips = new Map<string, string>();
  const seen = new Set<string>();
  function upstream(n: Element) {
    if (seen.has(n.id)) return;
    seen.add(n.id);
    for (const [k] of rules(n.businessObject, "output")) tips.set(k, n.id);
    for (const edge of n.incoming || [])
      if (edge.source) upstream(edge.source as Element);
  }
  for (const edge of node.incoming || [])
    if (edge.source) upstream(edge.source as Element);
  function parse(raw: string) {
    try {
      return JSON.parse(raw) || {};
    } catch {
      return {};
    }
  }
  const vars = parse(variables);
  const schema = {
    ...property(bo.$parent || bo, "variables"),
    ...parse(types),
  };
  const names = [...new Set([...tips.keys(), ...Object.keys(schema)])];
  const preview: Record<string, unknown> = Object.create(null);
  for (const [k, v] of b.inputs) {
    const value = v
      .replace(/^\s*=\s*/, "")
      .split(".")
      .reduce(
        (o, key) => (Object.hasOwn(o ?? {}, key) ? o[key] : undefined),
        vars,
      );
    const parts = k.split(".");
    let target = preview;
    for (const key of parts.slice(0, -1)) {
      if (!Object.hasOwn(target, key)) target[key] = Object.create(null);
      const nested = target[key];
      if (
        !nested ||
        typeof nested !== "object" ||
        Object.getPrototypeOf(nested) !== null
      )
        break;
      target = nested as Record<string, unknown>;
    }
    target[parts.at(-1)!] =
      value ?? "Missing input · run Simulate for upstream values";
  }
  const rows = (
    title: string,
    pairs: Pair[],
    set: (p: Pair[]) => void,
    list?: string,
  ) => (
    <div className="mappingRows">
      <div>
        <strong>{title}</strong>
        <button
          type="button"
          aria-label={"Add " + title}
          onClick={() => {
            set([...pairs, ["", list ? "" : "string"]]);
            pending();
          }}
        >
          +
        </button>
      </div>
      {pairs.map(([k, v], i) => {
        function update(pair: Pair) {
          set(pairs.map((x, j) => (i === j ? pair : x)));
        }
        return (
          <fieldset key={i}>
            {list && (
              <input
                placeholder="Source"
                aria-label={title + " source"}
                list={list}
                value={v}
                onChange={(e) => update([k, e.target.value])}
              />
            )}
            <input
              placeholder={list ? "Target" : "Field name"}
              list={list === "results" ? "variables" : undefined}
              aria-label={title + " target"}
              value={k}
              onChange={(e) => update([e.target.value, v])}
            />
            {!list && (
              <select
                aria-label="Field type"
                value={v}
                onChange={(e) => update([k, e.target.value])}
              >
                {[
                  "string",
                  "int",
                  "bool",
                  ...(b.field === "form" ? [] : ["array", "object"]),
                ].map((t) => (
                  <option key={t}>{t}</option>
                ))}
              </select>
            )}
            <button
              type="button"
              aria-label={"Remove " + title}
              onClick={() => {
                set(pairs.filter((_, j) => i !== j));
                pending();
              }}
            >
              ×
            </button>
          </fieldset>
        );
      })}
    </div>
  );
  function pending() {
    document.querySelector(".properties")?.setAttribute("data-pending", "true");
  }
  if (b.field === "variables")
    return rows("Process variables", b.schema, b.setSchema);
  return (
    <>
      <datalist id="variables">
        {names.map((n) => (
          <option key={n} value={n}>
            {tips.get(n) || schema[n]}
          </option>
        ))}
      </datalist>
      <datalist id="results">
        {b.schema.map(([k, v], i) => (
          <option key={i} value={k}>
            {v}
          </option>
        ))}
      </datalist>
      {b.field === "form" && (
        <label>
          Assignee
          <input
            placeholder="Subject or = reviewer"
            value={b.assignee}
            onChange={(e) => b.assign(e.target.value)}
          />
        </label>
      )}
      {rows("Inputs", b.inputs, b.setInputs, "variables")}
      <details open>
        <summary>Input preview</summary>
        <pre>{JSON.stringify(b.inputs.length ? preview : vars, null, 2)}</pre>
      </details>
      {simulated?.[bo.id] !== undefined && (
        <details open>
          <summary>Simulated input</summary>
          <pre>{JSON.stringify(simulated[bo.id], null, 2)}</pre>
        </details>
      )}
      {rows(
        b.field === "form" ? "Form fields" : "Result types",
        b.schema,
        b.setSchema,
      )}
      {rows("Outputs", b.outputs, b.setOutputs, "results")}
    </>
  );
}
