import { layoutProcess } from "bpmn-auto-layout";
import YAML from "yaml";

export type Format = ".bpmn" | ".yaml" | ".json";
export type Draft = {
  Source: string;
  Format: Format;
  Types?: Record<string, string>;
  Decisions?: string[];
};
type Fields = Record<string, string>;
type Step = {
  inputs?: Fields;
  outputs?: Fields;
  form?: Fields;
  results?: Fields;
  assignee?: string;
  candidateGroups?: string[];
  candidateUsers?: string[];
  message?: string;
  correlation?: string;
  timeout?: { seconds: number; next: string; interrupting?: boolean };
  interrupting?: boolean;
  attachedTo?: string;
  type: string;
  name?: string;
  worker?: string;
  retries?: number;
  seconds?: number;
  next?: string | string[];
  routes?: { next: string; when?: string }[];
  rules?: { when?: string; then: Record<string, unknown> }[];
  actions?: unknown[];
  budget?: Record<string, number>;
  process?: string;
  error?: string;
  catch?: {
    error?: string;
    next: string;
    outputs?: Fields;
    results?: Fields;
  }[];
  forEach?: {
    in?: string;
    count?: string | number;
    as?: string;
    sequential?: boolean;
    until?: string;
    collect?: { into: string; from: string };
  };
  ai?: Record<string, unknown>;
  caught?: string;
};
export type Native = {
  metadata: { id: string };
  spec: {
    variables?: Fields;
    steps: Record<string, Step>;
    expressionLanguage?: string;
  };
};
const kinds: Record<string, string> = {
  start: "startEvent",
  end: "endEvent",
  job: "serviceTask",
  human: "userTask",
  task: "task",
  parallel: "parallelGateway",
  choice: "exclusiveGateway",
  inclusive: "inclusiveGateway",
  call: "callActivity",
  catch: "boundaryEvent",
  event: "eventBasedGateway",
  decision: "businessRuleTask",
  timer: "intermediateCatchEvent",
  message: "intermediateCatchEvent",
  boundary: "boundaryEvent",
};
const esc = (s: string) =>
  s
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll('"', "&quot;")
    .replaceAll("\n", "&#10;")
    .replaceAll("\r", "&#13;")
    .replaceAll("\t", "&#9;");

