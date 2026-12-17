import { CaseEditor } from "./CaseEditor";
import review from "../examples/review.yaml?raw";
import sample from "../examples/review-suite.json";
import { useContext, useEffect, useMemo, useRef, useState } from "react";
import { Session } from "./api";
import { Editor, type Connection } from "./Canvas";
import { OrvexExpressionEditor, type Evaluate } from "./ExpressionEditor";
import type { Language, Scope, ScopeVar } from "./expression";
import { encodeNative, type Draft, type Format, type Native } from "./convert";
import invoice from "../examples/payment.bpmn?raw";
import order from "../examples/verify/before.yaml?raw";
import {
  Upload,
  Download,
  Play,
  Checkmark,
  Save,
  Add,
} from "@carbon/icons-react";
import "./modeler.css";

const formats: Record<Format, string> = {
  ".bpmn": "BPMN XML",
  ".yaml": "YAML",
  ".json": "JSON",
};
type Tab = Format | "Visual";
type Deployment = { Process: string; Version: number };
type Report = {
  Status: string;
  Impacts?: {
    id: string;
    kind: string;
    source?: string;
    added: boolean;
    removed?: boolean;
    explanation?: string;
    previous?: string;
    condition?: string;
    cases?: string[];
  }[];
  coverage: Record<
    string,
    {
      covered: number;
      total: number;
      percent: number;
      coveredBy: Record<string, string[]>;
    }
  >;
  summary: string;
  Changed: number;
  MappingChanges: number;
  Violations: number;
  Cases: {
    ID: string;
    Asserts?: {
      expr: string;
      pass: boolean;
      actual: string;
      version: string;
    }[];
    MappingChanged: boolean;
    FailedElements?: string[];
    Before: { Path: string[] };
    After: {
      Inputs: Record<string, unknown>;
      Outputs: Record<string, unknown>;
      Variables: Record<string, unknown>;
      Path: string[];
      Missing: string[] | null;
      Warnings?: string[];
    };
  }[];
  Findings: unknown[];
};
type Saved = {
  draft: Draft;
  process: string;
  types: string;
  variables: string;
  mocks: string;
  suite: string;
  decisions?: { name: string; source: string }[];
};
const json = (obj: unknown) => JSON.stringify(obj, null, 2);
const empty =
  '<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" targetNamespace="urn:orvex"><process id="Workflow" isExecutable="true"><startEvent id="Start"/></process></definitions>';
const starter = { Format: ".bpmn" as const, Source: invoice };
const tabs: Tab[] = ["Visual", ".bpmn", ".yaml", ".json"];
const object = (raw: string) => {
  const value = JSON.parse(raw);
  if (!value || typeof value !== "object" || Array.isArray(value))
    throw Error("Expected a JSON object");
  return value;
};

