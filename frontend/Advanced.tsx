import { useContext, useEffect, useState } from "react";
import type Modeler from "bpmn-js/lib/Modeler";
import type Modeling from "bpmn-js/lib/features/modeling/Modeling";
import type { Element } from "bpmn-js/lib/model/Types";
import { Session } from "./api";
import { property } from "./Mapping";

type BO = Element["businessObject"];
type Factory = { create: (name: string, props: Record<string, unknown>) => BO };
type AI = {
  model?: string;
  system?: string;
  prompt?: string;
  fields?: unknown;
  temperature?: number;
  maxTokens?: number;
  repairs?: number;
  guard?: Record<string, unknown>;
};
type Option = {
  Alias: string;
  Model: string;
  InputCost: number;
  OutputCost: number;
};

export const errorEvent = (bo: BO) =>
  bo.eventDefinitions?.find((x: BO) => x.$type === "bpmn:ErrorEventDefinition");
const loop = (bo: BO) =>
  bo.loopCharacteristics?.$type === "bpmn:MultiInstanceLoopCharacteristics"
    ? bo.loopCharacteristics
    : undefined;
const inner = (bo: BO | undefined, name: string) =>
  bo?.extensionElements?.values?.find((v: BO) => v.$type === "zeebe:" + name);
export const aiOf = (bo: BO) => property(bo, "ai") as unknown as AI;
export const usesAI = (bo: BO) => !!aiOf(bo).prompt;

