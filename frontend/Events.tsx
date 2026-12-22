import { useState } from "react";
import type Modeler from "bpmn-js/lib/Modeler";
import type Modeling from "bpmn-js/lib/features/modeling/Modeling";
import type { Element } from "bpmn-js/lib/model/Types";

type BO = Element["businessObject"];
type Factory = { create: (name: string, props: Record<string, unknown>) => BO };
export type Timing = "after" | "until" | "schedule";

const definition = (bo: BO, name: string) =>
  bo.eventDefinitions?.find(
    (x: BO) => x.$type === "bpmn:" + name + "EventDefinition",
  );
export const signalOf = (bo: BO) => definition(bo, "Signal");
export const escalationOf = (bo: BO) => definition(bo, "Escalation");
export const compensationOf = (bo: BO) => definition(bo, "Compensate");
export const throws = (bo: BO) =>
  ["bpmn:EndEvent", "bpmn:IntermediateThrowEvent"].includes(bo.$type);

/** Reads what a timer says: a duration, a cycle, a date or a schedule. */
export function readTimer(def: BO | undefined, starts: boolean) {
  const cycle = (def?.timeCycle?.body || "").trim();
  const until = (def?.timeDate?.body || "").trim();
  if (starts)
    return { mode: "schedule" as Timing, value: cycle || until, repeat: "" };
  const m = /^R(\d*)\/(.+)$/.exec(cycle);
  return {
    mode: (until ? "until" : "after") as Timing,
    value: until || (m ? m[2] : cycle || def?.timeDuration?.body || "").trim(),
    repeat: m ? m[1] || "-1" : "",
  };
}

/** Writes the timer the form describes, as Camunda writes it. */
export function writeTimer(
  data: FormData,
  old: BO,
  mode: Timing,
  repeat: string,
  moddle: Factory,
) {
  let body = String(data.get("when") || "").trim();
  if (!body) throw Error("Enter when the timer fires");
  let field = mode === "until" ? "timeDate" : "timeDuration";
  if (mode === "schedule")
    field = /^\d{4}-\d\d-\d\d/.test(body) ? "timeDate" : "timeCycle";
  if (mode === "after") {
    // A plain number means seconds.
    if (/^\d+$/.test(body)) body = "PT" + body + "S";
    if (repeat) {
      if (body.startsWith("="))
        throw Error("A repeating timer needs a fixed duration such as PT1H");
      const times = String(data.get("times") || "").trim();
      if (repeat !== "-1" && !/^[1-9]\d*$/.test(times))
        throw Error("Enter how many times the timer fires");
      field = "timeCycle";
      body = "R" + (repeat === "-1" ? "" : times) + "/" + body;
    }
  }
  const expression = moddle.create("bpmn:FormalExpression", { body });
  const def = moddle.create("bpmn:TimerEventDefinition", {
    id: old.id,
    [field]: expression,
  });
  expression.$parent = def;
  return def;
}

const hints: Record<Timing, string> = {
  after: "PT30M, PT1H30M, P2D, a number of seconds, or = duration(wait)",
  until: "2026-12-31T17:00:00+07:00, or = dueDate",
  schedule: "0 8 * * 1-5, @daily, R/P1D, or 2026-12-31T08:00:00+07:00",
};

/** Fields of a timer. A schedule starts the process by itself. */
export function TimerFields({
  mode,
  setMode,
  value,
}: {
  mode: Timing;
  setMode: (m: Timing) => void;
  value: string;
}) {
  return (
    <>
      {mode !== "schedule" && (
        <label>
          Fires
          <select
            value={mode}
            onChange={(e) => setMode(e.target.value as Timing)}
          >
            <option value="after">After a duration</option>
            <option value="until">At a date and time</option>
          </select>
        </label>
      )}
      <label>
        {mode === "schedule"
          ? "Schedule"
          : mode === "until"
            ? "Date and time"
            : "Duration"}
        <input name="when" required defaultValue={value} />
        <small className="exprNote">{hints[mode]}</small>
      </label>
      {mode === "schedule" && (
        <small className="exprNote">
          Starts the version in production, or the newest while none is
          released. Cron times use the time zone of the engine.
        </small>
      )}
    </>
  );
}