export function encodeNative(model: Native, format: Format) {
  if (format === ".yaml") return YAML.stringify(model);
  if (format === ".json") return JSON.stringify(model, null, 2);
  // A timeout becomes a boundary timer named <step>.timeout.
  // A catch becomes an error boundary event named <step>.catch.<code>.
  const steps = Object.entries(model.spec.steps).flatMap(
    ([id, s]): [string, Step][] => {
      const all: [string, Step][] = [[id, s]];
      if (s.timeout)
        all.push([
          id + ".timeout",
          {
            type: "boundary",
            seconds: s.timeout.seconds,
            next: s.timeout.next,
            attachedTo: id,
            interrupting: s.timeout.interrupting,
          },
        ]);
      for (const c of s.catch || []) {
        const results: Fields = { ...c.results };
        for (const source of Object.values(c.outputs || {}))
          if (source === "errorCode" || source === "errorMessage")
            results[source] = "string";
        all.push([
          id + ".catch" + (c.error ? "." + c.error : ""),
          {
            type: "catch",
            caught: c.error || "",
            next: c.next,
            attachedTo: id,
            outputs: c.outputs,
            results: Object.keys(results).length ? results : undefined,
          },
        ]);
      }
      return all;
    },
  );
  const codes = [
    ...new Set(steps.map(([, s]) => s.error || s.caught || "").filter(Boolean)),
  ];
  const errorID = (code: string) => "Error_" + (codes.indexOf(code) + 1);
  const taken = new Set([model.metadata.id, ...steps.map(([id]) => id)]);
  if (
    taken.size !== steps.length + 1 ||
    [...taken].some((id) => !/^[\p{L}_][\p{L}\p{N}_.-]*$/u.test(id))
  )
    throw Error(
      "Visual editing requires distinct XML-safe process and step IDs.",
    );
  const incoming = new Map(steps.map(([id]) => [id, ""]));
  const outgoing = new Map(incoming);
  const defaults = new Map<string, string>();
  let seq = 0,
    flows = "";
  for (const [id, step] of steps) {
    const targets = step.next
      ? [step.next].flat().map((next) => ({ next, when: undefined }))
      : step.routes || [];
    for (const flow of targets) {
      let key = "";
      do {
        key = "Flow_" + ++seq;
      } while (taken.has(key));
      incoming.set(
        flow.next,
        incoming.get(flow.next) + "<incoming>" + key + "</incoming>",
      );
      outgoing.set(id, outgoing.get(id) + "<outgoing>" + key + "</outgoing>");
      if (step.routes && !flow.when) defaults.set(id, key);
      const when = flow.when
        ? '<conditionExpression xsi:type="tFormalExpression" language="' +
          esc(model.spec.expressionLanguage || "cel") +
          '">' +
          esc(flow.when) +
          "</conditionExpression>"
        : "";
      flows +=
        '<sequenceFlow id="' +
        key +
        '" sourceRef="' +
        id +
        '" targetRef="' +
        flow.next +
        '">' +
        when +
        "</sequenceFlow>";
    }
  }
  const props = (all: Record<string, unknown>) => {
    const list = Object.entries(all).filter(([, v]) => v !== undefined);
    return list.length
      ? "<zeebe:properties>" +
          list
            .map(
              ([key, data]) =>
                '<zeebe:property name="orvex.' +
                key +
                '" value="' +
                esc(JSON.stringify(data)) +
                '"/>',
            )
            .join("") +
          "</zeebe:properties>"
      : "";
  };
  const feel = (s: string | number) => {
    const text = String(s).trim();
    return text.startsWith("=") ? text : "= " + text;
  };
  const nodes = steps
    .map(([id, s]) => {
      const kind = kinds[s.type];
      let xml = "<" + kind + ' id="' + id + '"';
      if (s.attachedTo) xml += ' attachedToRef="' + s.attachedTo + '"';
      if (s.interrupting === false) xml += ' cancelActivity="false"';
      if (["human", "job", "call"].includes(s.type) || s.name)
        xml += ' name="' + esc(s.name || id) + '"';
      if (defaults.has(id)) xml += ' default="' + defaults.get(id) + '"';
      xml += ">";
      const worker = s.ai ? "orvex.ai" : s.worker;
      let ext = worker
        ? '<zeebe:taskDefinition type="' +
          esc(worker) +
          '"' +
          (s.retries != null ? ' retries="' + s.retries + '"' : "") +
          "/>"
        : "";
      if (s.process)
        ext +=
          '<zeebe:calledElement processId="' +
          esc(s.process) +
          '" propagateAllChildVariables="false"/>';
      if (s.assignee || s.candidateGroups || s.candidateUsers)
        ext +=
          "<zeebe:assignmentDefinition" +
          (s.assignee ? ' assignee="' + esc(s.assignee) + '"' : "") +
          (s.candidateGroups
            ? ' candidateGroups="' + esc(s.candidateGroups.join(",")) + '"'
            : "") +
          (s.candidateUsers
            ? ' candidateUsers="' + esc(s.candidateUsers.join(",")) + '"'
            : "") +
          "/>";
      const rules = (tag: string, m?: Fields) =>
        Object.entries(m || {})
          .map(
            ([k, v]) =>
              "<zeebe:" +
              tag +
              ' source="' +
              esc(v) +
              '" target="' +
              esc(k) +
              '"/>',
          )
          .join("");
      if (s.inputs || s.outputs)
        ext +=
          "<zeebe:ioMapping>" +
          rules("input", s.inputs) +
          rules("output", s.outputs) +
          "</zeebe:ioMapping>";
      // YAML gives a budget in currency units, BPMN in millionths.
      const { cost, ...limits } = s.budget || {};
      ext += props({
        form: s.form,
        results: s.results,
        rules: s.rules,
        ai: s.ai,
        actions: s.actions,
        budget: s.budget && {
          ...limits,
          ...(cost ? { costMicros: Math.round(cost * 1e6) } : {}),
        },
      });
      if (ext) xml += "<extensionElements>" + ext + "</extensionElements>";
      xml += incoming.get(id)! + outgoing.get(id)!;
      if (s.type === "timer" || s.type === "boundary")
        xml +=
          '<timerEventDefinition><timeDuration xsi:type="tFormalExpression">PT' +
          s.seconds +
          "S</timeDuration></timerEventDefinition>";
      if (s.type === "catch" || s.error)
        xml +=
          "<errorEventDefinition" +
          (s.error || s.caught
            ? ' errorRef="' + errorID(s.error || s.caught!) + '"'
            : "") +
          "/>";
      const each = s.forEach;
      if (each) {
        const items =
          each.in !== undefined
            ? feel(each.in)
            : /^\s*=?\s*\d+\s*$/.test(String(each.count))
              ? "= for i in 1.." +
                String(each.count).replace(/[=\s]/g, "") +
                " return i"
              : "";
        if (!items)
          throw Error(id + ": a variable count can only be edited as YAML.");
        xml +=
          '<multiInstanceLoopCharacteristics isSequential="' +
          !!each.sequential +
          '"><extensionElements><zeebe:loopCharacteristics inputCollection="' +
          esc(items) +
          '"' +
          (each.as ? ' inputElement="' + esc(each.as) + '"' : "") +
          (each.collect
            ? ' outputCollection="' +
              esc(each.collect.into) +
              '" outputElement="' +
              esc(feel(each.collect.from)) +
              '"'
            : "") +
          "/></extensionElements>" +
          (each.until
            ? '<completionCondition xsi:type="tFormalExpression" language="' +
              esc(model.spec.expressionLanguage || "cel") +
              '">' +
              esc(each.until) +
              "</completionCondition>"
            : "") +
          "</multiInstanceLoopCharacteristics>";
      }
      if (s.type === "message")
        xml += '<messageEventDefinition messageRef="Message_' + id + '"/>';
      return xml + "</" + kind + ">";
    })
    .join("");
  // Each message step gets its own definitions-level message.
  const messages = steps
    .filter(([, s]) => s.type === "message")
    .map(
      ([id, s]) =>
        '<message id="Message_' +
        id +
        '" name="' +
        esc(s.message || "") +
        '"><extensionElements><zeebe:subscription correlationKey="' +
        esc(s.correlation || "") +
        '"/></extensionElements></message>',
    )
    .join("");
  return (
    '<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" targetNamespace="urn:orvex">' +
    messages +
    codes
      .map(
        (code) =>
          '<error id="' +
          errorID(code) +
          '" name="' +
          esc(code) +
          '" errorCode="' +
          esc(code) +
          '"/>',
      )
      .join("") +
    '<process id="' +
    model.metadata.id +
    '" isExecutable="true">' +
    (model.spec.variables
      ? "<extensionElements>" +
        props({ variables: model.spec.variables }) +
        "</extensionElements>"
      : "") +
    nodes +
    flows +
    "</process></definitions>"
  );
}

