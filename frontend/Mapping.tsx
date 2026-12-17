import { useMemo, useState } from "react";
import type { Element } from "bpmn-js/lib/model/Types";
import { OrvexExpressionEditor } from "./ExpressionEditor";
import type { Mode, Scope } from "./expression";

type BO = Element["businessObject"];
type Pair = [string, string];
type Rule = { target: string; source: string };
const extension = (bo: BO, name: string) =>
  bo.extensionElements?.values?.find((e: BO) => e.$type === "zeebe:" + name);
export function property(bo: BO, name: string): Record<string, string> {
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
  const definition = extension(bo, "AssignmentDefinition");
  const [assignee, assign] = useState<string>(definition?.assignee || "");
  const [groups, setGroups] = useState<string>(
    definition?.candidateGroups || "",
  );
  const [users, setUsers] = useState<string>(definition?.candidateUsers || "");
  return {
    inputs,
    setInputs,
    outputs,
    setOutputs,
    schema,
    setSchema,
    assignee,
    assign,
    groups,
    setGroups,
    users,
    setUsers,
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
  // Zeebe stores candidates as comma-separated attributes.
  const list = (raw: string) =>
    [
      ...new Set(
        raw
          .split(",")
          .map((x) => x.trim())
          .filter(Boolean),
      ),
    ].join(",") || undefined;
  const candidateGroups = list(b.groups),
    candidateUsers = list(b.users);
  if (b.assignee || candidateGroups || candidateUsers)
    values.push(
      create("AssignmentDefinition", {
        assignee: b.assignee || undefined,
        candidateGroups,
        candidateUsers,
      }),
    );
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
  variables,
  simulated,
  scope,
}: {
  node: Element;
  b: Binding;
  variables: string;
  simulated?: Record<string, unknown>;
  scope: Scope;
}) {
  const bo = node.businessObject;
  // Output sources read the task's own result or form fields.
  const results = useMemo(
    (): Scope => ({ ...scope, fields: b.schema }),
    [scope, b.schema],
  );
  function parse(raw: string) {
    try {
      return JSON.parse(raw) || {};
    } catch {
      return {};
    }
  }
  const vars = parse(variables);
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
    list?: Mode,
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
              <OrvexExpressionEditor
                label={title + " source"}
                placeholder={
                  list === "result" ? "Result field" : "= customer.id"
                }
                mode={list}
                scope={list === "result" ? results : scope}
                value={v}
                onChange={(x) => update([k, x])}
              />
            )}
            {list === "result" ? (
              <OrvexExpressionEditor
                label={title + " target"}
                placeholder="Process variable"
                mode="target"
                scope={scope}
                value={k}
                onChange={(x) => update([x, v])}
              />
            ) : (
              <input
                placeholder={list ? "Target" : "Field name"}
                aria-label={title + " target"}
                value={k}
                onChange={(e) => update([e.target.value, v])}
              />
            )}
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
      {b.field === "form" && (
        <label>
          Assignee
          <OrvexExpressionEditor
            label="Assignee"
            placeholder="Subject or = reviewer"
            mode="assignee"
            scope={scope}
            value={b.assignee}
            onChange={b.assign}
          />
        </label>
      )}
      {b.field === "form" && (
        <>
          <label>
            Candidate groups
            <input
              placeholder="finance, managers"
              value={b.groups}
              onChange={(e) => b.setGroups(e.target.value)}
            />
          </label>
          <label>
            Candidate users
            <input
              placeholder="alice, bob"
              value={b.users}
              onChange={(e) => b.setUsers(e.target.value)}
            />
          </label>
          <small className="exprNote">
            Candidates may claim the task while no one is assigned. Leave all
            three empty to offer it to every approver.
          </small>
        </>
      )}
      {bo.$type !== "bpmn:IntermediateCatchEvent" && (
        <>
          {rows("Inputs", b.inputs, b.setInputs, "path")}
          <details open>
            <summary>Input preview</summary>
            <pre>
              {JSON.stringify(b.inputs.length ? preview : vars, null, 2)}
            </pre>
          </details>
        </>
      )}
      {simulated?.[bo.id] !== undefined && (
        <details open>
          <summary>Simulated input</summary>
          <pre>{JSON.stringify(simulated[bo.id], null, 2)}</pre>
        </details>
      )}
      {rows(
        b.field === "form"
          ? "Form fields"
          : bo.$type === "bpmn:IntermediateCatchEvent"
            ? "Payload types"
            : "Result types",
        b.schema,
        b.setSchema,
      )}
      {rows("Outputs", b.outputs, b.setOutputs, "result")}
    </>
  );
}
