import { useContext, useEffect, useState } from "react";
import { Session, timestamp } from "./api";
import before from "../examples/verify/before.yaml?raw";
import after from "../examples/verify/after.yaml?raw";
import suite from "../examples/verify/suite.json?raw";
import payment from "../examples/payment.bpmn?raw";
import { Download, Play, ArrowRight, Undo } from "@carbon/icons-react";
import "./release.css";

type Source = { Format: string; Source: string };
type Trace = { Path: string[]; Missing: string[] | null };
type Result = {
  ID: string;
  Asserts?: { version: string; expr: string; pass: boolean; actual: string }[];
  Before: Trace;
  After: Trace;
  Changed: boolean;
  MappingChanged: boolean;
};
type Comparison = {
  HTML: string;
  Report: {
    summary?: string;
    Status?: string;
    Impacts?: { id: string; explanation?: string; cases?: string[] }[];
    Coverage: Record<
      string,
      Record<string, { Covered: number; Total: number; Percent: number }>
    >;
    Differences:
      { Step: string; Field: string; Before: unknown; After: unknown }[] | null;
    Changed: number;
    Violations: number;
    MappingChanges: number;
    Cases: Result[];
    Untested: Record<string, string[]>;
    Findings: unknown[];
    Actions?: ActionResult[];
    ActionChanges?: number;
    ActionLoosened?: number;
  };
};
type ActionResult = {
  ID: string;
  Step: string;
  Tool: string;
  Args?: Record<string, unknown>;
  Count: number;
  BeforeDecision: string;
  AfterDecision: string;
  Before: { Reason: string };
  After: { Reason: string; CandidateGroups?: string[] };
  Expect?: string;
  Was?: string;
  Pass: boolean;
  Changed: boolean;
  Direction?: "looser" | "tighter" | "reassigned";
};
// What agents may do: each case is a tool call and the decision the rules
// make for it, before and after. Looser changes come first.
function AgentActions({ rows }: { rows: ActionResult[] }) {
  const rank = (a: ActionResult) =>
    !a.Pass ? 0 : a.Direction === "looser" ? 1 : a.Changed ? 2 : 3;
  const sorted = [...rows].sort((a, b) => rank(a) - rank(b));
  return (
    <div>
      <h2>Agent actions</h2>
      {sorted.map((a) => (
        <details key={a.ID}>
          <summary>
            <b>{a.Tool}</b> · {a.Step} ·{" "}
            <span className={!a.Pass || a.Direction === "looser" ? "bad" : ""}>
              {!a.Pass
                ? "Expected " + a.Expect + ", got " + a.AfterDecision
                : a.Changed
                  ? (a.Was || a.BeforeDecision) +
                    " → " +
                    a.AfterDecision +
                    " (" +
                    a.Direction +
                    ")"
                  : "Unchanged · " + a.AfterDecision}
            </span>
            {a.Count > 1 ? " · " + a.Count + " calls" : ""}
          </summary>
          {a.Args && <pre>{json(a.Args)}</pre>}
          <p>
            <small>Before</small> {a.BeforeDecision} · {a.Before.Reason}
          </p>
          <p>
            <small>After</small> {a.AfterDecision} · {a.After.Reason}
            {a.After.CandidateGroups?.length
              ? " · approvers " + a.After.CandidateGroups.join(", ")
              : ""}
          </p>
          {a.Was && (
            <p>
              <small>Production decided</small> {a.Was}
            </p>
          )}
        </details>
      ))}
    </div>
  );
}
type Analysis = {
  HTML: string;
  Dialect: string;
  Processes: string[];
  Inventory: Record<string, number>;
  CompileError: string;
  Findings: { Node: string; Line: number; Feature: string; Action: string }[];
  Nodes?: {
    ID: string;
    Name: string;
    Kind: string;
    Line: number;
    Status: "supported" | "needs-review" | "needs-change" | "unverified";
    Notes: Analysis["Findings"];
  }[];
};
function download(name: string, text: string) {
  const a = document.createElement("a");
  a.download = name;
  a.href = URL.createObjectURL(
    new Blob([text], {
      type: name.endsWith(".html") ? "text/html" : "application/json",
    }),
  );
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
}
const json = (v: unknown) => JSON.stringify(v, null, 2);
function Exports({ report, html }: { report: unknown; html: string }) {
  return (
    <div className="row">
      <strong>Export report</strong>
      <span className="spacer" />
      <button onClick={() => download("orvex.json", json(report))}>JSON</button>
      <button onClick={() => download("orvex.html", html)}>
        <Download />
        HTML
      </button>
    </div>
  );
}
function ComparisonView({ value }: { value: Comparison }) {
  const r = value.Report;
  const [filter, set] = useState("All");
  const [search, find] = useState("");
  const rows = (r.Cases ?? []).filter(
    (c) =>
      c.ID.toLowerCase().includes(search.toLowerCase()) &&
      (filter === "All" ||
        (filter === "Violations"
          ? c.After.Missing?.length
          : filter === "Mapping"
            ? c.MappingChanged
            : c.Changed)),
  );
  return (
    <>
      <div className="stats">
        {Object.entries({
          Cases: (r.Cases ?? []).length,
          Changed: r.Changed,
          Mapping: r.MappingChanges,
          ...(r.Actions?.length ? { "Agent actions": r.Actions.length } : {}),
          ...(r.ActionLoosened ? { Looser: r.ActionLoosened } : {}),
          Violations: r.Violations,
        }).map(([label, num]) => (
          <div key={label}>
            <span>{label}</span>
            <strong
              className={
                (label === "Violations" || label === "Looser") && num
                  ? "bad"
                  : ""
              }
            >
              {num}
            </strong>
          </div>
        ))}
      </div>
      <section>
        <Exports report={r} html={value.HTML} />
        <h2>{r.Status} · Coverage</h2>
        {r.Impacts?.filter((x) => x.explanation).map((x) => (
          <p key={x.id}>
            {x.explanation} {x.cases?.length || 0} affected cases
          </p>
        ))}
        {r.summary ? (
          <pre>{r.summary}</pre>
        ) : (
          Object.entries(r.Coverage ?? {}).map(([side, metrics]) => (
            <div key={side} className="row">
              <b>{side}</b>
              {Object.entries(metrics).map(([key, m]) => (
                <span key={key}>
                  {key} ·{" "}
                  {m.Total
                    ? m.Covered + "/" + m.Total + " (" + m.Percent + "%)"
                    : "n/a"}
                </span>
              ))}
            </div>
          ))
        )}
        {!!r.Differences?.length && (
          <details>
            <summary>{r.Differences.length} model differences</summary>
            {r.Differences.map((d, i) => (
              <div key={i}>
                <b>
                  {d.Step} · {d.Field}
                </b>
                <pre>
                  {json(d.Before)} → {json(d.After)}
                </pre>
              </div>
            ))}
          </details>
        )}
        {!!r.Actions?.length && <AgentActions rows={r.Actions} />}
        <div className="row">
          <h2>Test cases</h2>
          <span className="spacer" />
          <input
            type="search"
            placeholder="Search case ID"
            value={search}
            onChange={(e) => find(e.target.value)}
          />
          <select
            aria-label="Case filter"
            value={filter}
            onChange={(e) => set(e.target.value)}
          >
            {["All", "Changed", "Mapping", "Violations"].map((t) => (
              <option key={t}>{t}</option>
            ))}
          </select>
        </div>
        {!rows.length && <p className="note">No matching cases.</p>}
        {rows.map((c) => (
          <details key={c.ID}>
            <summary>
              <b>{c.ID}</b> ·{" "}
              <span className={c.After.Missing?.length ? "bad" : ""}>
                {c.After.Missing?.length
                  ? "Violation · " + c.After.Missing.join(", ")
                  : c.Changed
                    ? "Changed"
                    : "Unchanged"}
              </span>
              {c.MappingChanged ? " · Mapping changed" : ""}
            </summary>
            {c.Asserts?.map((a, i) => (
              <div className="row" key={i}>
                <strong className={a.pass ? "" : "bad"}>
                  {a.pass ? "PASS" : "FAIL"}
                </strong>
                <small>{a.version}</small>
                <code>{a.expr}</code>
                <span>{a.actual}</span>
              </div>
            ))}
            <div className="pairView">
              {(["Before", "After"] as const).map((side) => (
                <div key={side}>
                  <strong>{side}</strong>
                  <p>{c[side].Path?.join(" → ") ?? "Skipped"}</p>
                  <pre>{json(c[side])}</pre>
                </div>
              ))}
            </div>
          </details>
        ))}
        <details>
          <summary>Untested routes and static findings</summary>
          <pre>{json({ Untested: r.Untested, Findings: r.Findings })}</pre>
        </details>
      </section>
    </>
  );
}
function Assessment({ value }: { value: Analysis }) {
  const { HTML, ...report } = value;
  return (
    <section>
      <Exports report={report} html={HTML} />
      <div className="row">
        <h2>
          {value.Dialect} · {value.Processes.join(", ")}
        </h2>
        <strong className={value.CompileError ? "bad" : ""}>
          {value.CompileError
            ? "Blocked · " + value.CompileError
            : "Compiled locally"}
        </strong>
      </div>
      <p className="note">
        Static review only. Compare behavior on both engines before migrating.
      </p>
      {!!value.Nodes?.length && (
        <div className="scroll">
          <h3>Node compatibility</h3>
          <p className="note">
            Supported requires a successful model compile. Unverified nodes
            still need a successful compile.
          </p>
          <table>
            <thead>
              <tr>
                <th>Line</th>
                <th>Node</th>
                <th>Status</th>
                <th>Action</th>
              </tr>
            </thead>
            <tbody>
              {value.Nodes.map((node, index) => (
                <tr key={index}>
                  <td>{node.Line}</td>
                  <td>
                    {node.ID}
                    {node.Name && " · " + node.Name}
                    <br />
                    <small>{node.Kind}</small>
                  </td>
                  <td className={node.Status === "needs-change" ? "bad" : ""}>
                    {node.Status}
                  </td>
                  <td>
                    {node.Notes.map((note, i) => (
                      <p key={i}>
                        <b>{note.Feature}</b> (line {note.Line})<br />
                        {note.Action}
                      </p>
                    ))}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <h3>Feature inventory and review notes</h3>
      <div className="scroll">
        <table>
          <thead>
            <tr>
              <th>Line</th>
              <th>Element</th>
              <th>Feature</th>
              <th>Review action</th>
            </tr>
          </thead>
          <tbody>
            {value.Findings.map((f, i) => (
              <tr key={i}>
                <td>{f.Line}</td>
                <td>{f.Node}</td>
                <td>{f.Feature}</td>
                <td>{f.Action}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <details>
        <summary>Element inventory</summary>
        <pre>{json(value.Inventory)}</pre>
      </details>
    </section>
  );
}
function checkPrecision(_key: string, value: unknown) {
  if (typeof value === "number" && !Number.isSafeInteger(value))
    throw Error(
      "Use the Verify CLI for integers outside the browser's safe range.",
    );
  return value;
}

type RunSummary = {
  ID: string;
  Name: string;
  Actor: string;
  Created: string;
  Approved: boolean | null;
  Reviewer: string;
  Reviewed: string;
  Reason: string;
  Baseline: string;
  Violations: number;
  Changed: number;
  Coverage: Comparison["Report"]["Coverage"];
};
type Saved = RunSummary &
  Comparison & { Request: { Before: Source; After: Source; Suite: unknown } };
const runsPath = "/modeler/verify/runs";
function Verify({ offline }: { offline: boolean }) {
  const { api } = useContext(Session);
  const [migration, toggle] = useState(false);
  const [inputs, set] = useState<Source[]>(
    [before, after, suite, payment].map((Source, k) => ({
      Source,
      Format: [".yaml", ".yaml", ".json", ".bpmn"][k],
    })),
  );
  const [types, declare] = useState("{}");
  const [comparison, compare] = useState<Comparison>();
  const [analysis, analyze] = useState<Analysis>();
  const [error, fail] = useState(""),
    [busy, wait] = useState(false);
  const [name, rename] = useState("");
  const [baseline, pin] = useState("");
  const [history, list] = useState<RunSummary[]>([]);
  const [selected, select] = useState<Saved>();
  const [reason, explain] = useState("");
  async function action(fn: () => Promise<void>) {
    wait(true);
    fail("");
    try {
      await fn();
    } catch (e) {
      fail(String(e));
    } finally {
      wait(false);
    }
  }
  async function refreshHistory() {
    list((await api<RunSummary[]>(runsPath)) || []);
  }
  async function openRun(id: string, useBaseline = false) {
    const v = await api<Saved>(runsPath + "/" + id);
    const text = JSON.stringify(v.Request.Suite, checkPrecision, 2);
    clear();
    rename(v.Name);
    if (useBaseline) {
      pin(id);
      set([
        v.Request.After,
        inputs[1],
        { Format: ".json", Source: text },
        inputs[3],
      ]);
    } else {
      select(v);
      pin(v.Baseline);
      set([
        v.Request.Before,
        v.Request.After,
        { Format: ".json", Source: text },
        inputs[3],
      ]);
      compare(v);
    }
  }
  async function saveRun() {
    const id = await api<string>(runsPath, {
      Name: name,
      Baseline: baseline,
      Request: {
        Before: inputs[0],
        After: inputs[1],
        Suite: JSON.parse(inputs[2].Source, checkPrecision),
      },
    });
    await openRun(id);
    await refreshHistory();
  }
  async function review(approved: boolean) {
    if (!selected) return;
    await api(runsPath + "/" + selected.ID + "/review", {
      Approved: approved,
      Reason: reason,
    });
    await openRun(selected.ID);
    await refreshHistory();
  }
  function clear() {
    select(undefined);
    explain("");
    notify("");
    compare(undefined);
    analyze(undefined);
    fail("");
  }
  function update(k: number, v: Source) {
    if (k === 0) pin("");
    clear();
    set((old) => old.map((item, i) => (k === i ? v : item)));
  }
  const [generation, notify] = useState("");
  const [agentProcess, agent] = useState("");
  // Replace the suite with the agent actions production really saw.
  async function loadAgentReplay() {
    await action(async () => {
      const r = await api<{
        Version: number;
        Calls: number;
        Suite: unknown;
        Skipped?: string[];
      }>("/replay/actions?process=" + encodeURIComponent(agentProcess.trim()));
      update(2, { Source: json(r.Suite), Format: ".json" });
      notify(
        `Loaded ${r.Calls} recorded agent calls from version ${r.Version}` +
          (r.Skipped?.length ? ` · ${r.Skipped.length} skipped` : "") +
          `. Put the candidate rules in After and the rules now in production in Before.`,
      );
    });
  }
  async function generate() {
    clear();
    wait(true);
    try {
      const seed = JSON.parse(inputs[2].Source, checkPrecision);
      const proposal = await api<{ cases: unknown[]; unreachable: unknown[] }>(
        "/modeler/verify?suggest=1",
        { Before: inputs[0], After: inputs[1], Suite: seed },
      );
      download("suggestions.json", JSON.stringify(proposal, checkPrecision, 2));
      notify(
        `Downloaded ${proposal.cases.length} suggestions · ${proposal.unreachable.length} unresolved. Review before adding to your suite.`,
      );
    } catch (e) {
      fail(String(e));
    } finally {
      wait(false);
    }
  }
  async function run() {
    clear();
    wait(true);
    try {
      if (migration)
        analyze(
          await api<Analysis>("/modeler/analyze", {
            Source: inputs[3].Source,
            Types: JSON.parse(types),
          }),
        );
      else
        compare(
          await api<Comparison>("/modeler/verify?html=1", {
            Before: inputs[0],
            After: inputs[1],
            Suite: JSON.parse(inputs[2].Source, checkPrecision),
          }),
        );
    } catch (e) {
      fail(String(e));
    } finally {
      wait(false);
    }
  }
  return (
    <>
      <div className="title">
        <h1>Verify</h1>
        <span className="spacer" />
        <button className="cds--btn" disabled={busy} onClick={run}>
          <Play />
          {busy ? "Checking…" : migration ? "Analyze BPMN" : "Compare versions"}
        </button>
      </div>
      <section inert={busy}>
        <div className="tabs">
          {["Regression tests", "Camunda migration"].map((v, i) => (
            <button
              key={v}
              className={Number(migration) === i ? "current" : ""}
              onClick={() => {
                toggle(!!i);
                fail("");
              }}
            >
              {v}
            </button>
          ))}
        </div>
        <div className="sources">
          {(migration ? [3] : [0, 1, 2]).map((k) => {
            const v = inputs[k],
              title = ["Before", "After", "Suite JSON", "BPMN XML"][k];
            return (
              <div key={k}>
                <div className="sourceHead">
                  <strong>{title}</strong>
                  {k === 2 && (
                    <>
                      <input
                        type="text"
                        placeholder="Process"
                        aria-label="Process to replay agent actions from"
                        value={agentProcess}
                        onChange={(e) => agent(e.target.value)}
                      />
                      <button
                        disabled={busy || !agentProcess.trim()}
                        onClick={loadAgentReplay}
                      >
                        Replay agent actions
                      </button>
                    </>
                  )}
                  {k < 2 && (
                    <select
                      aria-label={title + " format"}
                      value={v.Format}
                      onChange={(e) =>
                        update(k, { ...v, Format: e.target.value })
                      }
                    >
                      {[".yaml", ".json", ".bpmn"].map((x) => (
                        <option key={x}>{x}</option>
                      ))}
                    </select>
                  )}
                  <label className="filePick">
                    Open file
                    <input
                      type="file"
                      accept={
                        k === 3
                          ? ".bpmn,.xml"
                          : k === 2
                            ? ".json"
                            : ".json,.bpmn,.xml,.yaml,.yml"
                      }
                      onChange={async (e) => {
                        const f = e.target.files?.[0];
                        e.target.value = "";
                        if (!f) return;
                        wait(true);
                        try {
                          update(k, {
                            Source: await f.text(),
                            Format: /\.json$/i.test(f.name)
                              ? ".json"
                              : /\.ya?ml$/i.test(f.name)
                                ? ".yaml"
                                : ".bpmn",
                          });
                        } catch (err) {
                          fail(String(err));
                        } finally {
                          wait(false);
                        }
                      }}
                    />
                  </label>
                </div>
                <textarea
                  aria-label={title}
                  spellCheck={false}
                  value={v.Source}
                  onChange={(e) => update(k, { ...v, Source: e.target.value })}
                />
              </div>
            );
          })}
        </div>
        {migration ? (
          <label className="row">
            External types (JSON)
            <input
              value={types}
              onChange={(e) => {
                clear();
                declare(e.target.value);
              }}
            />
          </label>
        ) : (
          <div className="row">
            <button disabled={busy} onClick={generate}>
              Suggest cases
            </button>
            <button
              disabled={busy}
              onClick={() => download("suite.json", inputs[2].Source)}
            >
              Download suite
            </button>
            <span className="note" role="status">
              {generation ||
                "Download proposed cases for edits and untested branches. Your suite stays unchanged."}
            </span>
          </div>
        )}
      </section>
      {!migration && !offline && (
        <section>
          <div className="row">
            <h2>Team verification</h2>
            <input
              placeholder="Suite name"
              aria-label="Suite name"
              value={name}
              disabled={busy}
              onChange={(e) => {
                rename(e.target.value);
                pin("");
                select(undefined);
              }}
            />
            <button
              disabled={busy || !name.trim()}
              onClick={() => action(saveRun)}
            >
              Run &amp; save version
            </button>
            <button disabled={busy} onClick={() => action(refreshHistory)}>
              Load history
            </button>
          </div>
          <p className="note">
            Saving stores both models, the suite and the report in this tenant.{" "}
            {baseline && "Approved baseline · " + baseline}
          </p>
          {!!history.length && (
            <div className="scroll">
              <table>
                <thead>
                  <tr>
                    {[
                      "Suite",
                      "Run by",
                      "Violations",
                      "Node coverage",
                      "Review",
                      "Actions",
                    ].map((h) => (
                      <th key={h}>{h}</th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {history.map((v) => (
                    <tr key={v.ID}>
                      <td>
                        {v.Name}
                        <br />
                        {timestamp(v.Created)}
                      </td>
                      <td>{v.Actor}</td>
                      <td>{v.Violations}</td>
                      <td>{v.Coverage.after.Nodes.Percent}%</td>
                      <td>
                        {v.Approved === null
                          ? "Pending"
                          : v.Approved
                            ? "Approved"
                            : "Rejected"}{" "}
                        {v.Reviewer}
                      </td>
                      <td>
                        <button
                          disabled={busy}
                          onClick={() => action(() => openRun(v.ID))}
                        >
                          Open
                        </button>
                        {v.Approved && (
                          <button
                            disabled={busy}
                            onClick={() => action(() => openRun(v.ID, true))}
                          >
                            Use baseline + suite
                          </button>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {selected && (
            <>
              <p>
                Saved run {selected.ID} · {selected.Actor} ·{" "}
                {timestamp(selected.Created)}
              </p>
              {selected.Approved === null ? (
                <div className="row">
                  <input
                    className="reason"
                    aria-label="Review reason"
                    placeholder="Reason for decision"
                    value={reason}
                    onChange={(e) => explain(e.target.value)}
                  />
                  <button
                    disabled={busy || !reason.trim() || !!selected.Violations}
                    onClick={() => action(() => review(true))}
                  >
                    Approve
                  </button>
                  <button
                    disabled={busy || !reason.trim()}
                    onClick={() => action(() => review(false))}
                  >
                    Reject
                  </button>
                </div>
              ) : (
                <p>
                  {selected.Approved ? "Approved" : "Rejected"} by{" "}
                  {selected.Reviewer} · {timestamp(selected.Reviewed)} ·{" "}
                  {selected.Reason}
                </p>
              )}
            </>
          )}
        </section>
      )}
      {error && (
        <p role="alert" className="bad">
          {error}
        </p>
      )}
      {migration
        ? analysis && <Assessment value={analysis} />
        : comparison && <ComparisonView value={comparison} />}
    </>
  );
}
type Release = {
  Environment: string;
  Revision: number;
  Version: number;
  Previous: number;
  At: string;
  Reason: string;
  Actor: string;
  Rollback: boolean;
};
const environments = ["dev", "staging", "production"];
function Deployments() {
  const { api } = useContext(Session);
  const [process, choose] = useState("Order"),
    [versions, list] = useState<number[]>([]),
    [history, show] = useState<Release[]>([]);
  const [version, pick] = useState(0),
    [reason, note] = useState(""),
    [message, say] = useState(""),
    [busy, wait] = useState(false),
    [tick, refresh] = useState(0);
  useEffect(() => {
    let live = true;
    wait(true);
    show([]);
    list([]);
    pick(0);
    const q = "?process=" + encodeURIComponent(process);
    Promise.allSettled([
      api<{ Version: number }[]>("/definitions" + q),
      api<Release[]>("/releases" + q),
    ])
      .then(([defs, rows]) => {
        if (live) {
          if (rows.status === "rejected") throw rows.reason;
          show(rows.value);
          if (defs.status === "rejected") {
            say(
              "Read-only history. Unable to load deployment candidates: " +
                String(defs.reason),
            );
            return;
          }
          list(defs.value.map((d) => d.Version));
          pick(defs.value[0]?.Version || 0);
        }
      })
      .catch((e) => {
        if (live) say(String(e));
      })
      .finally(() => {
        if (live) wait(false);
      });
    return () => {
      live = false;
    };
  }, [api, process, tick]);
  function head(env: string) {
    return history.find((r) => r.Environment === env);
  }
  async function publish(env: string, target: number, rollback: boolean) {
    if (
      !confirm(
        (rollback ? "Roll back " : "Publish ") +
          process +
          " v" +
          target +
          " → " +
          env +
          "?",
      )
    )
      return;
    wait(true);
    try {
      await api("/releases/" + env, {
        Process: process,
        Version: target,
        ExpectedRevision: head(env)?.Revision || 0,
        Reason: reason,
        Rollback: rollback,
      });
      note("");
      say("Published " + process + " v" + target + " to " + env);
    } catch (e) {
      say(String(e));
    } finally {
      refresh((x) => x + 1);
    }
  }
  return (
    <>
      <h1>Deployments</h1>
      <section>
        <form
          className="row"
          key={process}
          onSubmit={(e) => {
            e.preventDefault();
            const id = String(
              new FormData(e.currentTarget).get("process"),
            ).trim();
            if (id) {
              choose(id);
              refresh((t) => t + 1);
              say("");
              note("");
            }
          }}
        >
          <label>
            Process ID
            <input name="process" required defaultValue={process} />
          </label>
          <button disabled={busy}>Load versions</button>
        </form>
        <div className="row">
          <h2>{process}</h2>
          <label>
            Dev candidate
            <select
              aria-label="Dev candidate"
              value={version}
              onChange={(e) => pick(+e.target.value)}
            >
              {versions.map((v) => (
                <option key={v} value={v}>
                  v{v}
                </option>
              ))}
            </select>
          </label>
          <label className="reason">
            Reason
            <input
              maxLength={512}
              placeholder="Change request or rollback reason"
              value={reason}
              onChange={(e) => note(e.target.value)}
            />
          </label>
        </div>
        <p className="note">
          Channels share one tenant. Only starts through a release channel
          follow these versions. Staging and production require admin access.
        </p>
      </section>
      {message && (
        <p className="note" role="status">
          {message}
        </p>
      )}
      {!busy && !message && !versions.length && (
        <p className="note">
          No versions found. Deploy a definition in Modeler first.
        </p>
      )}
      <div className="channels">
        {environments.map((env, i) => {
          const active = head(env),
            target = i ? head(environments[i - 1])?.Version : version;
          return (
            <section key={env}>
              <h2>{env}</h2>
              <h1>{active ? "v" + active.Version : "Unpublished"}</h1>
              <p>
                {active
                  ? timestamp(active.At) + " · " + active.Actor
                  : "No active version"}
              </p>
              <button
                className="cds--btn"
                disabled={
                  busy ||
                  !versions.length ||
                  !reason.trim() ||
                  !target ||
                  target === active?.Version
                }
                onClick={() => publish(env, target!, false)}
              >
                <ArrowRight />
                {i ? "Promote" : "Publish"} {target ? "v" + target : ""}
              </button>
              {active?.Previous ? (
                <button
                  disabled={busy || !versions.length || !reason.trim()}
                  onClick={() => publish(env, active.Previous, true)}
                >
                  <Undo />
                  Rollback to v{active.Previous}
                </button>
              ) : null}
            </section>
          );
        })}
      </div>
      <section>
        <div className="row">
          <h2>Release history</h2>
        </div>
        <div className="scroll">
          <table>
            <thead>
              <tr>
                {[
                  "Time",
                  "Channel",
                  "Action",
                  "Version",
                  "Actor",
                  "Reason",
                ].map((k) => (
                  <th key={k}>{k}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {history.map((h) => (
                <tr key={h.Revision}>
                  <td>{timestamp(h.At)}</td>
                  <td>{h.Environment}</td>
                  <td>{h.Rollback ? "Rollback" : "Publish"}</td>
                  <td>v{h.Version}</td>
                  <td>{h.Actor}</td>
                  <td>{h.Reason}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>
    </>
  );
}
export default function ReleaseTools({
  verify,
  offline,
}: {
  verify: boolean;
  offline: boolean;
}) {
  return (
    <div className="releaseTools">
      {verify ? <Verify offline={offline} /> : <Deployments />}
    </div>
  );
}
