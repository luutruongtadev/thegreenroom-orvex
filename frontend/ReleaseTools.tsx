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
  Before: Trace;
  After: Trace;
  Changed: boolean;
  MappingChanged: boolean;
};
type Comparison = {
  HTML: string;
  Report: {
    Changed: number;
    Violations: number;
    MappingChanges: number;
    Cases: Result[];
    Untested: Record<string, string[]>;
    Findings: unknown[];
  };
};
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
  const rows = r.Cases.filter(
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
          Cases: r.Cases.length,
          Changed: r.Changed,
          Mapping: r.MappingChanges,
          Violations: r.Violations,
        }).map(([label, num]) => (
          <div key={label}>
            <span>{label}</span>
            <strong className={label === "Violations" && num ? "bad" : ""}>
              {num}
            </strong>
          </div>
        ))}
      </div>
      <section>
        <Exports report={r} html={value.HTML} />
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
            <div className="pairView">
              {(["Before", "After"] as const).map((side) => (
                <div key={side}>
                  <strong>{side}</strong>
                  <p>{c[side].Path.join(" → ")}</p>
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

function Verify() {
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
  function clear() {
    notify("");
    compare(undefined);
    analyze(undefined);
    fail("");
  }
  function update(k: number, v: Source) {
    clear();
    set((old) => old.map((item, i) => (k === i ? v : item)));
  }
  const [generation, notify] = useState("");
  async function generate() {
    clear();
    wait(true);
    try {
      const seed = JSON.parse(inputs[2].Source, checkPrecision);
      const expanded = await api<{ Cases: unknown[] }>(
        "/modeler/verify?generate=1",
        {
          Before: inputs[0],
          After: inputs[1],
          Suite: seed,
        },
      );
      const source = JSON.stringify(expanded, checkPrecision, 2);
      const count =
        expanded.Cases.length - (seed.Cases ?? seed.cases ?? []).length;
      update(2, { Format: ".json", Source: source });
      notify(
        count
          ? `Added ${count} boundary cases. Review the suite before comparing.`
          : "All detected boundary cases are already in the suite.",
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
            Suite: JSON.parse(inputs[2].Source),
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
              Generate boundary cases
            </button>
            <button
              disabled={busy}
              onClick={() => download("suite.json", inputs[2].Source)}
            >
              Download suite
            </button>
            <span className="note" role="status">
              {generation ||
                "Use the first case as a template and vary one integer at a time."}
            </span>
          </div>
        )}
      </section>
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
export default function ReleaseTools({ verify }: { verify: boolean }) {
  return (
    <div className="releaseTools">{verify ? <Verify /> : <Deployments />}</div>
  );
}
