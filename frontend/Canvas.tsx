import { Mapping, property, useBinding, writeBinding } from "./Mapping";
import {
  Advanced,
  applyAdvanced,
  errorEvent,
  readAI,
  usesAI,
  writeAI,
} from "./Advanced";
import { useEffect, useMemo, useRef, useState } from "react";
import { OrvexExpressionEditor, type Evaluate } from "./ExpressionEditor";
import type { Language, Scope, ScopeVar } from "./expression";
import Modeler from "bpmn-js/lib/Modeler";
import zeebe from "zeebe-bpmn-moddle/resources/zeebe.json";
import type Canvas from "diagram-js/lib/core/Canvas";
import type Modeling from "bpmn-js/lib/features/modeling/Modeling";
import type CommandStack from "diagram-js/lib/command/CommandStack";
import type { Element } from "bpmn-js/lib/model/Types";
import { withLayout } from "./convert";
import "bpmn-js/dist/assets/diagram-js.css";
import "bpmn-js/dist/assets/bpmn-js.css";
import "bpmn-js/dist/assets/bpmn-font/css/bpmn.css";
import { Add, Subtract, CenterSquare, Undo, Redo } from "@carbon/icons-react";

export type Connection = {
  model: Modeler;
  changed: boolean;
  warnings: string[];
};
type Props = {
  types: string;
  variables: string;
  simulated?: Record<string, unknown>;
  final?: Record<string, unknown>;
  xml: string;
  attach: (ref: Connection | null) => void;
  onChange: () => void;
  onError: (s: string) => void;
  scope: (step: string) => Promise<ScopeVar[]>;
  evaluate: Evaluate;
  onFocus?: (step?: string) => void;
  active?: string;
  coverage?: Record<string, string[]>;
  regression?: Record<string, string>;
};
// Variables are resolved where the token waits: before a task, or at the
// gateway that owns an outgoing condition.
export function focusOf(node?: Element) {
  const bo = node?.businessObject;
  if (!bo || bo.$type === "bpmn:Process") return undefined;
  if (bo.$type === "bpmn:SequenceFlow") return bo.sourceRef?.id as string;
  return bo.id as string;
}
// Reserve room for the bpmn-js palette and top-right controls.
// Read the seconds of an ISO 8601 duration such as PT1H30M or P1D, and the
// repetitions of a cycle such as R3/PT1H: "" for none, "-1" until done.
export function timerOf(def?: {
  timeDuration?: { body?: string };
  timeCycle?: { body?: string };
}) {
  let text = (def?.timeDuration?.body || def?.timeCycle?.body || "").trim();
  let repeat = "";
  const cycle = /^R(\d*)\/(P.+)$/.exec(text);
  if (def?.timeCycle && cycle) {
    repeat = cycle[1] || "-1";
    text = cycle[2];
  }
  const m =
    /^P(?:(\d+)W)?(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$/.exec(
      text,
    );
  const units = [604800, 86400, 3600, 60, 1];
  const seconds = m
    ? units.reduce((sum, u, i) => sum + Number(m[i + 1] || 0) * u, 0)
    : 0;
  return { seconds: seconds || "", repeat, text };
}

function fit(canvas: Canvas) {
  const { inner, outer } = canvas.viewbox();
  if (!outer.width || !outer.height) return;
  const left = Math.min(125, outer.width / 3);
  const scale = Math.min(
    1,
    (outer.width - left - 22) / Math.max(inner.width, 1),
    (outer.height - 100) / Math.max(inner.height, 1),
  );
  if (scale <= 0) return;
  canvas.viewbox({
    x: inner.x + inner.width / 2 - (outer.width + left) / 2 / scale,
    y: inner.y + inner.height / 2 - outer.height / 2 / scale,
    width: outer.width / scale,
    height: outer.height / scale,
  });
}
export function Editor({
  xml,
  types,
  variables,
  simulated,
  final,
  attach,
  onChange,
  onError,
  scope,
  evaluate,
  onFocus,
  active,
  coverage,
  regression,
}: Props) {
  const host = useRef<HTMLDivElement>(null);
  const [model, setModel] = useState<Modeler>();
  const [selected, select] = useState<Element>();
  const [rev, update] = useState(0);
  useEffect(() => {
    let live = true;
    const m = new Modeler({
      container: host.current!,
      moddleExtensions: { zeebe },
    });
    const canvas = m.get<Canvas>("canvas");
    async function init() {
      const source = await withLayout(xml);
      if (!live) return;
      const { warnings } = await m.importXML(source);
      if (!live) return;
      const connection = {
        model: m,
        changed: source !== xml,
        warnings: warnings.map((w) =>
          typeof w === "string"
            ? w
            : (w as { message?: string }).message || String(w),
        ),
      };
      attach(connection);
      if (connection.warnings.length) onError(connection.warnings.join(" "));
      setModel(m);
      fit(canvas);
      select(canvas.getRootElement() as Element);
      m.on(
        "selection.changed",
        ({ newSelection }: { newSelection: Element[] }) => {
          select(newSelection[0] || (canvas.getRootElement() as Element));
          onFocus?.(focusOf(newSelection[0]));
        },
      );
      // Subprocess planes open framed on their content the first time.
      const seen = new Set<string>();
      m.on("root.set", ({ element }: { element: Element }) => {
        if (seen.has(element.id)) return;
        seen.add(element.id);
        setTimeout(() => fit(canvas));
      });
      m.on("commandStack.changed", () => {
        connection.changed = true;
        onChange();
        update((v) => v + 1);
      });
    }
    init().catch((err) => {
      if (live) onError(String(err));
    });
    return () => {
      live = false;
      attach(null);
      m.destroy();
    };
  }, []);
  useEffect(() => {
    if (!model || !active) return;
    const canvas = model.get<Canvas>("canvas");
    if (
      !model
        .get<{ get: (id: string) => unknown }>("elementRegistry")
        .get(active)
    )
      return;
    canvas.addMarker(active, "running");
    return () => {
      if (host.current) canvas.removeMarker(active, "running");
    };
  }, [active, model]);
  useEffect(() => {
    if (!coverage || !model) return;
    const registry = model.get<{ get: (key: string) => unknown }>(
      "elementRegistry",
    );
    const canvas = model.get<Canvas>("canvas");
    const markers = Object.entries(coverage)
      .filter(([id]) => registry.get(id))
      .map(
        ([id, cases]) =>
          [
            id,
            regression
              ? regression[id] || "verify-neutral"
              : cases.length
                ? "verify-hit"
                : "verify-miss",
          ] as const,
      );
    markers.forEach(([id, kind]) => canvas.addMarker(id, kind));
    return () => {
      if (host.current)
        markers.forEach(([id, kind]) => {
          if (registry.get(id)) canvas.removeMarker(id, kind);
        });
    };
  }, [model, coverage, regression]);
  const hits = selected && coverage?.[selected.id];
  const canvas = model?.get<Canvas>("canvas");
  const commands = model?.get<CommandStack>("commandStack");
  return (
    <div className="editorGrid">
      <div className="drawing">
        <div className="drawingHost" ref={host} />
        {coverage && (
          <div className="verify-key" aria-live="polite">
            {selected && Array.isArray(hits) ? (
              <>
                <b>{selected.id}</b> ·{" "}
                {hits.length ? hits.join(", ") : "No case reached this element"}
              </>
            ) : regression ? (
              "Regression · select an element to see cases"
            ) : (
              <>
                <b>Covered</b> · <strong>Uncovered</strong> · Select a node or
                flow to see cases
              </>
            )}
          </div>
        )}
        <div className="zoom">
          <button title="Undo" onClick={() => commands?.undo()}>
            <Undo />
          </button>
          <button title="Redo" onClick={() => commands?.redo()}>
            <Redo />
          </button>
          <button
            title="Zoom in"
            onClick={() => canvas?.zoom(canvas.zoom() * 1.2)}
          >
            <Add />
          </button>
          <button
            title="Zoom out"
            onClick={() => canvas?.zoom(canvas.zoom() / 1.2)}
          >
            <Subtract />
          </button>
          <button title="Fit" onClick={() => canvas && fit(canvas)}>
            <CenterSquare />
          </button>
        </div>
      </div>
      {selected && model && (
        <Properties
          key={selected.id + ":" + rev}
          model={model}
          node={selected}
          types={types}
          variables={variables}
          simulated={simulated}
          final={final}
          scope={scope}
          evaluate={evaluate}
          error={onError}
        />
      )}
    </div>
  );
}

function json(raw: string) {
  try {
    const v = JSON.parse(raw);
    return v && typeof v === "object" && !Array.isArray(v) ? v : {};
  } catch {
    return {};
  }
}
function Properties({
  model,
  node,
  scope,
  evaluate,
  error,
  types,
  variables,
  simulated,
  final,
}: {
  model: Modeler;
  node: Element;
  scope: Props["scope"];
  evaluate: Evaluate;
  error: Props["onError"];
  types: string;
  variables: string;
  simulated?: Record<string, unknown>;
  final?: Record<string, unknown>;
}) {
  const bo = node.businessObject;
  const binding = useBinding(bo);
  const message = bo.eventDefinitions?.find(
    (x: { $type: string }) => x.$type === "bpmn:MessageEventDefinition",
  );
  // Event subprocesses start with a timer or message event of their scope.
  const triggered =
    bo.$type === "bpmn:StartEvent" && !!bo.$parent?.triggeredByEvent;
  const catcher =
    !!message &&
    (["bpmn:IntermediateCatchEvent", "bpmn:BoundaryEvent"].includes(bo.$type) ||
      triggered);
  const called = bo.extensionElements?.values?.find(
    (v: { $type: string }) => v.$type === "zeebe:CalledDecision",
  );
  const [dmn, setDmn] = useState<boolean>(!!called);
  const subscription = message?.messageRef?.extensionElements?.values?.find(
    (v: { $type: string }) => v.$type === "zeebe:Subscription",
  );
  const [correlation, correlate] = useState<string>(
    subscription?.correlationKey || "",
  );
  const [ai, setAI] = useState(() => usesAI(bo));
  const bindable =
    catcher ||
    (!!errorEvent(bo) && bo.$type !== "bpmn:EndEvent") ||
    [
      "bpmn:Process",
      "bpmn:UserTask",
      "bpmn:ServiceTask",
      "bpmn:CallActivity",
      "bpmn:BusinessRuleTask",
    ].includes(bo.$type);
  const worker = bo.extensionElements?.values?.find(
    (v: { $type: string }) => v.$type === "zeebe:TaskDefinition",
  );
  const timer = bo.eventDefinitions?.find(
    (x: { $type: string }) => x.$type === "bpmn:TimerEventDefinition",
  );
  const schedule = timerOf(timer);
  const [repeat, setRepeat] = useState(schedule.repeat);
  const [expr, setExpr] = useState<string>(bo.conditionExpression?.body || "");
  const [lang, setLang] = useState<Language>(() => {
    const l = String(
      bo.conditionExpression?.language ||
        model.getDefinitions().expressionLanguage ||
        (bo.conditionExpression?.body?.trim().startsWith("=") ? "feel" : "cel"),
    ).toLowerCase();
    return l === "feel" ? "feel" : "cel";
  });
  const flow =
    bo.$type === "bpmn:SequenceFlow" &&
    ["bpmn:ExclusiveGateway", "bpmn:InclusiveGateway"].includes(
      bo.sourceRef?.$type,
    );
  const [isDefault, setDefault] = useState(
    () => flow && bo.sourceRef.default === bo,
  );
  const at = focusOf(node);
  const [resolved, setResolved] = useState<ScopeVar[]>();
  const [scopeError, setScopeError] = useState("");
  // Follow edits elsewhere in the diagram, undo and redo, and type changes.
  const [edits, setEdits] = useState(0);
  useEffect(() => {
    const bus = model.get<{
      on: (e: string, fn: () => void) => void;
      off: (e: string, fn: () => void) => void;
    }>("eventBus");
    const bump = () => setEdits((n) => n + 1);
    bus.on("commandStack.changed", bump);
    return () => bus.off("commandStack.changed", bump);
  }, [model]);
  useEffect(() => {
    if (!at || !(flow || bindable)) return;
    let live = true;
    const timer = setTimeout(() => {
      scope(at)
        .then((v) => {
          if (!live) return;
          setResolved(v);
          setScopeError("");
        })
        .catch((e) => live && setScopeError(String(e)));
    }, 300);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [at, edits, types]);
  const context = useMemo((): Scope => {
    const registry = model.get<{ getAll: () => Element[] }>("elementRegistry");
    const labels: Record<string, string> = {};
    for (const e of registry.getAll())
      if (e.businessObject?.name) labels[e.id] = e.businessObject.name;
    // Without a resolvable graph, fall back to declarations only.
    const declared = {
      ...property(
        model
          .getDefinitions()
          .rootElements?.find(
            (r: { $type: string }) => r.$type === "bpmn:Process",
          ) || {},
        "variables",
      ),
      ...json(types),
    };
    const vars =
      resolved ||
      Object.entries(declared).map(([Path, Type]) => ({
        Path,
        Type: String(Type),
        Status: "available",
        Sources: ["Process"],
      }));
    return { vars, labels, sample: json(variables), simulated: final };
  }, [resolved, types, variables, final]);
  function apply(form: HTMLFormElement) {
    const data = new FormData(form);
    const modeling = model.get<Modeling>("modeling");
    const moddle = model.get<{
      create: (name: string, props: Record<string, unknown>) => typeof bo;
    }>("moddle");
    const id = String(data.get("id")).trim();
    if (!/^[\p{L}_][\p{L}\p{N}_.-]*$/u.test(id)) throw Error("Invalid BPMN ID");
    if (
      id !== bo.id &&
      model.get<{ get: (key: string) => unknown }>("elementRegistry").get(id)
    )
      throw Error("ID already in use");
    const props: Record<string, unknown> = {
      id,
      name: data.get("name") || undefined,
    };
    if (bindable) {
      const w = data.has("retries")
        ? moddle.create("zeebe:TaskDefinition", {
            type: ai ? "orvex.ai" : data.get("worker"),
            retries: data.get("retries") || undefined,
          })
        : undefined;
      if (bo.$type === "bpmn:BusinessRuleTask" && dmn) {
        const decisionId = String(data.get("decisionId")).trim();
        const resultVariable = String(data.get("resultVariable")).trim();
        if (!decisionId || !resultVariable)
          throw Error("Decision ID and result variable are required");
        // A called decision brings its own rules and result types.
        const keep = (bo.extensionElements?.values || []).filter(
          (v: { $type: string }) =>
            ![
              "zeebe:CalledDecision",
              "zeebe:Properties",
              "zeebe:IoMapping",
            ].includes(v.$type),
        );
        const call = moddle.create("zeebe:CalledDecision", {
          decisionId,
          resultVariable,
        });
        const ext = moddle.create("bpmn:ExtensionElements", {
          values: [...keep, call],
        });
        for (const v of ext.values) v.$parent = ext;
        ext.$parent = bo;
        props.extensionElements = ext;
      } else {
        const ext = writeBinding(bo, binding, moddle, w);
        if (ext) {
          ext.values = ext.values.filter(
            (v: { $type: string }) =>
              !["zeebe:CalledDecision", "zeebe:CalledElement"].includes(
                v.$type,
              ),
          );
          writeAI(ext, ai ? readAI(data, bo) : undefined, moddle);
        }
        if (bo.$type === "bpmn:CallActivity") {
          const target = moddle.create("zeebe:CalledElement", {
            processId: String(data.get("calledProcess")).trim(),
            propagateAllChildVariables: false,
          });
          const own =
            ext || moddle.create("bpmn:ExtensionElements", { values: [] });
          own.$parent = bo;
          target.$parent = own;
          own.values.push(target);
          props.extensionElements = own;
          props.calledElement = undefined;
        } else props.extensionElements = ext?.values.length ? ext : undefined;
      }
    }
    if (catcher) {
      const name = String(data.get("message")).trim();
      if (!name || !correlation.trim())
        throw Error("Message name and correlation key are required");
      // Messages live in definitions; reuse the referenced one or add one.
      let ref = message.messageRef;
      if (!ref) {
        const definitions = model.getDefinitions();
        ref = moddle.create("bpmn:Message", { id: "Message_" + id });
        ref.$parent = definitions;
        definitions.rootElements.push(ref);
        modeling.updateModdleProperties(node, message, { messageRef: ref });
      }
      const sub = moddle.create("zeebe:Subscription", {
        correlationKey: correlation.trim(),
      });
      const ext = moddle.create("bpmn:ExtensionElements", { values: [sub] });
      sub.$parent = ext;
      ext.$parent = ref;
      modeling.updateModdleProperties(node, ref, {
        name,
        extensionElements: ext,
      });
    }
    if (data.has("seconds")) {
      // A repeating timer is a cycle, as Camunda writes it: R3/PT1H.
      const every = "PT" + data.get("seconds") + "S";
      const times = String(data.get("times") || "").trim();
      const cyclic = repeat !== "";
      if (cyclic && repeat !== "-1" && !/^[1-9]\d*$/.test(times))
        throw Error("Enter how many times the timer fires");
      const expression = moddle.create("bpmn:FormalExpression", {
        body: cyclic
          ? "R" + (repeat === "-1" ? "" : times) + "/" + every
          : every,
      });
      const def = moddle.create("bpmn:TimerEventDefinition", {
        id: timer.id,
        [cyclic ? "timeCycle" : "timeDuration"]: expression,
      });
      expression.$parent = def;
      def.$parent = bo;
      props.eventDefinitions = [def];
    }
    applyAdvanced(data, node, model, props);
    if (bo.$type === "bpmn:BoundaryEvent" && !errorEvent(bo))
      props.cancelActivity = data.get("interrupting") === "on";
    if (triggered && !errorEvent(bo))
      props.isInterrupting = data.get("interrupting") === "on";
    if (flow) {
      if (!isDefault && expr.trim()) {
        const condition = moddle.create("bpmn:FormalExpression", {
          body: expr,
          language: lang,
        });
        condition.$parent = bo;
        props.conditionExpression = condition;
      } else props.conditionExpression = undefined;
      if (isDefault || bo.sourceRef.default === bo)
        modeling.updateProperties(node.source!, {
          default: isDefault ? bo : undefined,
        });
    }
    modeling.updateProperties(node, props);
  }
  return (
    <form
      className="properties"
      onChange={(e) => (e.currentTarget.dataset.pending = "true")}
      onSubmit={(e) => {
        e.preventDefault();
        try {
          apply(e.currentTarget);
        } catch (err) {
          error(String(err));
        }
      }}
    >
      <h3>Properties</h3>
      <small>{bo.$type}</small>
      <label>
        ID
        <input name="id" required defaultValue={bo.id} />
      </label>
      <label>
        Name
        <input name="name" defaultValue={bo.name || ""} />
      </label>
      {bo.$type === "bpmn:ServiceTask" && (
        <>
          <label>
            Done by
            <select
              value={ai ? "ai" : "worker"}
              onChange={(e) => setAI(e.target.value === "ai")}
            >
              <option value="worker">Worker</option>
              <option value="ai">AI model</option>
            </select>
          </label>
          {!ai && (
            <label>
              Worker
              <input
                name="worker"
                required
                defaultValue={
                  worker?.type === "orvex.ai" ? "" : worker?.type || ""
                }
              />
            </label>
          )}
          <label>
            Retries
            <input
              type="number"
              min="0"
              name="retries"
              defaultValue={worker?.retries ?? 3}
            />
          </label>
        </>
      )}
      <Advanced bo={bo} ai={ai} />
      {bo.$type === "bpmn:BusinessRuleTask" && (
        <>
          <label>
            Decision source
            <select
              value={dmn ? "dmn" : "rules"}
              onChange={(e) => setDmn(e.target.value === "dmn")}
            >
              <option value="rules">Rules in this diagram</option>
              <option value="dmn">DMN decision</option>
            </select>
          </label>
          {dmn && (
            <>
              <label>
                Decision ID
                <input
                  name="decisionId"
                  required
                  placeholder="tier"
                  defaultValue={called?.decisionId || ""}
                />
              </label>
              <label>
                Result variable
                <input
                  name="resultVariable"
                  required
                  placeholder="offer"
                  defaultValue={called?.resultVariable || ""}
                />
              </label>
              <small className="exprNote">
                Open the .dmn file that defines this decision; it is deployed
                with the diagram. One output is written to the result variable,
                several to its fields. Hit policies UNIQUE and FIRST.
              </small>
            </>
          )}
        </>
      )}
      {bindable && !(bo.$type === "bpmn:BusinessRuleTask" && dmn) && (
        <Mapping
          node={node}
          b={binding}
          variables={variables}
          simulated={simulated}
          scope={context}
        />
      )}
      {catcher && (
        <>
          <label>
            Message name
            <input
              name="message"
              required
              placeholder="payment-received"
              defaultValue={message.messageRef?.name || ""}
            />
          </label>
          <label>
            Correlation key
            <OrvexExpressionEditor
              label="Correlation key"
              mode="path"
              placeholder="= orderId"
              scope={context}
              value={correlation}
              onChange={correlate}
            />
          </label>
          <small className="exprNote">
            POST /messages with this name and the key&apos;s value resumes the
            instance. Declare Result types for the payload.
          </small>
        </>
      )}
      {timer &&
        (["bpmn:IntermediateCatchEvent", "bpmn:BoundaryEvent"].includes(
          bo.$type,
        ) ||
          triggered) && (
          <label>
            Duration (seconds)
            <input
              type="number"
              min="1"
              max="2147483647"
              name="seconds"
              required
              defaultValue={schedule.seconds}
            />
            {schedule.text && !/^PT\d+S$/.test(schedule.text) && (
              <small className="exprNote">
                {schedule.seconds
                  ? schedule.text + " in the source"
                  : "Unsupported: " + schedule.text}
              </small>
            )}
          </label>
        )}
      {timer && (bo.$type === "bpmn:BoundaryEvent" || triggered) && (
        <>
          <label>
            Repeat
            <select
              value={repeat === "" ? "" : repeat === "-1" ? "-1" : "n"}
              onChange={(e) =>
                setRepeat(
                  e.target.value === "n"
                    ? schedule.repeat || "2"
                    : e.target.value,
                )
              }
            >
              <option value="">Fire once</option>
              <option value="n">Fire a number of times</option>
              <option value="-1">Until the task or scope ends</option>
            </select>
          </label>
          {repeat !== "" && repeat !== "-1" && (
            <label>
              Times
              <input type="number" min="2" name="times" defaultValue={repeat} />
            </label>
          )}
          {repeat !== "" && (
            <small className="exprNote">
              Repeats only when not interrupting: each firing runs the event
              path again.
            </small>
          )}
        </>
      )}
      {(timer || message) &&
        (bo.$type === "bpmn:BoundaryEvent" || triggered) && (
          <>
            <label>
              <input
                type="checkbox"
                name="interrupting"
                defaultChecked={
                  triggered
                    ? bo.isInterrupting !== false
                    : bo.cancelActivity !== false
                }
              />{" "}
              Interrupting
            </label>
            <small className="exprNote">
              Interrupting cancels the{" "}
              {bo.$type === "bpmn:BoundaryEvent"
                ? "task or subprocess"
                : "scope"}{" "}
              and takes the event path. Otherwise the work keeps running and the
              event path runs beside it, again for every message or timer cycle;
              that path must end on its own and cannot write variables.
            </small>
          </>
        )}
      {flow && (
        <>
          <label>
            <input
              type="checkbox"
              checked={isDefault}
              onChange={(e) => setDefault(e.target.checked)}
            />{" "}
            Default flow
          </label>
          <OrvexExpressionEditor
            label="Condition"
            mode="condition"
            value={expr}
            onChange={setExpr}
            language={lang}
            onLanguage={(l) => {
              setLang(l);
              document
                .querySelector(".properties")
                ?.setAttribute("data-pending", "true");
            }}
            scope={context}
            evaluate={evaluate}
            disabled={isDefault}
            placeholder="amount > 10000000 · Ctrl+Space"
            note={
              isDefault ? (
                <small className="exprNote">
                  The default flow runs when no other condition matches. Its
                  condition is ignored on Apply.
                </small>
              ) : (
                scopeError && (
                  <small className="exprNote">
                    Showing declared variables only · {scopeError}
                  </small>
                )
              )
            }
          />
        </>
      )}
      <button className="cds--btn">Apply properties</button>
    </form>
  );
}
