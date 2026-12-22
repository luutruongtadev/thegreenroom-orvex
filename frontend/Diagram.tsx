import { useRef, useEffect, useState } from "react";
import Viewer from "bpmn-js/lib/NavigatedViewer";
import type Canvas from "diagram-js/lib/core/Canvas";
import type Overlays from "diagram-js/lib/features/overlays/Overlays";
import { layoutProcess } from "bpmn-auto-layout";
import {
  Add,
  Subtract,
  CenterSquare,
  Maximize,
  Minimize,
} from "@carbon/icons-react";
import type { Graph, Counts } from "./types";
import "bpmn-js/dist/assets/diagram-js.css";
import "bpmn-js/dist/assets/bpmn-js.css";
import "bpmn-js/dist/assets/bpmn-font/css/bpmn.css";

const escape = (s: string) =>
  s.replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll('"', "&quot;");
// Events carry their trigger in the engine's kind.
const triggers: Record<string, string> = {
  timer: "timer",
  boundaryTimer: "timer",
  message: "message",
  boundaryMessage: "message",
  boundaryError: "error",
  signal: "signal",
  boundarySignal: "signal",
  boundaryEscalation: "escalation",
  throwSignal: "signal",
  throwEscalation: "escalation",
  compensate: "compensate",
};
const thrown = ["throwSignal", "throwEscalation", "compensate"];
// Use generated XML identifiers even when native step keys contain spaces.
function project({ Nodes, Layout }: Graph) {
  const ids = new Map(Nodes.map((n, i) => [n.ID, "N" + i]));
  const edges = Nodes.flatMap((n) =>
    (n.Next ?? []).map((target) => ({ source: n.ID, target })),
  );
  const links = new Map(Nodes.map((n) => [n.ID, ""]));
  edges.forEach(({ source, target }, index) => {
    links.set(
      source,
      links.get(source) + "<outgoing>F" + index + "</outgoing>",
    );
    links.set(
      target,
      links.get(target) + "<incoming>F" + index + "</incoming>",
    );
  });
  const xmlNodes = Nodes.map((n) => {
    const trigger = triggers[n.Kind];
    const host = n.AttachedTo && ids.get(n.AttachedTo);
    const tag = trigger
      ? host
        ? "boundaryEvent"
        : thrown.includes(n.Kind)
          ? "intermediateThrowEvent"
          : "intermediateCatchEvent"
      : n.Kind;
    const name =
      n.Name || (tag.endsWith("Event") && (!trigger || host) ? "" : n.ID);
    return (
      "<" +
      tag +
      ' id="' +
      ids.get(n.ID) +
      '" name="' +
      escape(name) +
      (host ? '" attachedToRef="' + host : "") +
      '">' +
      links.get(n.ID) +
      (trigger ? "<" + trigger + "EventDefinition/>" : "") +
      "</" +
      tag +
      ">"
    );
  }).join("");
  const flows = edges
    .map(
      (f, i) =>
        '<sequenceFlow id="F' +
        i +
        '" sourceRef="' +
        ids.get(f.source) +
        '" targetRef="' +
        ids.get(f.target) +
        '"/>',
    )
    .join("");
  const base =
    '<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:bpmndi="http://www.omg.org/spec/BPMN/20100524/DI" xmlns:dc="http://www.omg.org/spec/DD/20100524/DC" xmlns:di="http://www.omg.org/spec/DD/20100524/DI" targetNamespace="urn:orvex"><process id="Process">' +
    xmlNodes +
    flows +
    "</process>";
  let original = "";
  if (Layout) {
    const shapes = Nodes.map((n) => {
      const b = Layout.Shapes.find((s) => s.ID === n.ID)?.Bounds;
      if (!b || !(b.Width > 0 && b.Height > 0)) return "";
      return (
        '<bpmndi:BPMNShape id="S' +
        ids.get(n.ID) +
        '" bpmnElement="' +
        ids.get(n.ID) +
        '"><dc:Bounds x="' +
        b.X +
        '" y="' +
        b.Y +
        '" width="' +
        b.Width +
        '" height="' +
        b.Height +
        '"/></bpmndi:BPMNShape>'
      );
    });
    const paths = edges.map((f, i) => {
      const id = Layout.Flows?.find(
        (r) => r.Source === f.source && r.Target === f.target,
      )?.ID;
      const points = Layout.Edges?.find((e) => e.ID === id)?.Points;
      if (!points || points.length < 2) return "";
      return (
        '<bpmndi:BPMNEdge id="E' +
        i +
        '" bpmnElement="F' +
        i +
        '">' +
        points
          .map((p) => '<di:waypoint x="' + p.X + '" y="' + p.Y + '"/>')
          .join("") +
        "</bpmndi:BPMNEdge>"
      );
    });
    if (shapes.every(Boolean) && paths.every(Boolean))
      original =
        base +
        '<bpmndi:BPMNDiagram id="Diagram"><bpmndi:BPMNPlane id="Plane" bpmnElement="Process">' +
        shapes.join("") +
        paths.join("") +
        "</bpmndi:BPMNPlane></bpmndi:BPMNDiagram></definitions>";
  }
  return { ids, edges, original, plain: base + "</definitions>" };
}