/** Fields of signal, escalation, compensation and terminate events. */
export function EventFields({ bo, model }: { bo: BO; model: Modeler }) {
  const signal = signalOf(bo);
  const escalation = escalationOf(bo);
  const compensation = compensationOf(bo);
  const [undo, setUndo] = useState<string>(compensation?.activityRef?.id || "");
  if (signal)
    return (
      <>
        <label>
          Signal name
          <input
            name="signal"
            required
            placeholder="price-changed"
            defaultValue={signal.signalRef?.name || ""}
          />
        </label>
        <small className="exprNote">
          {throws(bo)
            ? "Reaches every instance waiting for this name. Only the inputs below are sent along."
            : "POST /signals or another process sends it. Declare the payload types to keep."}
        </small>
      </>
    );
  if (escalation)
    return (
      <>
        <label>
          Escalation code
          <input
            name="escalation"
            required={throws(bo)}
            placeholder={throws(bo) ? "OVER_LIMIT" : "Empty for any"}
            defaultValue={escalation.escalationRef?.escalationCode || ""}
          />
        </label>
        <small className="exprNote">
          {throws(bo)
            ? "Told to the subprocess around this event. Without an event that catches it, the flow goes on."
            : "Catches what is escalated inside the subprocess. Payload type escalationCode (string) holds the code."}
        </small>
      </>
    );
  if (compensation && throws(bo)) {
    const targets = model
      .get<{ getAll: () => Element[] }>("elementRegistry")
      .getAll()
      .filter(
        (e) =>
          !(e as unknown as { labelTarget?: unknown }).labelTarget &&
          (e.businessObject?.$type === "bpmn:SubProcess" ||
            (e.businessObject?.$type === "bpmn:BoundaryEvent" &&
              compensationOf(e.businessObject))),
      )
      .map((e) =>
        e.businessObject.$type === "bpmn:SubProcess"
          ? e.businessObject
          : e.businessObject.attachedToRef,
      );
    return (
      <>
        <label>
          Undo
          <select
            name="undo"
            value={undo}
            onChange={(e) => setUndo(e.target.value)}
          >
            <option value="">All completed activities of this scope</option>
            {[...new Map<string, BO>(targets.map((t) => [t.id, t]))].map(
              ([id, t]) => (
                <option key={id} value={id}>
                  {t.name || id}
                </option>
              ),
            )}
          </select>
        </label>
        <small className="exprNote">
          Runs the steps that undo them, the last completed first, then goes on.
        </small>
      </>
    );
  }
  if (compensation)
    return (
      <small className="exprNote">
        Connect this event to the task that undoes the activity. That task runs
        only when compensation is asked for.
      </small>
    );
  if (definition(bo, "Terminate"))
    return (
      <small className="exprNote">
        Ends everything still running in this process or subprocess.
      </small>
    );
  return null;
}

/** Applies the fields above to the event and the definitions it names. */
export function applyEvents(data: FormData, node: Element, model: Modeler) {
  const bo = node.businessObject;
  const moddle = model.get<Factory>("moddle");
  const modeling = model.get<Modeling>("modeling");
  // Signals and escalations live in definitions, one per name.
  const named = (type: string, key: string, value: string) => {
    if (!value) return undefined;
    const definitions = model.getDefinitions();
    const roots = definitions.rootElements as BO[];
    let ref = roots.find((r) => r.$type === "bpmn:" + type && r[key] === value);
    if (!ref) {
      let id = type + "_" + value.replace(/[^\p{L}\p{N}_.-]/gu, "_");
      while (roots.some((r) => r.id === id)) id += "_";
      ref = moddle.create("bpmn:" + type, { id, name: value, [key]: value });
      ref!.$parent = definitions;
      roots.push(ref!);
    }
    return ref;
  };
  if (data.has("signal")) {
    const name = String(data.get("signal")).trim();
    if (!name) throw Error("Enter a signal name");
    modeling.updateModdleProperties(node, signalOf(bo), {
      signalRef: named("Signal", "name", name),
    });
  }
  if (data.has("escalation"))
    modeling.updateModdleProperties(node, escalationOf(bo), {
      escalationRef: named(
        "Escalation",
        "escalationCode",
        String(data.get("escalation")).trim(),
      ),
    });
  if (data.has("undo")) {
    const id = String(data.get("undo"));
    modeling.updateModdleProperties(node, compensationOf(bo), {
      activityRef: id
        ? model.get<{ get: (id: string) => Element }>("elementRegistry").get(id)
            .businessObject
        : undefined,
    });
  }
}
