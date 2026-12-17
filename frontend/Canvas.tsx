import { Mapping, useBinding, writeBinding } from "./Mapping";
import { useEffect, useRef, useState } from "react";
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
  xml: string;
  attach: (ref: Connection | null) => void;
  onChange: () => void;
  onError: (s: string) => void;
  test: (source: string, lang: string) => void;
  active?: string;
};
// Reserve room for the bpmn-js palette and top-right controls.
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
  attach,
  onChange,
  onError,
  test,
  active,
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
        ({ newSelection }: { newSelection: Element[] }) =>
          select(newSelection[0] || (canvas.getRootElement() as Element)),
      );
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
  const canvas = model?.get<Canvas>("canvas");
  const commands = model?.get<CommandStack>("commandStack");
  return (
    <div className="editorGrid">
      <div className="drawing">
        <div className="drawingHost" ref={host} />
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
          test={test}
          error={onError}
        />
      )}
    </div>
  );
}

function Properties({
  model,
  node,
  test,
  error,
  types,
  variables,
  simulated,
}: {
  model: Modeler;
  node: Element;
  test: Props["test"];
  error: Props["onError"];
  types: string;
  variables: string;
  simulated?: Record<string, unknown>;
}) {
  const bo = node.businessObject;
  const binding = useBinding(bo);
  const bindable = [
    "bpmn:Process",
    "bpmn:UserTask",
    "bpmn:ServiceTask",
  ].includes(bo.$type);
  const worker = bo.extensionElements?.values?.find(
    (v: { $type: string }) => v.$type === "zeebe:TaskDefinition",
  );
  const timer = bo.eventDefinitions?.find(
    (x: { $type: string }) => x.$type === "bpmn:TimerEventDefinition",
  );
  const [expr, setExpr] = useState<string>(bo.conditionExpression?.body || "");
  const [lang, setLang] = useState<string>(
    bo.conditionExpression?.language ||
      model.getDefinitions().expressionLanguage ||
      (bo.conditionExpression?.body?.trim().startsWith("=") ? "feel" : "cel"),
  );
  const flow =
    bo.$type === "bpmn:SequenceFlow" &&
    bo.sourceRef?.$type === "bpmn:ExclusiveGateway";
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
      const w = data.has("worker")
        ? moddle.create("zeebe:TaskDefinition", {
            type: data.get("worker"),
            retries: data.get("retries") || undefined,
          })
        : undefined;
      props.extensionElements = writeBinding(bo, binding, moddle, w);
    }
    if (data.has("seconds")) {
      const timeDuration = moddle.create("bpmn:FormalExpression", {
        body: "PT" + data.get("seconds") + "S",
      });
      const def = moddle.create("bpmn:TimerEventDefinition", {
        id: timer.id,
        timeDuration,
      });
      timeDuration.$parent = def;
      def.$parent = bo;
      props.eventDefinitions = [def];
    }
    if (flow) {
      const isDefault = data.has("default");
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
            Worker
            <input name="worker" required defaultValue={worker?.type || ""} />
          </label>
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
      {bindable && (
        <Mapping
          node={node}
          b={binding}
          types={types}
          variables={variables}
          simulated={simulated}
        />
      )}
      {timer && bo.$type === "bpmn:IntermediateCatchEvent" && (
        <label>
          Duration (seconds)
          <input
            type="number"
            min="1"
            max="2147483647"
            name="seconds"
            required
            defaultValue={
              timer.timeDuration?.body?.match(/^PT(\d+)S$/)?.[1] || ""
            }
          />
        </label>
      )}
      {flow && (
        <>
          <label>
            <input
              type="checkbox"
              name="default"
              defaultChecked={bo.sourceRef.default === bo}
            />{" "}
            Default flow
          </label>
          <label>
            Language
            <select value={lang} onChange={(e) => setLang(e.target.value)}>
              <option value="cel">CEL</option>
              <option value="feel">FEEL</option>
            </select>
          </label>
          <label>
            Condition
            <textarea value={expr} onChange={(e) => setExpr(e.target.value)} />
          </label>
          <button type="button" onClick={() => test(expr, lang)}>
            Test condition
          </button>
        </>
      )}
      <button className="cds--btn">Apply properties</button>
    </form>
  );
}
