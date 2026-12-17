import { useContext, useEffect, useMemo, useRef, useState } from "react";
import { Session, timestamp } from "./api";
import type { Activity } from "./types";

const POLL_MS = 1500;
const KIND_LABEL: Record<string, string> = {
  model: "Model",
  tool: "Tool",
  file: "File",
  memory: "Memory",
  subagent: "Subagent",
  note: "Note",
  gate: "Gate",
};

const key = (a: Activity) => a.Step + "|" + a.Revision + "|" + a.ID;

// useActivities loads the agent activity of an instance and, while live,
// polls for changes after the last seq seen. Rows are merged by key, so an
// activity reported as running is replaced when it finishes.
export function useActivities(path: string, live: boolean, enabled = true) {
  const { api, refresh } = useContext(Session);
  const [rows, setRows] = useState<Record<string, Activity>>({});
  const [error, setError] = useState<string>();
  const seq = useRef(0);
  const running = useRef(false);
  useEffect(() => {
    seq.current = 0;
    running.current = false;
    setRows({});
    setError(undefined);
  }, [path]);
  useEffect(() => {
    if (!enabled) return;
    let active = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const poll = async () => {
      try {
        const changed = await api<Activity[]>(
          path + "/activities?after=" + seq.current,
        );
        if (!active) return;
        setError(undefined);
        if (changed.length) {
          seq.current = Math.max(seq.current, ...changed.map((a) => a.Seq));
          setRows((old) => {
            const next = { ...old };
            for (const a of changed) next[key(a)] = a;
            const stillRunning = Object.values(next).some(
              (a) => a.Status === "running",
            );
            // The worker completes the job only after its last activity is
            // sent, so reload the instance a little later, twice, for the
            // diagram to move on.
            if (running.current && !stillRunning) {
              setTimeout(refresh, 800);
              setTimeout(refresh, 2500);
            }
            running.current = stillRunning;
            return next;
          });
        }
      } catch (e) {
        if (active) setError(String(e));
      }
      if (active && (live || running.current))
        timer = setTimeout(poll, POLL_MS);
    };
    poll();
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [api, path, live, refresh, enabled]);
  return { activities: Object.values(rows), error };
}

type Attempt = {
  step: string;
  revision: number;
  rows: Activity[];
};

function attempts(all: Activity[]): Attempt[] {
  const groups = new Map<string, Attempt>();
  for (const a of all) {
    const k = a.Step + "|" + a.Revision;
    if (!groups.has(k))
      groups.set(k, { step: a.Step, revision: a.Revision, rows: [] });
    groups.get(k)!.rows.push(a);
  }
  return [...groups.values()].sort((a, b) => a.revision - b.revision);
}

const ms = (s?: string) => (s ? Date.parse(s) : Date.now());

const formatMs = (d: number) =>
  d < 1000 ? d + " ms" : (d / 1000).toFixed(d < 10000 ? 2 : 1) + " s";

const elapsed = (a: Activity, now: number) =>
  formatMs(Math.max(0, (a.Finished ? ms(a.Finished) : now) - ms(a.Started)));

const money = (micros: number) =>
  micros ? parseFloat((micros / 1e6).toFixed(4)).toString() : "0";

// order lists the activities depth first, children by start time. An
// activity whose parent is missing is shown at the top level.
function order(rows: Activity[]) {
  const ids = new Set(rows.map((a) => a.ID));
  const children = new Map<string, Activity[]>();
  for (const a of rows) {
    const p = a.Parent && ids.has(a.Parent) ? a.Parent : "";
    if (!children.has(p)) children.set(p, []);
    children.get(p)!.push(a);
  }
  for (const list of children.values())
    list.sort((a, b) => ms(a.Started) - ms(b.Started) || a.Seq - b.Seq);
  const out: { a: Activity; depth: number; leaf: boolean }[] = [];
  const walk = (parent: string, depth: number) => {
    for (const a of children.get(parent) || []) {
      out.push({ a, depth, leaf: !children.has(a.ID) });
      walk(a.ID, depth + 1);
    }
  };
  walk("", 0);
  return out;
}

type BudgetStatus = {
  Step: string;
  Revision: number;
  Limit: {
    Tokens?: number;
    CostMicros?: number;
    ToolCalls?: number;
    Seconds?: number;
  };
  Used: {
    Tokens: number;
    CostMicros: number;
    ToolCalls: number;
    Seconds: number;
  };
  Exceeded?: string;
};

// budgetText shows each limit of a step against what the attempt used.
function budgetText(b: BudgetStatus) {
  const parts: string[] = [];
  if (b.Limit.CostMicros)
    parts.push(
      "cost " + money(b.Used.CostMicros) + " / " + money(b.Limit.CostMicros),
    );
  if (b.Limit.Tokens)
    parts.push(
      "tokens " +
        b.Used.Tokens.toLocaleString() +
        " / " +
        b.Limit.Tokens.toLocaleString(),
    );
  if (b.Limit.ToolCalls)
    parts.push("tool calls " + b.Used.ToolCalls + " / " + b.Limit.ToolCalls);
  if (b.Limit.Seconds)
    parts.push("time " + b.Used.Seconds + " / " + b.Limit.Seconds + " s");
  return parts.join(" · ");
}

export default function AgentActivity({
  activities,
  error,
  step,
  onStep,
  path,
}: {
  activities: Activity[];
  error?: string;
  step: string;
  onStep: (step: string) => void;
  path?: string;
}) {
  const { api } = useContext(Session);
  const [budgets, setBudgets] = useState<BudgetStatus[]>([]);
  const all = useMemo(() => attempts(activities), [activities]);
  const steps = [...new Set(all.map((g) => g.step))];
  const current = steps.includes(step) ? step : steps[steps.length - 1];
  const tries = all.filter((g) => g.step === current);
  const [revision, setRevision] = useState<number>();
  const attempt =
    tries.find((g) => g.revision === revision) || tries[tries.length - 1];
  const [view, setView] = useState<"tree" | "waterfall">("tree");
  const [picked, pick] = useState("");
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>({});
  const open = attempt?.rows.some((a) => a.Status === "running");
  // The budget of the step moves with the activity, so reload it with it.
  useEffect(() => {
    if (!path) return;
    api<BudgetStatus[]>(path + "/budget")
      .then((b) => setBudgets(b || []))
      .catch(() => setBudgets([]));
  }, [path, activities.length, open]);
  const budget = budgets.find(
    (b) => b.Step === current && b.Revision === attempt?.revision,
  );
  // An attempt stopped for its budget may leave a span unfinished.
  const live = open && !budget?.Exceeded;
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    if (!live) return;
    const t = setInterval(() => setNow(Date.now()), 250);
    return () => clearInterval(t);
  }, [live]);
  if (!attempt)
    return error ? (
      <p role="alert">{error}</p>
    ) : (
      <p className="note">
        No agent activity recorded. Workers report it with worker.Start or the
        ReportActivity call.
      </p>
    );
  const rows = order(attempt.rows);
  const hidden = new Set<string>();
  const visible = rows.filter(({ a }) => {
    if ((a.Parent && hidden.has(a.Parent)) || (a.Parent && collapsed[a.Parent]))
      hidden.add(a.ID);
    return !hidden.has(a.ID);
  });
  const start = Math.min(...attempt.rows.map((a) => ms(a.Started)));
  const end = Math.max(
    ...attempt.rows.map((a) => (a.Finished ? ms(a.Finished) : now)),
  );
  const total = Math.max(1, end - start);
  const sum = (f: (a: Activity) => number) =>
    attempt.rows.reduce((t, a) => t + f(a), 0);
  const failed = attempt.rows.filter((a) => a.Status === "error").length;
  const counts = Object.entries(
    attempt.rows.reduce<Record<string, number>>((m, a) => {
      m[a.Kind] = (m[a.Kind] || 0) + 1;
      return m;
    }, {}),
  );
  const selected = attempt.rows.find((a) => a.ID === picked);
  return (
    <div className="agent">
      <div className="row agent-bar">
        {steps.length > 1 &&
          steps.map((s) => (
            <button
              key={s}
              className={s === current ? "current" : ""}
              onClick={() => {
                onStep(s);
                setRevision(undefined);
                pick("");
              }}
            >
              {s}
            </button>
          ))}
        {tries.length > 1 && (
          <select
            aria-label="Attempt"
            value={attempt.revision}
            onChange={(e) => {
              setRevision(Number(e.target.value));
              pick("");
            }}
          >
            {tries.map((g, n) => (
              <option key={g.revision} value={g.revision}>
                Attempt {n + 1} · r{g.revision}
              </option>
            ))}
          </select>
        )}
        <span className="spacer" />
        <div className="segmented" role="group" aria-label="View">
          {(["tree", "waterfall"] as const).map((v) => (
            <button
              key={v}
              className={view === v ? "current" : ""}
              onClick={() => setView(v)}
            >
              {v === "tree" ? "Tree" : "Waterfall"}
            </button>
          ))}
        </div>
      </div>
      <p className="agent-summary">
        <strong>{current}</strong>
        {live ? (
          <span className="live">● Live</span>
        ) : (
          <span>{formatMs(end - start)}</span>
        )}
        <span>
          {sum((a) => a.InputTokens || 0).toLocaleString()} in ·{" "}
          {sum((a) => a.OutputTokens || 0).toLocaleString()} out tokens
        </span>
        <span>Cost {money(sum((a) => a.CostMicros || 0))}</span>
        {counts.map(([k, n]) => (
          <span key={k} className={"kind kind-" + k}>
            {n} {KIND_LABEL[k] || k}
          </span>
        ))}
        {failed > 0 && <span className="failed">{failed} failed</span>}
        {budget && (
          <span className={budget.Exceeded ? "failed" : ""}>
            Budget · {budgetText(budget)}
            {budget.Exceeded ? " · stopped: " + budget.Exceeded : ""}
          </span>
        )}
      </p>
      {error && <p role="alert">{error}</p>}
      <div className="agent-body">
        <div className={"agent-rows " + view} role="tree">
          {visible.map(({ a, depth, leaf }) => {
            const width = Math.max(
              0.6,
              (((a.Finished ? ms(a.Finished) : now) - ms(a.Started)) / total) *
                100,
            );
            // Keep short final bars inside the track.
            const left = Math.min(
              ((ms(a.Started) - start) / total) * 100,
              100 - width,
            );
            return (
              <div
                key={a.ID}
                role="treeitem"
                aria-expanded={leaf ? undefined : !collapsed[a.ID]}
                aria-selected={picked === a.ID}
                className={
                  "agent-row " + a.Status + (picked === a.ID ? " picked" : "")
                }
                onClick={() => pick(a.ID)}
              >
                <span
                  className="agent-name"
                  style={{ paddingLeft: depth * 18 + "px" }}
                >
                  {leaf ? (
                    <i className="twisty" />
                  ) : (
                    <button
                      className="twisty"
                      aria-label={collapsed[a.ID] ? "Expand" : "Collapse"}
                      onClick={(e) => {
                        e.stopPropagation();
                        setCollapsed({
                          ...collapsed,
                          [a.ID]: !collapsed[a.ID],
                        });
                      }}
                    >
                      {collapsed[a.ID] ? "▸" : "▾"}
                    </button>
                  )}
                  <b className={"kind kind-" + a.Kind}>
                    {KIND_LABEL[a.Kind] || a.Kind}
                  </b>
                  {a.Name}
                </span>
                {view === "tree" ? (
                  <>
                    <span className="agent-status">
                      {a.Status === "running"
                        ? "running"
                        : a.Status === "error"
                          ? "✕ " + (a.Error || "error")
                          : "✓"}
                    </span>
                    <span className="agent-num">{elapsed(a, now)}</span>
                    <span className="agent-num">
                      {a.InputTokens || a.OutputTokens
                        ? (a.InputTokens || 0) + (a.OutputTokens || 0) + " tok"
                        : ""}
                    </span>
                  </>
                ) : (
                  <span className="agent-track">
                    <i
                      className={"agent-fill kind-" + a.Kind}
                      style={{ left: left + "%", width: width + "%" }}
                      title={elapsed(a, now)}
                    />
                  </span>
                )}
              </div>
            );
          })}
        </div>
        <aside className="agent-detail">
          {selected ? (
            <Detail a={selected} now={now} />
          ) : (
            <p className="note">Select an activity to see its details.</p>
          )}
        </aside>
      </div>
    </div>
  );
}