type Props = {
  graph: Graph;
  counts: Counts[];
  selected: string;
  onSelect: (s: string) => void;
  path?: string[];
};
export function Diagram({ graph, counts, selected, onSelect, path }: Props) {
  const host = useRef<HTMLDivElement>(null);
  const viewer = useRef<Viewer | null>(null);
  const [ready, setReady] = useState(0),
    [error, setError] = useState(""),
    [expanded, setExpanded] = useState(false);
  const click = useRef(onSelect);
  click.current = onSelect;
  const signature = JSON.stringify([graph.Nodes, graph.Layout]);
  const fit = () => {
    if (viewer.current)
      viewer.current.get<Canvas>("canvas").zoom("fit-viewport", { x: 0, y: 0 });
  };
  useEffect(() => {
    const element = host.current!;
    let live = true;
    const v = new Viewer({ container: element });
    const { original, plain } = project(graph);
    setError("");
    const observer = new ResizeObserver(() => {
      if (live && viewer.current) fit();
    });
    async function open() {
      const xml = original || (await layoutProcess(plain));
      if (!live) return;
      await v.importXML(xml);
      if (!live) return;
      viewer.current = v;
      const canvas = v.get<Canvas>("canvas");
      // Keep generated gateway labels off the lower bypass connector.
      if (!original)
        graph.Nodes.forEach((n, k) => {
          if (n.Kind === "exclusiveGateway") {
            const label = element.querySelector(
              '[data-element-id="N' + k + '_label"] .djs-visual',
            );
            label?.setAttribute("transform", "translate(0 -82)");
          }
        });
      v.on("element.click", (event: { element: { id: string } }) => {
        const match = /^N(\d+)(?:_label)?$/.exec(event.element.id);
        if (match) click.current(graph.Nodes[Number(match[1])].ID);
      });
      canvas.zoom("fit-viewport", { x: 0, y: 0 });
      observer.observe(element);
      setReady((r) => r + 1);
    }
    open().catch((e) => {
      if (live) setError(String(e));
    });
    return () => {
      live = false;
      observer.disconnect();
      viewer.current = null;
      v.destroy();
    };
  }, [signature]);
  useEffect(() => {
    const v = viewer.current;
    if (!v) return;
    const registry = v.get<{ get(id: string): unknown }>("elementRegistry");
    const c = v.get<Canvas>("canvas"),
      o = v.get<Overlays>("overlays");
    const { ids, edges } = project(graph);
    const markers: [string, string][] = [];
    function mark(id: string, type: string) {
      if (!registry.get(id)) return;
      c.addMarker(id, type);
      markers.push([id, type]);
    }
    const badges: string[] = [];
    const route = new Map(path?.map((id, k) => [id, path[k + 1]]));
    edges.forEach((edge, i) => {
      if (route.get(edge.source) === edge.target) mark("F" + i, "visited");
    });
    for (const [id, key] of ids) {
      if (!registry.get(key)) continue;
      const count = counts.find((r) => r.NodeID === id);
      if (count?.Active) {
        mark(key, count.Incidents ? "blocked" : "running");
        const badge = document.createElement("button");
        badge.className = "count" + (count.Incidents ? " problem" : "");
        badge.textContent =
          count.Incidents && count.Incidents < count.Active
            ? count.Active + " · " + count.Incidents + " !"
            : String(count.Active);
        badge.title =
          id +
          " · " +
          count.Active +
          (path ? " tokens" : " active instances") +
          " · " +
          count.Incidents +
          " incidents";
        badge.setAttribute("aria-label", badge.title);
        badge.onclick = () => click.current(id);
        badges.push(
          o.add(key, {
            position: { top: -15, right: 16 },
            html: badge,
            scale: false,
          }),
        );
      } else if (route.has(id)) mark(key, "visited");
      if (selected === id) mark(key, "chosen");
    }
    return () => {
      if (viewer.current === v) {
        for (const id of badges) o.remove(id);
        for (const [id, type] of markers) c.removeMarker(id, type);
      }
    };
  }, [
    ready,
    signature,
    JSON.stringify(counts),
    selected,
    JSON.stringify(path),
  ]);
  function zoom(by: number) {
    const canvas = viewer.current?.get<Canvas>("canvas");
    if (canvas) canvas.zoom(canvas.zoom() * by);
  }
  return (
    <div className={"diagram " + (expanded ? "expanded" : "")}>
      <div className="paper" ref={host} />
      {error && <p role="alert">{error}</p>}
      <div className="zoom">
        <button title="Zoom in" onClick={() => zoom(1.25)}>
          <Add />
        </button>
        <button title="Zoom out" onClick={() => zoom(0.8)}>
          <Subtract />
        </button>
        <button title="Fit diagram" onClick={fit}>
          <CenterSquare />
        </button>
        <button
          title="Toggle full screen"
          onClick={() => setExpanded(!expanded)}
        >
          {expanded ? <Minimize /> : <Maximize />}
        </button>
      </div>
      <div className="legend">
        <span>{path ? "Active tokens" : "Active instances"}</span>
        <span>Incident</span>
        {path && <span>Visited</span>}
      </div>
    </div>
  );
}