/** Fields for errors, repeated work, called processes and AI tasks. */
export function Advanced({ bo, ai }: { bo: BO; ai: boolean }) {
  const { api } = useContext(Session);
  const [models, setModels] = useState<Option[]>([]);
  const [more, setMore] = useState(false);
  useEffect(() => {
    if (!ai) return;
    let live = true;
    // Without a server or the right role the alias is typed by hand.
    api<Option[]>("/models")
      .then((v) => live && setModels(v))
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [ai, api]);
  const error = errorEvent(bo);
  const each = loop(bo);
  const items = inner(each, "LoopCharacteristics");
  const config = aiOf(bo);
  const guard = (config.guard || {}) as Record<string, string | string[]>;
  const list = (v?: string | string[]) => [v || []].flat().join("\n");
  const choice = (name: string, label: string, options: string[]) => (
    <label>
      {label}
      <select
        name={"guard." + name}
        defaultValue={String(guard[name] || options[0])}
      >
        {options.map((o) => (
          <option key={o}>{o}</option>
        ))}
      </select>
    </label>
  );
  return (
    <>
      {error && (
        <>
          <label>
            Error code
            <input
              name="errorCode"
              required={bo.$type === "bpmn:EndEvent"}
              placeholder={
                bo.$type === "bpmn:EndEvent" ? "NO_STOCK" : "Empty for any"
              }
              defaultValue={error.errorRef?.errorCode || ""}
            />
          </label>
          <small className="exprNote">
            {bo.$type === "bpmn:EndEvent"
              ? "Thrown to the nearest error event around this end, or to the calling process."
              : "Catches a worker's or subprocess's error. Declare the payload types errorCode and errorMessage (string) to keep them."}
          </small>
        </>
      )}
      {bo.$type === "bpmn:CallActivity" && (
        <>
          <label>
            Called process
            <input
              name="calledProcess"
              required
              placeholder="CreditCheck"
              defaultValue={
                inner(bo, "CalledElement")?.processId || bo.calledElement || ""
              }
            />
          </label>
          <small className="exprNote">
            Starts the version released to production, or the newest. Without
            inputs it gets the variables it declares. Result types and outputs
            name what comes back.
          </small>
        </>
      )}
      {each && (
        <>
          <label>
            {each.isSequential ? "One by one for" : "At once for"} each item of
            <input
              name="each.in"
              required
              placeholder="= reviewers"
              defaultValue={items?.inputCollection || ""}
            />
          </label>
          <label>
            Item variable
            <input
              name="each.as"
              placeholder="reviewer"
              defaultValue={items?.inputElement || ""}
            />
          </label>
          <label>
            Collect into
            <input
              name="each.into"
              placeholder="decisions (an array)"
              defaultValue={items?.outputCollection || ""}
            />
          </label>
          <label>
            Collected value
            <input
              name="each.from"
              placeholder="= approved"
              defaultValue={items?.outputElement || ""}
            />
          </label>
          <label>
            Finish early when
            <input
              name="each.until"
              placeholder="= numberOfCompletedInstances >= 2"
              defaultValue={each.completionCondition?.body || ""}
            />
          </label>
          <small className="exprNote">
            Results and form fields belong to each run. Only the collection is
            written to the process, in item order.
            {bo.$type === "bpmn:SubProcess" &&
              " Each item runs the steps inside with variables of its own; declare the item variable in the process."}
          </small>
        </>
      )}
      {ai && (
        <>
          <label>
            Model
            <input
              name="ai.model"
              list="orvex-models"
              placeholder="Default model"
              defaultValue={config.model || ""}
            />
          </label>
          <datalist id="orvex-models">
            {models.map((m) => (
              <option key={m.Alias} value={m.Alias}>
                {m.Model}
              </option>
            ))}
          </datalist>
          <label>
            Instructions
            <textarea
              name="ai.system"
              rows={3}
              defaultValue={config.system || ""}
            />
          </label>
          <label>
            Prompt
            <textarea
              name="ai.prompt"
              required
              rows={5}
              placeholder={"Classify this mail:\n{{mail}}"}
              defaultValue={config.prompt || ""}
            />
          </label>
          <small className="exprNote">
            {"{{name}}"} reads an input. The model must answer with the result
            types below; anything else is asked again, then thrown as
            AI_INVALID_OUTPUT.
          </small>
          <label>
            Limits per result (JSON)
            <textarea
              name="ai.fields"
              rows={3}
              placeholder='{"kind": {"enum": ["invoice", "other"]}}'
              defaultValue={
                config.fields ? JSON.stringify(config.fields, null, 2) : ""
              }
            />
          </label>
          {choice("pii", "Personal data in the input", [
            "off",
            "redact",
            "block",
            "review",
          ])}
          {choice("injection", "Instructions hidden in the input", [
            "off",
            "block",
            "review",
          ])}
          {choice("outputPii", "Personal data in the answer", [
            "off",
            "redact",
            "retry",
            "block",
            "review",
          ])}
          <button
            type="button"
            className="link"
            onClick={() => setMore((v) => !v)}
          >
            {more ? "Fewer settings" : "More settings"}
          </button>
          <div style={{ display: more ? "block" : "none" }}>
            <label>
              Temperature
              <input
                name="ai.temperature"
                type="number"
                min="0"
                max="2"
                step="0.1"
                defaultValue={config.temperature ?? ""}
              />
            </label>
            <label>
              Answer limit (tokens)
              <input
                name="ai.maxTokens"
                type="number"
                min="1"
                defaultValue={config.maxTokens ?? ""}
              />
            </label>
            <label>
              Times to ask again
              <input
                name="ai.repairs"
                type="number"
                min="0"
                max="5"
                defaultValue={config.repairs ?? 1}
              />
            </label>
            <label>
              Forbidden patterns, one per line
              <textarea
                name="guard.deny"
                rows={2}
                defaultValue={list(guard.deny)}
              />
            </label>
            {choice("onDeny", "When a pattern matches", [
              "block",
              "retry",
              "review",
            ])}
            <label>
              Reviewers (groups, one per line)
              <textarea
                name="guard.reviewGroups"
                rows={2}
                defaultValue={list(guard.reviewGroups)}
              />
            </label>
            <label>
              <input
                type="checkbox"
                name="guard.hook"
                defaultChecked={!!guard.hook}
              />{" "}
              Also ask the guardrail service
            </label>
          </div>
        </>
      )}
    </>
  );
}

const text = (data: FormData, key: string) =>
  String(data.get(key) || "").trim();
const lines = (data: FormData, key: string) =>
  text(data, key)
    .split("\n")
    .map((x) => x.trim())
    .filter(Boolean);

/** The orvex.ai property of the form. What it has no field for is kept. */
export function readAI(data: FormData, bo: BO): string {
  const old = aiOf(bo);
  const out: AI = { ...old, prompt: String(data.get("ai.prompt")) };
  const put = (key: keyof AI, value: unknown) => {
    if (value === undefined || value === "") delete out[key];
    else (out as Record<string, unknown>)[key] = value;
  };
  put("model", text(data, "ai.model"));
  put("system", text(data, "ai.system"));
  const fields = text(data, "ai.fields");
  if (fields) {
    let parsed: unknown;
    try {
      parsed = JSON.parse(fields);
    } catch {
      throw Error("Limits per result must be a JSON object.");
    }
    put("fields", parsed);
  } else put("fields", undefined);
  for (const key of ["temperature", "maxTokens"] as const) {
    const v = text(data, "ai." + key);
    put(key, v ? Number(v) : undefined);
  }
  const repairs = text(data, "ai.repairs");
  put("repairs", !repairs || repairs === "1" ? undefined : Number(repairs));
  const guard: Record<string, unknown> = { ...old.guard };
  for (const key of ["pii", "injection", "outputPii"]) {
    const v = text(data, "guard." + key);
    if (v && v !== "off") guard[key] = v;
    else delete guard[key];
  }
  const deny = lines(data, "guard.deny");
  delete guard.onDeny;
  if (deny.length) {
    guard.deny = deny;
    if (text(data, "guard.onDeny") !== "block")
      guard.onDeny = text(data, "guard.onDeny");
  } else delete guard.deny;
  const groups = lines(data, "guard.reviewGroups");
  if (groups.length) guard.reviewGroups = groups;
  else delete guard.reviewGroups;
  if (data.get("guard.hook")) guard.hook = true;
  else delete guard.hook;
  put("guard", Object.keys(guard).length ? guard : undefined);
  return JSON.stringify(out);
}

/** Sets or removes the orvex.ai property of an extension element. */
export function writeAI(ext: BO, value: string | undefined, moddle: Factory) {
  let group = ext.values.find((v: BO) => v.$type === "zeebe:Properties");
  if (!group && value) {
    group = moddle.create("zeebe:Properties", { properties: [] });
    group.$parent = ext;
    ext.values.push(group);
  }
  if (!group) return;
  group.properties = group.properties.filter((p: BO) => p.name !== "orvex.ai");
  if (value) {
    const p = moddle.create("zeebe:Property", { name: "orvex.ai", value });
    p.$parent = group;
    group.properties.push(p);
  }
  if (!group.properties.length)
    ext.values = ext.values.filter((v: BO) => v !== group);
}

/** Applies errors and repetition to the element and its properties. */
export function applyAdvanced(
  data: FormData,
  node: Element,
  model: Modeler,
  props: Record<string, unknown>,
) {
  const bo = node.businessObject;
  const moddle = model.get<Factory>("moddle");
  const modeling = model.get<Modeling>("modeling");
  const error = errorEvent(bo);
  if (error && data.has("errorCode")) {
    const code = text(data, "errorCode");
    let ref: BO | undefined;
    if (code) {
      // Errors live in definitions, one per code.
      const definitions = model.getDefinitions();
      const roots = definitions.rootElements as BO[];
      ref = roots.find((r) => r.$type === "bpmn:Error" && r.errorCode === code);
      if (!ref) {
        let id = "Error_" + code.replace(/[^\p{L}\p{N}_.-]/gu, "_");
        while (roots.some((r) => r.id === id)) id += "_";
        ref = moddle.create("bpmn:Error", { id, name: code, errorCode: code });
        ref!.$parent = definitions;
        roots.push(ref!);
      }
    }
    modeling.updateModdleProperties(node, error, { errorRef: ref });
  }
  const each = loop(bo);
  if (each && data.has("each.in")) {
    const formula = (key: string) => {
      const v = text(data, key);
      return !v || v.startsWith("=") ? v || undefined : "= " + v;
    };
    const into = text(data, "each.into") || undefined;
    const from = formula("each.from");
    if (!into !== !from)
      throw Error("Collect into and Collected value go together");
    const items = moddle.create("zeebe:LoopCharacteristics", {
      inputCollection: formula("each.in"),
      inputElement: text(data, "each.as") || undefined,
      outputCollection: into,
      outputElement: from,
    });
    const ext = moddle.create("bpmn:ExtensionElements", { values: [items] });
    items.$parent = ext;
    const next = moddle.create("bpmn:MultiInstanceLoopCharacteristics", {
      isSequential: each.isSequential,
      extensionElements: ext,
    });
    ext.$parent = next;
    const until = text(data, "each.until");
    if (until) {
      next.completionCondition = moddle.create("bpmn:FormalExpression", {
        body: until,
        language: until.startsWith("=") ? "feel" : "cel",
      });
      next.completionCondition.$parent = next;
    }
    next.$parent = bo;
    props.loopCharacteristics = next;
  }
}
