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
  const steps = Object.entries(model.spec.steps).flatMap(
    ([id, s]): [string, Step][] =>
      s.timeout
        ? [
            [id, s],
            [
              id + ".timeout",
              {
                type: "boundary",
                seconds: s.timeout.seconds,
                next: s.timeout.next,
                attachedTo: id,
                interrupting: s.timeout.interrupting,
              },
            ],
          ]
        : [[id, s]],
  );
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
  const props = (key: string, data?: unknown, more = "") =>
    '<zeebe:properties><zeebe:property name="orvex.' +
    key +
    '" value="' +
    esc(JSON.stringify(data)) +
    '"/>' +
    more +
    "</zeebe:properties>";
  const nodes = steps
    .map(([id, s]) => {
      const kind = kinds[s.type];
      let xml = "<" + kind + ' id="' + id + '"';
      if (s.attachedTo) xml += ' attachedToRef="' + s.attachedTo + '"';
      if (s.interrupting === false) xml += ' cancelActivity="false"';
      if (s.name || s.type === "human" || s.type === "job")
        xml += ' name="' + esc(s.name || id) + '"';
      if (defaults.has(id)) xml += ' default="' + defaults.get(id) + '"';
      xml += ">";
      let ext = s.worker
        ? '<zeebe:taskDefinition type="' +
          esc(s.worker) +
          '"' +
          (s.retries != null ? ' retries="' + s.retries + '"' : "") +
          "/>"
        : "";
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
      if (s.form || s.results)
        ext += props(
          s.form ? "form" : "results",
          s.form || s.results,
          s.rules
            ? '<zeebe:property name="orvex.rules" value="' +
                esc(JSON.stringify(s.rules)) +
                '"/>'
            : "",
        );
      if (ext) xml += "<extensionElements>" + ext + "</extensionElements>";
      xml += incoming.get(id)! + outgoing.get(id)!;
      if (s.type === "timer" || s.type === "boundary")
        xml +=
          '<timerEventDefinition><timeDuration xsi:type="tFormalExpression">PT' +
          s.seconds +
          "S</timeDuration></timerEventDefinition>";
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
    '<process id="' +
    model.metadata.id +
    '" isExecutable="true">' +
    (model.spec.variables
      ? "<extensionElements>" +
        props("variables", model.spec.variables) +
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