// Import only DI from the auto-layout pass. Original XML owns worker metadata,
// expression language, extension namespaces and condition text.
export async function withLayout(source: string) {
  const parser = new DOMParser();
  const doc = parser.parseFromString(source, "application/xml");
  if (doc.querySelector("parsererror"))
    throw Error("Invalid XML. Correct the source before opening Visual.");
  const di = "http://www.omg.org/spec/BPMN/20100524/DI";
  if (doc.getElementsByTagNameNS(di, "BPMNDiagram").length) return source;
  const generated = parser.parseFromString(
    await layoutProcess(source),
    "application/xml",
  );
  const diagram = generated.getElementsByTagNameNS(di, "BPMNDiagram")[0];
  if (!diagram) throw Error("Unable to generate diagram layout");
  const main = doc.importNode(diagram, true) as Element;
  doc.documentElement.append(main);
  // The layout gives each subprocess's content its own coordinates but
  // writes it to the main plane. Move it to a plane of the subprocess, which
  // opens as a collapsed subprocess with drill-down.
  const model = "http://www.omg.org/spec/BPMN/20100524/MODEL";
  const owner = new Map<string, string>();
  for (const sub of Array.from(doc.getElementsByTagNameNS(model, "subProcess")))
    for (const child of Array.from(sub.children))
      if (child.getAttribute("id"))
        owner.set(child.getAttribute("id")!, sub.getAttribute("id")!);
  const planes = new Map<string, Element>();
  const plane = main.getElementsByTagNameNS(di, "BPMNPlane")[0];
  for (const shape of Array.from(plane?.children || [])) {
    const sub = owner.get(shape.getAttribute("bpmnElement") || "");
    if (!sub) continue;
    if (!planes.has(sub)) {
      const d = doc.createElementNS(di, "bpmndi:BPMNDiagram");
      d.setAttribute("id", "BPMNDiagram_" + sub);
      const p = doc.createElementNS(di, "bpmndi:BPMNPlane");
      p.setAttribute("id", "BPMNPlane_" + sub);
      p.setAttribute("bpmnElement", sub);
      d.append(p);
      doc.documentElement.append(d);
      planes.set(sub, p);
    }
    planes.get(sub)!.append(shape);
  }
  return new XMLSerializer().serializeToString(doc);
}