export default function Modeler({ offline }: { offline: boolean }) {
  const { api, tenant } = useContext(Session);
  const [draft, setDraft] = useState<Draft>(starter);
  const [tab, setTab] = useState<Tab>("Visual");
  const [key, reset] = useState(0);
  const canvas = useRef<Connection | null>(null);
  const file = useRef<HTMLInputElement>(null);
  const [dirty, mark] = useState(false);
  const [busy, setBusy] = useState(false);
  const [message, say] = useState("Select a shape to edit its properties.");
  const [error, fail] = useState("");
  const [types, setTypes] = useState("{}"),
    [variables, setVariables] = useState("{}");
  // DMN files that Business Rule Tasks call, deployed with the diagram.
  const [decisions, setDecisions] = useState<
    { name: string; source: string }[]
  >([]);
  const tables = decisions.map((d) => d.source);
  const [mocks, setMocks] = useState('{"check-invoice":{"seconds":1}}');
  const [suite, setSuite] = useState("{}");
  const [process, setProcess] = useState("Invoice");
  const [versions, setVersions] = useState<Deployment[]>([]);
  const [localBase, setBase] = useState<Draft & { name: string }>();
  const [baseline, compare] = useState<number>();
  const [deployment, published] = useState<Deployment>();
  const [business, setBusiness] = useState("");
  const [link, setLink] = useState("");
  const [panel, setPanel] = useState("Inputs");
  const [path, setPath] = useState<string[]>([]);
  const [index, at] = useState(0);
  type Plan = {
    Process: string;
    Steps: {
      ID: string;
      Kind: string;
      Name: string;
      Worker: string;
      Retries: string;
    }[];
  };
  const [structureError, previewError] = useState("");
  const [structure, showStructure] = useState<Plan>();
  const [revision, edited] = useState(0);
  useEffect(() => {
    if (panel !== "Structure" && panel !== "Test suite") return;
    previewError("");
    showStructure(undefined);
    let live = true;
    const timer = setTimeout(async () => {
      try {
        const d = await current(true);
        // Same rules as Validate and deploy, so conditions need their types.
        const preview = await api<Plan>("/modeler/preview", {
          ...d,
          Types: object(types),
          Decisions: tables,
        });
        if (live) {
          showStructure(preview);
        }
      } catch (e) {
        if (live) previewError(String(e));
      }
    }, 350);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [revision, panel, draft, tab, key, types, decisions]);
  const [result, report] = useState<Report>();
  const [color, showCoverage] = useState(false);
  const coverage = useMemo(
    () =>
      result && color
        ? {
            ...result.coverage.node.coveredBy,
            ...result.coverage.flow.coveredBy,
          }
        : undefined,
    [result, color],
  );
  const [regression, highlight] = useState(false);
  const regressionMarkers = useMemo(() => {
    if (!result || !regression || !color) return;
    const markers: Record<string, string> = {};
    for (const element of result.Impacts || []) {
      if (element.removed) continue;
      const id = element.kind === "rule" ? element.source : element.id;
      if (id)
        markers[id] = element.added
          ? "verify-new"
          : result.coverage.changed.coveredBy[element.id]?.length
            ? "verify-hit"
            : "verify-miss";
    }
    for (const row of result.Cases)
      for (const id of row.FailedElements || []) markers[id] = "verify-failure";
    return markers;
  }, [result, regression, color]);
  const [expression, setExpression] = useState("amount > 10000000"),
    [language, setLanguage] = useState<Language>("cel");
  const [focus, setFocus] = useState<string>();
  const [focusVars, setFocusVars] = useState<ScopeVar[]>();
  const [focusError, setFocusError] = useState("");
  const cache = useRef<Partial<Record<Format, string>>>({});
  const storage = "orvex-draft:" + tenant;
  useEffect(() => {
    if (!dirty) return;
    function warn(e: BeforeUnloadEvent) {
      e.preventDefault();
      e.returnValue = true;
    }
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [dirty]);
  async function run(fn: () => Promise<void>) {
    if (busy) return;
    setBusy(true);
    fail("");
    say("");
    try {
      await fn();
    } catch (e) {
      fail(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }
  function change() {
    edited((v) => v + 1);
    mark(true);
    cache.current = {};
    published(undefined);
    setLink("");
    setPath([]);
    report(undefined);
    showStructure(undefined);
    say("Draft changed");
  }
  function replace(d: Draft, visual = true) {
    cache.current = {};
    fail("");
    say("Select a shape to edit its properties.");
    setVersions([]);
    setBusiness("");
    setDraft(d);
    reset((k) => k + 1);
    setTab(visual && d.Format === ".bpmn" ? "Visual" : d.Format);
    setTypes(json(d.Types || {}));
    setPath([]);
    report(undefined);
    showStructure(undefined);
    published(undefined);
    setLink("");
    compare(undefined);
    setBase(undefined);
    mark(false);
  }
  function discard() {
    return !dirty || confirm("Replace the unsaved draft?");
  }
  async function current(preview = false): Promise<Draft> {
    if (tab !== "Visual") return draft;
    if (document.querySelector(".properties[data-pending=true]"))
      throw Error("Apply properties before continuing.");
    const ref = canvas.current;
    if (!ref)
      throw Error(
        "Visual editor unavailable. Switch to BPMN XML to correct the source.",
      );
    if (!ref.changed) return draft;
    if (preview && ref.warnings.length)
      throw Error("Review import warnings before previewing XML.");
    if (
      ref.warnings.length &&
      !confirm(
        "The importer reported warnings. Exporting visual changes may omit unsupported elements. Continue?",
      )
    )
      throw Error("Cancelled");
    const { xml } = await ref.model.saveXML({ format: true });
    if (!xml) throw Error("Cannot serialize diagram");
    return { Format: ".bpmn", Source: xml };
  }
  async function switchTab(next: Tab) {
    if (tab === next) return;
    const from = tab === "Visual" && !canvas.current ? draft : await current();
    cache.current[from.Format] = from.Source;
    const dest = next === "Visual" ? ".bpmn" : next;
    let source = cache.current[dest];
    if (source === undefined) {
      const native = await api<Native>("/modeler/native", from);
      source = encodeNative(native, dest);
      say(
        "Converted supported steps. Editing this projection replaces the other formats. Export the original first to keep layout and extensions.",
      );
    }
    setDraft({ Format: dest, Source: source });
    setTab(next);
  }
  async function save() {
    const draft = await current();
    sessionStorage.setItem(
      storage,
      json({ draft, process, types, variables, mocks, suite, decisions }),
    );
    mark(false);
    say("Draft saved in this tab for " + tenant);
  }
  async function download() {
    const d = await current();
    const link = document.createElement("a");
    link.href = URL.createObjectURL(
      new Blob([d.Source], { type: "text/plain" }),
    );
    link.download = (process || "workflow") + d.Format;
    link.click();
    setTimeout(() => URL.revokeObjectURL(link.href), 1000);
    say("Exported " + link.download);
  }
  async function validate() {
    const d = await current();
    const definition = { ...d, Types: object(types), Decisions: tables };
    const id = await api<string>("/modeler/validate", definition);
    setProcess(id);
    say(id + " · valid for this runtime");
    return definition;
  }
  async function list(id = process) {
    const rows = await api<Deployment[]>(
      "/definitions?process=" + encodeURIComponent(id),
    );
    setVersions(rows);
    setBase(undefined);
    compare(rows[0]?.Version);
    setPanel("Versions");
  }
  async function deploy() {
    const d = await validate();
    const dep = await api<Deployment>("/definitions", d);
    published(dep);
    mark(false);
    await list(dep.Process);
    say("Deployed " + dep.Process + " v" + dep.Version);
    if (window.parent !== window)
      window.parent.postMessage(
        { type: "orvex:deployed", deployment: dep },
        location.origin,
      );
  }
  async function start() {
    const i = await api<{ ID: string }>("/instances", {
      ...deployment,
      BusinessKey: business,
      Variables: object(variables),
    });
    setLink(
      "/?" +
        new URLSearchParams({
          tenant,
          id: i.ID,
          version: String(deployment!.Version),
        }),
    );
    say("Instance started");
  }
  async function verify(simulate: boolean) {
    report(undefined);
    setPath([]);
    const after = await current();
    const before = simulate
      ? after
      : (localBase ??
        (!baseline ? after : await api<Draft>("/definitions/" + baseline)));
    const config = simulate ? {} : object(suite);
    const request = {
      Before: {
        Format: before.Format,
        Source: before.Source,
        // A deployed baseline carries its own decision tables.
        Decisions: before === after || localBase ? tables : before.Decisions,
      },
      After: { Format: after.Format, Source: after.Source, Decisions: tables },
      Suite: {
        types: object(types),
        mocks: object(mocks),
        cases: [{ id: "preview", variables: object(variables) }],
        ...config,
      },
    };
    const result = await api<Report>("/modeler/verify", request);
    report(result);
    showCoverage(!simulate);
    highlight(!simulate && !!result.Impacts?.length);
    setPanel("Results");
    setPath(result.Cases[0].After.Path);
    at(0);
    say(
      simulate
        ? "Simulated with mock workers"
        : result.Status +
            " · " +
            (localBase
              ? "Compared with " + localBase.name
              : baseline
                ? "Compared with v" + baseline
                : "Checked draft against itself") +
            " · " +
            result.Changed +
            " changed · " +
            result.MappingChanges +
            " mapping changes · " +
            result.Violations +
            " violations",
    );
  }
  // Serialize without the Apply check so the scope follows the diagram.
  async function snapshot(): Promise<Draft> {
    if (tab === "Visual" && canvas.current) {
      const { xml } = await canvas.current.model.saveXML();
      if (xml) return { Format: ".bpmn", Source: xml };
    }
    return draft;
  }
  const loose = (raw: string) => {
    try {
      return object(raw);
    } catch {
      return {};
    }
  };
  async function scopeAt(step: string) {
    const d = await snapshot();
    return api<ScopeVar[]>("/modeler/scope", {
      Format: d.Format,
      Source: d.Source,
      Step: step,
      Types: loose(types),
      Decisions: tables,
    });
  }
  const evaluate: Evaluate = (request) => api("/modeler/evaluate", request);
  const final = result?.Cases.find((c) => c.After.Path === path)?.After
    .Variables;
  useEffect(() => {
    if (panel !== "Condition" && panel !== "Test suite") return;
    setFocusVars(undefined);
    setFocusError("");
    if (!focus) return;
    let live = true;
    const timer = setTimeout(() => {
      scopeAt(focus)
        .then((v) => live && setFocusVars(v))
        .catch((e) => live && setFocusError(String(e)));
    }, 200);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [panel, focus, revision, types, tab, key]);
  const playground = useMemo((): Scope => {
    const vars =
      focusVars ||
      Object.entries(loose(types)).map(([Path, Type]) => ({
        Path,
        Type: String(Type),
        Status: "available",
        Sources: ["Process"],
      }));
    return { vars, sample: loose(variables), simulated: final };
  }, [focusVars, types, variables, final]);
  const field = (title: string, value: string, set: (s: string) => void) => (
    <label>
      {title}
      <textarea
        aria-label={title}
        spellCheck={false}
        value={value}
        onChange={(e) => {
          set(e.target.value);
          mark(true);
          report(undefined);
          setPath([]);
          if (title === "Variable types") change();
        }}
      />
    </label>
  );
  return (
    <div className="modeler" inert={busy}>
      <div className="title">
        <h1>Modeler</h1>
        <small>
          {dirty ? "Unsaved changes" : "Draft"} · {tenant}
        </small>
        <span className="spacer" />
        <button
          onClick={() => {
            if (discard()) {
              replace({ Format: ".bpmn", Source: empty });
              setDecisions([]);
              setProcess("Workflow");
              setVariables("{}");
              setMocks("{}");
              setSuite("{}");
            }
          }}
        >
          <Add />
          New
        </button>
        <input
          hidden
          type="file"
          ref={file}
          accept=".bpmn,.xml,.yaml,.yml,.json,.dmn"
          onChange={(e) => {
            const f = e.target.files?.[0];
            e.target.value = "";
            if (f && /\.dmn$/i.test(f.name)) {
              // Decision tables join the draft instead of replacing it.
              run(async () => {
                const source = await f.text();
                setDecisions((all) => [
                  ...all.filter((d) => d.name !== f.name),
                  { name: f.name, source },
                ]);
                mark(true);
                change();
                say("Added decisions from " + f.name);
              });
              return;
            }
            if (f && discard())
              run(async () => {
                const Source = await f.text();
                const Format = /\.json$/i.test(f.name)
                  ? ".json"
                  : /\.ya?ml$/i.test(f.name)
                    ? ".yaml"
                    : ".bpmn";
                replace({ Format, Source });
                setMocks("{}");
                setVariables("{}");
                setSuite("{}");
                setProcess(f.name.split(".")[0]);
                say(f.name);
              });
          }}
        />
        <button onClick={() => file.current?.click()}>
          <Upload />
          Open
        </button>
        <button onClick={() => run(save)}>
          <Save />
          Save draft
        </button>
        <button onClick={() => run(download)}>
          <Download />
          Export
        </button>
        <button
          onClick={() =>
            run(async () => {
              await validate();
            })
          }
        >
          <Checkmark />
          Validate
        </button>
        <button onClick={() => run(() => verify(true))}>
          <Play />
          Simulate
        </button>
        <button onClick={() => run(() => verify(false))}>Verify</button>
        {!offline && (
          <button className="cds--btn" onClick={() => run(deploy)}>
            Deploy
          </button>
        )}
      </div>
      {decisions.length > 0 && (
        <div className="decisions" aria-label="Decision files">
          <small>Decisions</small>
          {decisions.map((d) => (
            <span key={d.name} className="chip">
              {d.name}
              <button
                type="button"
                aria-label={"Remove " + d.name}
                onClick={() => {
                  setDecisions((all) => all.filter((x) => x.name !== d.name));
                  change();
                }}
              >
                ×
              </button>
            </span>
          ))}
        </div>
      )}
      <section>
        <div className="tabs">
          {tabs.map((t) => (
            <button
              key={t}
              className={tab === t ? "current" : ""}
              onClick={() => run(() => switchTab(t))}
            >
              {t === "Visual" ? t : formats[t]}
            </button>
          ))}
          <span className="spacer" />
          <button
            onClick={() =>
              run(async () => {
                if (!discard()) return;
                const raw = sessionStorage.getItem(storage);
                if (!raw) throw Error("No draft saved for this tenant");
                const saved: Saved = JSON.parse(raw);
                replace(saved.draft);
                setProcess(saved.process);
                setTypes(saved.types);
                setDecisions(saved.decisions || []);
                setVariables(saved.variables);
                setMocks(saved.mocks);
                setSuite(saved.suite);
                say("Restored local draft");
              })
            }
          >
            Restore draft
          </button>
          <button
            onClick={() => {
              if (discard()) {
                replace({ Format: ".yaml", Source: order });
                setProcess("Order");
                setTypes('{"amount":"int"}');
                setVariables('{"amount":25000000}');
                setMocks('{"pay":{}}');
                setSuite("{}");
                setPanel("Inputs");
              }
            }}
          >
            Order sample
          </button>
          <button
            onClick={() => {
              if (discard()) {
                replace({ Format: ".yaml", Source: review });
                setProcess("ReviewOrder");
                setVariables(json(sample.cases[0].variables));
                setMocks(json(sample.mocks));
                setSuite("{}");
                setPanel("Inputs");
              }
            }}
          >
            Mapping sample
          </button>
        </div>
        {tab === "Visual" ? (
          <Editor
            key={key}
            types={types}
            simulated={
              result?.Cases.find((c) => c.After.Path === path)?.After.Inputs
            }
            variables={variables}
            final={final}
            xml={draft.Source}
            attach={(v) => (canvas.current = v)}
            onChange={change}
            onError={fail}
            active={coverage ? undefined : path[index]}
            coverage={coverage}
            regression={regressionMarkers}
            scope={scopeAt}
            evaluate={evaluate}
            onFocus={setFocus}
          />
        ) : (
          <textarea
            className="source"
            aria-label="Workflow source"
            spellCheck={false}
            value={draft.Source}
            onChange={(e) => {
              change();
              setDraft({ ...draft, Source: e.target.value });
            }}
          />
        )}
        <div className={"notice " + (error ? "bad" : "")} role="status">
          {busy ? "Working…" : error || message}{" "}
          {link && <a href={link}>Open instance →</a>}
        </div>
      </section>
      <section>
        <div className="tabs">
          {[
            "Inputs",
            "Condition",
            "Structure",
            "Test suite",
            ...(offline ? [] : ["Versions"]),
            "Results",
          ].map((k) => (
            <button
              key={k}
              className={panel === k ? "current" : ""}
              onClick={() => {
                setPanel(k);
                if (k === "Versions") run(() => list());
              }}
            >
              {k}
            </button>
          ))}
        </div>
        <div className="inputs">
          {panel === "Structure" && structureError && (
            <p className="bad">{structureError}</p>
          )}
          {panel === "Structure" && structure && (
            <div>
              <strong>
                {structure.Process} · {structure.Steps.length} steps
              </strong>
              <ol>
                {structure.Steps.map((s) => (
                  <li key={s.ID}>
                    {s.Name || s.ID} · {s.Kind} {s.Worker}{" "}
                    {s.Retries && s.Retries + " retries"}
                  </li>
                ))}
              </ol>
            </div>
          )}
          {panel === "Inputs" && (
            <>
              {field("Variable types", types, setTypes)}
              {field("Input variables", variables, setVariables)}
              {field("Mock workers", mocks, setMocks)}
            </>
          )}
          {panel === "Condition" && (
            <div className="playground">
              <OrvexExpressionEditor
                label="Expression playground"
                mode="condition"
                value={expression}
                onChange={setExpression}
                language={language}
                onLanguage={setLanguage}
                scope={playground}
                evaluate={evaluate}
                placeholder="amount > 10000000 · Ctrl+Space"
                note={
                  <small className="exprNote">
                    {focus && tab === "Visual"
                      ? "Variables available at " + focus + "."
                      : "Select a task or gateway in Visual to check variables at that step. Showing Variable types."}{" "}
                    {focusError && "Scope unavailable: " + focusError}
                  </small>
                }
              />
            </div>
          )}
          {panel === "Test suite" && (
            <>
              <div className="row">
                <label className="filePick">
                  Open baseline file
                  <input
                    type="file"
                    accept=".bpmn,.xml,.yaml,.yml,.json"
                    onChange={(e) => {
                      const file = e.target.files?.[0];
                      e.target.value = "";
                      if (file)
                        void run(async () => {
                          const ext = file.name.split(".").pop()?.toLowerCase();
                          setBase({
                            name: file.name,
                            Format:
                              ext === "json"
                                ? ".json"
                                : ext === "yml" || ext === "yaml"
                                  ? ".yaml"
                                  : ".bpmn",
                            Source: await file.text(),
                          });
                          compare(undefined);
                          report(undefined);
                          setPath([]);
                        });
                    }}
                  />
                </label>
                {localBase && (
                  <>
                    <span>{localBase.name} · uses draft DMN tables</span>
                    <button
                      onClick={() => {
                        setBase(undefined);
                        report(undefined);
                        setPath([]);
                      }}
                    >
                      Clear baseline
                    </button>
                  </>
                )}
              </div>
              <CaseEditor
                source={suite}
                save={(s) => {
                  setSuite(s);
                  mark(true);
                  report(undefined);
                  setPath([]);
                }}
                steps={structure?.Steps || []}
                focus={focus}
                schema={loose(types)}
                scope={focusVars || []}
                initial={loose(variables)}
                mocks={loose(mocks)}
              />
              {structureError && <p className="bad">{structureError}</p>}
              <p>
                Compare with a local file or choose a deployed baseline in
                Versions. Without one, Verify checks the draft alone.
              </p>
            </>
          )}
          {panel === "Versions" && (
            <>
              <label>
                Process ID
                <input
                  value={process}
                  onChange={(e) => {
                    setProcess(e.target.value);
                    setVersions([]);
                    compare(undefined);
                  }}
                />
              </label>
              <button onClick={() => run(() => list())}>List versions</button>
              <label>
                Verify baseline
                <select
                  value={baseline || ""}
                  onChange={(e) => {
                    setBase(undefined);
                    compare(Number(e.target.value) || undefined);
                    report(undefined);
                    setPath([]);
                  }}
                >
                  <option value="">Current draft</option>
                  {versions.map((d) => (
                    <option key={d.Version} value={d.Version}>
                      {d.Process} v{d.Version}
                    </option>
                  ))}
                </select>
              </label>
              <button
                disabled={!baseline}
                onClick={() =>
                  run(async () => {
                    if (!discard()) return;
                    const d = await api<Draft>("/definitions/" + baseline);
                    const format = d.Format.toLowerCase();
                    replace({
                      ...d,
                      Format: format.includes("json")
                        ? ".json"
                        : /ya?ml/.test(format)
                          ? ".yaml"
                          : ".bpmn",
                    });
                    compare(baseline);
                    published(versions.find((v) => v.Version === baseline));
                    say("Loaded v" + baseline);
                  })
                }
              >
                Load version
              </button>
              {deployment && (
                <>
                  <label>
                    Business key
                    <input
                      value={business}
                      onChange={(e) => setBusiness(e.target.value)}
                    />
                  </label>
                  <button
                    disabled={!business.trim()}
                    onClick={() => run(start)}
                  >
                    Start v{deployment.Version}
                  </button>
                </>
              )}
            </>
          )}
          {panel === "Results" &&
            (result ? (
              <div>
                <div className="row">
                  <button
                    aria-pressed={color && !regression}
                    className={color && !regression ? "picked" : ""}
                    onClick={() => {
                      showCoverage(!color || regression);
                      highlight(false);
                    }}
                  >
                    Canvas coverage
                  </button>
                  <button
                    aria-pressed={color && regression}
                    className={color && regression ? "picked" : ""}
                    onClick={() => {
                      highlight(true);
                      showCoverage(!color || !regression);
                    }}
                  >
                    Regression
                  </button>
                  {["node", "flow", "branch", "event", "rule", "changed"].map(
                    (key) => {
                      const v = result.coverage[key];
                      return v.total ? (
                        <span key={key}>
                          {key} · {v.covered}/{v.total} ({v.percent}%)
                        </span>
                      ) : null;
                    },
                  )}
                </div>
                {regression && color && (
                  <div className="regression-summary">
                    <strong>
                      {result.Status} · {result.Changed} changed cases ·{" "}
                      {result.Violations} violations
                    </strong>
                    <p>
                      Red · failed assertion or policy　 Orange · untested
                      change　 Blue · added　 Green · tested change　 Gray ·
                      unchanged
                    </p>
                    {result.Impacts?.map((e) => (
                      <div key={e.kind + e.id} className="row">
                        <b>
                          {e.kind} · {e.id}
                        </b>
                        <span>
                          {e.removed ? "Removed" : e.added ? "Added" : "Edited"}{" "}
                          ·{" "}
                          {result.coverage.changed.coveredBy[e.id]?.length
                            ? "Covered"
                            : "Untested"}
                        </span>
                        <span>
                          {e.explanation ||
                            (e.previous || e.condition
                              ? [e.previous, e.condition]
                                  .filter(Boolean)
                                  .join(" → ")
                              : "")}
                        </span>
                        {e.cases?.map((id) => (
                          <button
                            key={id}
                            onClick={() => {
                              setPath(
                                result.Cases.find((c) => c.ID === id)!.After
                                  .Path,
                              );
                              at(0);
                            }}
                          >
                            {id}
                          </button>
                        ))}
                      </div>
                    ))}
                  </div>
                )}
                <details>
                  <summary>Coverage details</summary>
                  <pre>{result.summary}</pre>
                </details>
                <div className="row">
                  {result.Cases.map((c) => (
                    <button
                      className={c.After.Path === path ? "picked" : ""}
                      key={c.ID}
                      onClick={() => {
                        setPath(c.After.Path);
                        at(0);
                      }}
                    >
                      {c.ID} ·{" "}
                      {c.After.Missing?.length
                        ? "Violation"
                        : c.MappingChanged
                          ? "Mapping changed"
                          : "Checked"}
                    </button>
                  ))}
                </div>
                <div className="row">
                  {path.map((id, k) => (
                    <button
                      className={index === k ? "picked" : ""}
                      key={k}
                      onClick={() => at(k)}
                    >
                      {k + 1}. {id}
                    </button>
                  ))}
                </div>
                {result.Cases.filter((c) => c.After.Path === path).map((c) => (
                  <div key={c.ID}>
                    {c.After.Warnings?.map((w) => (
                      <p key={w}>{w}</p>
                    ))}
                    {c.After.Missing?.map((w, i) => (
                      <p className="bad" key={i}>
                        {w}
                      </p>
                    ))}
                    {c.Asserts?.map((a, i) => (
                      <div className="row verify-assert" key={i}>
                        <b className={a.pass ? "" : "bad"}>
                          {a.pass ? "PASS" : "FAIL"}
                        </b>
                        <small>{a.version}</small>
                        <code>{a.expr}</code>
                        <span>{a.actual}</span>
                      </div>
                    ))}
                  </div>
                ))}
                <details>
                  <summary>Task mapping and final variables</summary>
                  <pre>
                    {json(
                      result.Cases.filter((c) => c.After.Path === path).map(
                        (c) => ({
                          input: c.After.Inputs[path[index]],
                          output: c.After.Outputs[path[index]],
                          variables: c.After.Variables,
                        }),
                      ),
                    )}
                  </pre>
                </details>
                <details>
                  <summary>Full report</summary>
                  <pre>{json(result)}</pre>
                </details>
              </div>
            ) : (
              <p>Run Simulate or Verify to inspect paths.</p>
            ))}
        </div>
      </section>
    </div>
  );
}