function Detail({ a, now }: { a: Activity; now: number }) {
  return (
    <>
      <h3>
        <b className={"kind kind-" + a.Kind}>{KIND_LABEL[a.Kind] || a.Kind}</b>{" "}
        {a.Name}
      </h3>
      <dl>
        <dt>Status</dt>
        <dd>{a.Status}</dd>
        {a.Error && (
          <>
            <dt>Error</dt>
            <dd className="failed">{a.Error}</dd>
          </>
        )}
        <dt>Started</dt>
        <dd>{timestamp(a.Started)}</dd>
        <dt>Duration</dt>
        <dd>{elapsed(a, now)}</dd>
        {(a.InputTokens || a.OutputTokens) && (
          <>
            <dt>Tokens</dt>
            <dd>
              {a.InputTokens || 0} in · {a.OutputTokens || 0} out
            </dd>
          </>
        )}
        {a.CostMicros ? (
          <>
            <dt>Cost</dt>
            <dd>{money(a.CostMicros)}</dd>
          </>
        ) : null}
        {Object.entries(a.Attributes || {}).map(([k, v]) => (
          <div key={k} className="pair">
            <dt>{k}</dt>
            <dd>
              <code>{typeof v === "string" ? v : JSON.stringify(v)}</code>
            </dd>
          </div>
        ))}
      </dl>
      {a.Input !== undefined || a.Output !== undefined ? (
        <>
          {a.Input !== undefined && (
            <>
              <h4>Input</h4>
              <pre>{JSON.stringify(a.Input, null, 2)}</pre>
            </>
          )}
          {a.Output !== undefined && (
            <>
              <h4>Output</h4>
              <pre>{JSON.stringify(a.Output, null, 2)}</pre>
            </>
          )}
        </>
      ) : (
        <p className="note">
          Input and output are not stored. Start the engine with
          ORVEX_CAPTURE_AGENT_CONTENT=1 to keep them.
        </p>
      )}
    </>
  );
}
