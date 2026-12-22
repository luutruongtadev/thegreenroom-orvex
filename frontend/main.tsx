import Debugger from "./Debugger";
import AgentActivity, { useActivities } from "./AgentActivity";
import { ApprovalPanel, approvalKey } from "./Approvals";
import Lineage from "./Lineage";
import { AssignmentBar } from "./Assignment";
import {
  lazy,
  Suspense,
  useEffect,
  useMemo,
  useState,
  useContext,
} from "react";
import { createRoot } from "react-dom/client";
import Button from "@carbon/react/es/components/Button";
import {
  Activity,
  CheckmarkFilled,
  WarningAltFilled,
  Flow,
  Search,
  ChevronRight,
  Renew as Refresh,
  UserAvatar,
  ArrowLeft,
  ArrowRight,
  Close,
  Diagram as FlowIcon,
} from "@carbon/icons-react";
const Diagram = lazy(() =>
  import("./Diagram").then((m) => ({ default: m.Diagram })),
);
import {
  aggregate,
  type AgentAction,
  candidates,
  permissions,
  type Me,
  type Detail,
  type Overview,
  type Process,
  type Run,
  type Snapshot,
} from "./types";
import {
  hostFrame,
  client,
  navigate,
  Session,
  timestamp,
  duration,
  useData,
} from "./api";
import "./style.css";

const query = () => new URLSearchParams(location.search);
const statuses: Record<string, string> = {
  active: "Active",
  human: "Awaiting approval",
  job: "Job ready",
  timer: "Timer",
  message: "Awaiting message",
  incident: "Incident",
  retry: "Retry",
  completed: "Completed",
  cancelled: "Cancelled",
};
function Status({ value }: { value: string }) {
  return <span className={"status " + value}>{statuses[value] || value}</span>;
}
function Feedback({ error }: { error?: string }) {
  return (
    <p className="feedback" role="status">
      {error || "Loading…"}
    </p>
  );
}
const ReleaseTools = lazy(() => import("./ReleaseTools"));
const Modeler = lazy(() => import("./Modeler"));
type Tenant = { Offline?: boolean; ID: string; Name: string; Locked: boolean };
function App() {
  const [jwt, setJWT] = useState(""),
    [access, setAccess] = useState(false);
  const [tenants, setTenants] = useState<Tenant[]>([]),
    [error, setError] = useState("");
  const [params, setParams] = useState(query);
  const [tick, setTick] = useState(0),
    [seconds, setSeconds] = useState(0);
  const tenant =
    tenants.find((t) => t.ID === params.get("tenant"))?.ID ||
    (!hostFrame && tenants[0]?.ID) ||
    "";
  const verify = location.pathname === "/verify";
  const deploy = location.pathname === "/deployments";
  const modeler = location.pathname === "/modeler" || tenants[0]?.Offline;
  const inbox = !modeler && location.pathname !== "/";
  const session = useMemo(
    () => ({
      api: client(tenant, jwt),
      tenant,
      refresh: () => setTick((x) => x + 1),
    }),
    [tenant, jwt],
  );
  useEffect(() => {
    let active = true;
    client(
      "",
      jwt,
    )<{ Tenants: Tenant[] }>("")
      .then((r) => {
        if (!active) return;
        const list = r.Tenants.filter((t) => !t.Locked);
        setTenants(list);
        setError(
          hostFrame && !list.some((t) => t.ID === params.get("tenant"))
            ? "Tenant unavailable"
            : list.length
              ? ""
              : "No active tenants. Open Tenants to manage access.",
        );
      })
      .catch((e) => {
        if (active)
          setError(e.message + " · Connect with your API token under Access.");
      });
    return () => {
      active = false;
    };
  }, [jwt]);
  useEffect(() => {
    const sync = () => setParams(query());
    window.addEventListener("popstate", sync);
    return () => window.removeEventListener("popstate", sync);
  }, []);
  useEffect(() => {
    if (!seconds) return;
    const id = setInterval(() => {
      if (!document.hidden) session.refresh();
    }, 1000 * seconds);
    return () => clearInterval(id);
  }, [seconds, session]);
  const id = params.get("id"),
    version = Number(params.get("version"));
  return (
    <>
      {!hostFrame && !tenants[0]?.Offline && (
        <header>
          <b>
            <svg
              width="28"
              height="28"
              viewBox="0 0 28 28"
              fill="none"
              strokeWidth="5"
            >
              <path stroke="#5197ff" d="M14 3 25 9v10l-11 6" />
              <path stroke="#67decb" d="M14 25 3 19V9l11-6" />
            </svg>
            Orvex
          </b>
          <nav>
            {[
              "Operations",
              "Inbox",
              "Modeler",
              "Verify",
              "Deployments",
              "Tenants",
            ].map((label, k) => (
              <a
                key={label}
                className={
                  k === (verify ? 3 : deploy ? 4 : modeler ? 2 : Number(inbox))
                    ? "current"
                    : ""
                }
                href={
                  [
                    "/",
                    "/inbox",
                    "/modeler",
                    "/verify",
                    "/deployments",
                    "/admin",
                  ][k] +
                  "?tenant=" +
                  encodeURIComponent(tenant)
                }
              >
                {label}
              </a>
            ))}
          </nav>
          <select
            aria-label="Tenant"
            value={tenant}
            onChange={(e) => {
              if (modeler) {
                location.assign(
                  "/modeler?tenant=" + encodeURIComponent(e.target.value),
                );
                return;
              }
              history.pushState(
                null,
                "",
                location.pathname +
                  "?tenant=" +
                  encodeURIComponent(e.target.value),
              );
              setParams(query());
            }}
          >
            {tenants.map((t) => (
              <option key={t.ID} value={t.ID}>
                {t.Name}
              </option>
            ))}
          </select>
          <button onClick={() => setAccess(!access)}>
            <UserAvatar size={18} />
            Access
          </button>
        </header>
      )}
      {access && (
        <form
          className="access"
          onSubmit={(e) => {
            e.preventDefault();
            const v = String(new FormData(e.currentTarget).get("jwt"));
            if (v !== jwt) {
              setTenants([]);
              setJWT(v);
            }
            setAccess(false);
          }}
        >
          <input
            name="jwt"
            type="password"
            placeholder="API access token"
            autoComplete="off"
          />
          <Button type="submit" size="sm">
            Connect
          </Button>
        </form>
      )}
      <main>
        {error && <Feedback error={error} />}
        {tenant && (
          <Session.Provider key={tenant} value={{ ...session, tick }}>
            {verify || (deploy && !tenants[0]?.Offline) ? (
              <Suspense fallback={<p>Loading…</p>}>
                <ReleaseTools verify={verify} offline={!!tenants[0]?.Offline} />
              </Suspense>
            ) : modeler ? (
              <Suspense fallback={<p>Loading Modeler…</p>}>
                <Modeler offline={!!tenants[0]?.Offline} />
              </Suspense>
            ) : (
              <>
                <div className="bar">
                  <div className="crumb">
                    {inbox ? (
                      "Task inbox"
                    ) : (
                      <>
                        <button onClick={() => navigate({})}>Operations</button>
                        {!!version && (
                          <>
                            <ChevronRight />
                            <button onClick={() => navigate({ version })}>
                              Process overview
                            </button>
                          </>
                        )}
                        {id && (
                          <>
                            <ChevronRight />
                            Instance
                          </>
                        )}
                      </>
                    )}
                  </div>
                  {!inbox && (
                    <select
                      aria-label="Auto refresh"
                      value={seconds}
                      onChange={(e) => setSeconds(+e.target.value)}
                    >
                      {[0, 10, 30, 60].map((n) => (
                        <option key={n} value={n}>
                          {n ? "Every " + n + "s" : "Manual refresh"}
                        </option>
                      ))}
                    </select>
                  )}
                  <button onClick={session.refresh}>
                    <Refresh />
                    Refresh
                  </button>
                </div>
                {inbox ? (
                  <Inbox />
                ) : id ? (
                  <Instance key={id} id={id} />
                ) : version ? (
                  <ProcessPage key={version} version={version} />
                ) : (
                  <Dashboard />
                )}
              </>
            )}
          </Session.Provider>
        )}
      </main>
    </>
  );
}

function Dashboard() {
  const { data, error } = useData<Process[]>("/processes");
  const trend =
    useData<{ Day: string; Started: number; Completed: number }[]>("/trend");
  const [search, setSearch] = useState("");
  const [expanded, setExpanded] = useState(false);
  if (!data) return <Feedback error={error} />;
  const groups = new Map<string, Process[]>();
  for (const item of data) {
    const versions = groups.get(item.Process) || [];
    versions.push(item);
    groups.set(item.Process, versions);
  }
  const names = [...groups.keys()];
  const sum = (list: Process[], key: "Active" | "Incidents" | "Completed") =>
    list.reduce((n, p) => n + p[key], 0);
  const total = [
    names.length,
    sum(data, "Active"),
    sum(data, "Incidents"),
    sum(data, "Completed"),
  ];
  const max = Math.max(
    1,
    ...(trend.data || []).map((d) => Math.max(d.Started, d.Completed)),
  );
  return (
    <>
      <h1>Operations overview</h1>
      <div className="stats">
        {["Processes", "Active instances", "Incidents", "Completed"].map(
          (label, k) => {
            const Icon = [Flow, Activity, WarningAltFilled, CheckmarkFilled][k];
            return (
              <div key={label}>
                <Icon size={21} />
                <span>{label}</span>
                <strong>{total[k].toLocaleString()}</strong>
              </div>
            );
          },
        )}
      </div>
      <section className="trend">
        <div className="row">
          <h2>Instance activity</h2>
          <small>Last 7 days · UTC</small>
          <div className="spacer" />
          <span>Started</span>
          <span>Completed</span>
        </div>
        {trend.data ? (
          <div className="chart">
            {trend.data.map((d) => (
              <div key={d.Day}>
                {[d.Started, d.Completed].map((n, k) => (
                  <i
                    key={k}
                    style={{ height: (n / max) * 82 }}
                    title={String(n)}
                  >
                    {n || ""}
                  </i>
                ))}
                <small>{d.Day.slice(5)}</small>
              </div>
            ))}
          </div>
        ) : (
          <Feedback error={trend.error} />
        )}
      </section>
      <section>
        <div className="row">
          <h2>Processes</h2>
          <div className="spacer" />
          <label>
            <input
              type="checkbox"
              checked={expanded}
              onChange={(e) => setExpanded(e.target.checked)}
            />{" "}
            Show all versions
          </label>
          <SearchBox value={search} set={setSearch} />
        </div>
        <div className="scroll">
          <table>
            <thead>
              <tr>
                {[
                  "Process",
                  "Version",
                  "Active",
                  "Incidents",
                  "Completed",
                  "",
                ].map((s) => (
                  <th key={s}>{s}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {names
                .filter((n) => n.toLowerCase().includes(search.toLowerCase()))
                .map((name) => {
                  const rows = groups.get(name)!;
                  return (expanded ? rows : rows.slice(0, 1)).map((p) => {
                    const group = expanded ? [p] : rows;
                    return (
                      <tr
                        key={p.Version}
                        onClick={() => navigate({ version: p.Version })}
                      >
                        <td>
                          <button className="link">
                            <FlowIcon />
                            {name}
                          </button>
                        </td>
                        <td>
                          {expanded
                            ? "v" + p.Version
                            : rows.length + " · Latest v" + p.Version}
                        </td>
                        <td>{sum(group, "Active")}</td>
                        <td className={sum(group, "Incidents") ? "bad" : ""}>
                          {sum(group, "Incidents")}
                        </td>
                        <td>{sum(group, "Completed")}</td>
                        <td>
                          <ChevronRight />
                        </td>
                      </tr>
                    );
                  });
                })}
            </tbody>
          </table>
        </div>
        {!expanded && (
          <p className="note">
            Counts include all versions. Select a process to open its latest
            version.
          </p>
        )}
      </section>
    </>
  );
}
function SearchBox({
  set,
  value,
}: {
  set: (s: string) => void;
  value: string;
}) {
  return (
    <label className="search">
      <Search />
      <input
        placeholder="Search"
        type="search"
        value={value}
        onChange={(e) => set(e.target.value)}
      />
    </label>
  );
}

function ProcessPage({ version }: { version: number }) {
  const { data, error } = useData<Overview>("/processes/" + version);
  const processes = useData<Process[]>("/processes");
  const [node, setNode] = useState(query().get("node") || ""),
    [status, setStatus] = useState(query().get("status") || ""),
    [q, setQ] = useState(""),
    [offset, setOffset] = useState(0);
  const page = useData<{ Total: number; Items: Run[] }>(
    "/processes/" +
      version +
      "/instances?" +
      new URLSearchParams({ node, status, q, offset: String(offset) }),
  );
  const p = processes.data?.find((p) => p.Version === version);
  const select = (id: string) => {
    setNode(node === id ? "" : id);
    setOffset(0);
    setStatus("");
    setQ("");
  };
  if (!data || !p) return <Feedback error={error || processes.error} />;
  const count = page.data?.Total || 0;
  return (
    <>
      <div className="title">
        <h1>{p.Process}</h1>
        <select
          aria-label="Process version"
          value={version}
          onChange={(e) => navigate({ version: +e.target.value })}
        >
          {processes.data
            ?.filter((a) => a.Process === p.Process)
            .map((a) => (
              <option key={a.Version} value={a.Version}>
                Version {a.Version}
              </option>
            ))}
        </select>
        <span className="spacer" />
        <Status value="active" /> {p.Active} <Status value="incident" />{" "}
        {p.Incidents}
      </div>
      <section>
        <Suspense fallback={<p className="note">Loading diagram…</p>}>
          <Diagram
            graph={data}
            counts={data.Counts}
            selected={node}
            onSelect={select}
          />
        </Suspense>
      </section>
      <section>
        <div className="row">
          <h2>Instances {page.data && "· " + count}</h2>
          {node && (
            <button className="chip" onClick={() => select(node)}>
              {node}
              <Close />
            </button>
          )}
          <span className="spacer" />
          <select
            aria-label="Status"
            value={status}
            onChange={(e) => {
              setStatus(e.target.value);
              setOffset(0);
            }}
          >
            <option value="">All statuses</option>
            {Object.entries(statuses).map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </select>
          <SearchBox
            value={q}
            set={(v) => {
              setQ(v);
              setOffset(0);
            }}
          />
        </div>
        {page.data ? (
          <>
            <div className="scroll">
              <table>
                <thead>
                  <tr>
                    {[
                      "Business key",
                      "Status",
                      "Token position",
                      "Started",
                      "Duration",
                      "",
                    ].map((s) => (
                      <th key={s}>{s}</th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {page.data.Items.map((i) => (
                    <tr
                      key={i.ID}
                      onClick={() =>
                        navigate({ id: i.ID, version, node, status })
                      }
                    >
                      <td>
                        <button className="link">{i.BusinessKey}</button>
                      </td>
                      <td>
                        <Status value={i.Status} />
                      </td>
                      <td>{i.Tokens.map((t) => t.NodeID).join(", ") || "—"}</td>
                      <td>{timestamp(i.Started)}</td>
                      <td>
                        {duration(
                          i.Started,
                          i.Tokens.length
                            ? new Date().toISOString()
                            : i.Updated,
                        )}
                      </td>
                      <td>
                        <ChevronRight />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            {!count && (
              <p className="note">No instances match these filters.</p>
            )}
            {(offset > 0 || count > 25) && (
              <div className="row">
                <button
                  disabled={!offset}
                  onClick={() => setOffset(offset - 25)}
                >
                  <ArrowLeft />
                  Previous
                </button>
                <button
                  disabled={offset + 25 >= count}
                  onClick={() => setOffset(offset + 25)}
                >
                  Next
                  <ArrowRight />
                </button>
              </div>
            )}
          </>
        ) : (
          <Feedback error={page.error} />
        )}
      </section>
    </>
  );
}

function Instance({
  id,
  inbox = false,
  task,
}: {
  id: string;
  inbox?: boolean;
  task?: string;
}) {
  const { tenant, api, refresh } = useContext(Session);
  const path = "/instances/" + encodeURIComponent(id);
  const [checkpoint, view] = useState<Snapshot>();
  const [submitted, submit] = useState(false);
  const { data, error } = useData<Detail>(
    path + "/diagram" + (task ? "?step=" + encodeURIComponent(task) : ""),
    submitted,
  );
  const [step, pick] = useState(""),
    [tab, setTab] = useState("Variables"),
    [message, setMessage] = useState(""),
    [busy, setBusy] = useState(false);
  const [fields, setFields] = useState<Record<string, string>>({});
  const [output, setOutput] = useState("{}");
  const { data: me } = useData<Me>("/me");
  // Agent activity loads before the instance and keeps polling while the
  // instance can still change.
  const ended = ["completed", "cancelled"].includes(
    data?.Instance.Status || "",
  );
  const agent = useActivities(path, !!data && !ended, !inbox);
  const agentSteps = new Set(agent.activities.map((a) => a.Step));
  if (!data) return <Feedback error={error} />;
  const historic =
    tab === "Debugger" && checkpoint?.Process === data.Instance.Process
      ? checkpoint
      : undefined;
  const displayTokens = historic
    ? (historic.Waits || []).map((w) => ({
        ID: w.Step,
        NodeID: w.Step.split("#")[0],
        Status: w.Status,
      }))
    : data.Tokens;
  const i = data.Instance;
  const supervised = inbox
    ? []
    : (i.Waits || []).filter((w) => w.Status === "human");
  const selected = data.Nodes.find((n) => n.ID === step);
  // A step where an agent ran opens its activity; others open details.
  const choose = (s: string) => {
    pick(s);
    setTab(!inbox && agentSteps.has(s) ? "Agent" : "Details");
  };
  const tabs = inbox
    ? ["Variables", "Details", "Path"]
    : [
        "Variables",
        "Lineage",
        "Details",
        "Path",
        ...(agentSteps.size ? ["Agent"] : []),
        "Timeline",
        "Debugger",
        "Jobs",
        "Incidents",
      ];
  async function action(type: string) {
    setBusy(true);
    try {
      if (type === "replay") {
        const result = await api<{ verified: number }>(path + "/replay");
        setMessage(result.verified + " transitions verified");
      } else {
        const body =
          type === "complete"
            ? i.Form
              ? Object.fromEntries(
                  Object.entries(i.Form).map(([k, t]) => {
                    const v = fields[k];
                    if (!v?.trim()) throw Error(k + " is required");
                    if (
                      t === "int" &&
                      (!/^-?\d+$/.test(v) || !Number.isSafeInteger(Number(v)))
                    )
                      throw Error(k + " requires a safe integer");
                    if (t === "number" && !Number.isFinite(Number(v)))
                      throw Error(k + " requires a number");
                    return [
                      k,
                      t === "int" || t === "number"
                        ? Number(v)
                        : t === "bool"
                          ? v === "true"
                          : v,
                    ];
                  }),
                )
              : JSON.parse(output)
            : {};
        if (!body || Array.isArray(body) || typeof body !== "object")
          throw Error("Output must be a JSON object");
        await api(path + "/" + type, {
          Revision: i.Revision,
          Step: i.Step,
          Output: body,
        });
        if (inbox) submit(true);
        refresh();
      }
    } catch (e) {
      setMessage(String(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <div className="title">
        <h1>{i.BusinessKey}</h1>
        <Status value={i.Status} />
        <span className="spacer" />
        {inbox ? null : (
          <>
            <button
              className="link"
              onClick={() => navigate({ version: i.Version })}
            >
              {i.Process} · v{i.Version}
            </button>
            {i.Parent && (
              <button
                className="link"
                title={"Called by " + i.Parent.Step}
                onClick={() => navigate({ id: i.Parent!.ID })}
              >
                ↑ Calling instance
              </button>
            )}
            {(i.Waits || [])
              .filter((w) => w.Status === "call" && w.Correlation)
              .slice(0, 20)
              .map((w) => (
                <button
                  key={w.Step}
                  className="link"
                  title="Called instance"
                  onClick={() => navigate({ id: w.Correlation })}
                >
                  ↓ {w.Step}
                </button>
              ))}
            {data.Tokens.some((t) => t.Status === "human") && (
              <a href={"/inbox?" + new URLSearchParams({ tenant, id })}>
                Open in Inbox ↗
              </a>
            )}
            <button onClick={() => action("replay")} disabled={busy}>
              Replay
            </button>
            {i.Status === "incident" && (
              <Button
                size="sm"
                disabled={busy}
                onClick={() => action("resolve")}
              >
                Retry job
              </Button>
            )}
          </>
        )}
      </div>
      {message && <p role="status">{message}</p>}
      {me?.Supervisor &&
        supervised.map((w) => (
          <AssignmentBar
            key={w.Step + ":" + w.Revision}
            path={path}
            task={w}
            me={me}
            onChange={setMessage}
          />
        ))}
      <section className="inspect">
        <aside>
          <h3>
            {historic
              ? historic.Action === "sandbox"
                ? "Sandbox"
                : "Revision " + historic.Revision
              : "Flow nodes"}
          </h3>
          {data.Nodes.map((n) => {
            const tokens = displayTokens.filter((t) => t.NodeID === n.ID);
            return (
              <button
                key={n.ID}
                className={step === n.ID ? "picked" : ""}
                onClick={() => choose(n.ID)}
              >
                <i
                  className={
                    tokens.some((t) => t.Status === "incident")
                      ? "red"
                      : tokens.length
                        ? "blue"
                        : (historic?.Path || i.Path).includes(n.ID)
                          ? "green"
                          : ""
                  }
                />
                {n.Name || (n.ID === "__start" ? "Start" : n.ID)}
                <span className="spacer" />
                {tokens.length > 0 && <b>{tokens.length}</b>}
              </button>
            );
          })}
        </aside>
        <Suspense fallback={<p className="note">Loading diagram…</p>}>
          <Diagram
            graph={data}
            counts={aggregate(displayTokens)}
            path={historic?.Path || i.Path}
            selected={step}
            onSelect={choose}
          />
        </Suspense>
      </section>
      <section>
        <div className="tabs">
          {tabs.map((k) => (
            <button
              key={k}
              className={tab === k ? "current" : ""}
              onClick={() => {
                view(undefined);
                setTab(k);
              }}
            >
              {k}
            </button>
          ))}
        </div>
        {tab === "Debugger" && !inbox && (
          <Debugger key={path} path={path} select={view} />
        )}
        {tab === "Lineage" && !inbox && <Lineage path={path} />}
        {tab === "Agent" && !inbox && (
          <AgentActivity
            path={path}
            activities={agent.activities}
            error={agent.error}
            step={step}
            onStep={pick}
          />
        )}
        {tab === "Variables" && (
          <>
            <div className="scroll">
              <table>
                <thead>
                  <tr>
                    <th>Name</th>
                    <th>Type</th>
                    <th>Value</th>
                  </tr>
                </thead>
                <tbody>
                  {Object.entries(i.Variables).map(([k, v]) => (
                    <tr key={k}>
                      <td>{k}</td>
                      <td>
                        {Array.isArray(v)
                          ? "array"
                          : typeof v === "number"
                            ? Number.isInteger(v)
                              ? "integer"
                              : "number"
                            : typeof v}
                      </td>
                      <td>
                        <code>{JSON.stringify(v)}</code>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            {!Object.keys(i.Variables).length && (
              <p className="note">No variables recorded.</p>
            )}
          </>
        )}
        {tab === "Details" && (
          <dl>
            <dt>Instance ID</dt>
            <dd>{i.ID}</dd>
            <dt>Version</dt>
            <dd>
              {i.Process} · {i.Version}
            </dd>
            <dt>Tokens</dt>
            <dd>
              {data.Tokens.map((t) => t.NodeID + " · " + t.Status).join(", ") ||
                "None"}
            </dd>
            {selected && (
              <>
                <dt>Selected node</dt>
                <dd>
                  {selected.ID} · {selected.Kind}
                </dd>
                <dt>Outgoing</dt>
                <dd>{selected.Next?.join(", ") || "—"}</dd>
              </>
            )}
            <dt>Last update</dt>
            <dd>
              {timestamp(i.At)} · Revision {i.Revision}
            </dd>
            {i.Due && (
              <>
                <dt>Due</dt>
                <dd>{timestamp(i.Due)}</dd>
              </>
            )}
          </dl>
        )}
        {tab === "Path" && (
          <div className="row">
            {i.Path.map((s, k) => (
              <button key={k} onClick={() => choose(s)}>
                {k + 1}. {s}
              </button>
            ))}
          </div>
        )}
        {!inbox && ["Timeline", "Jobs", "Incidents"].includes(tab) && (
          <Timeline path={path} tab={tab} />
        )}
        {inbox && i.Status === "human" && (
          <AssignmentBar
            key={i.Step + ":" + i.Revision}
            path={path}
            task={i}
            me={me}
            onChange={setMessage}
          />
        )}
        {inbox && i.Status === "human" && (
          <div className="row">
            {i.Form ? (
              <>
                {Object.entries(i.Form).map(([k, t]) => (
                  <label key={k}>
                    {k}
                    {t === "bool" ? (
                      <select
                        value={fields[k] || ""}
                        onChange={(e) =>
                          setFields({ ...fields, [k]: e.target.value })
                        }
                      >
                        <option value="">Choose…</option>
                        <option value="true">Yes</option>
                        <option value="false">No</option>
                      </select>
                    ) : (
                      <input
                        type={t === "int" || t === "number" ? "number" : "text"}
                        step={t === "number" ? "any" : undefined}
                        required
                        value={fields[k] || ""}
                        onChange={(e) =>
                          setFields({ ...fields, [k]: e.target.value })
                        }
                      />
                    )}
                  </label>
                ))}
              </>
            ) : (
              <details>
                <summary>Output variables</summary>
                <textarea
                  aria-label="Output"
                  value={output}
                  onChange={(e) => setOutput(e.target.value)}
                />
              </details>
            )}
            <span className="spacer" />
            <Button
              disabled={busy || submitted || !permissions(i, me).complete}
              onClick={() => action("complete")}
            >
              Complete task
            </Button>
          </div>
        )}
      </section>
    </>
  );
}
function Timeline({ path, tab }: { path: string; tab: string }) {
  const { data, error } = useData<Snapshot[]>(path + "/history");
  if (!data) return <Feedback error={error} />;
  const events = data.filter(
    (h) =>
      tab === "Timeline" ||
      (tab === "Jobs"
        ? h.Worker
        : h.Status === "incident" || h.Action === "resolve"),
  );
  return events.length ? (
    <div className="timeline">
      {events.map((h) => (
        <div key={h.Revision}>
          <small>{timestamp(h.At)}</small>
          <strong>
            r{h.Revision} · {h.Action}
          </strong>
          <span>
            {h.Handled || h.Step} {h.Worker && " / " + h.Worker}
            {["claim", "assign"].includes(h.Action) &&
              h.Assignee &&
              " → " + h.Assignee}
          </span>
          <Status value={h.Status} />
          <small>
            {h.Actor} {h.Failure}{" "}
            {h.MaxAttempts > 0 &&
              h.Failures + " / " + h.MaxAttempts + " failures"}{" "}
            {h.Due && "Due " + timestamp(h.Due)}
          </small>
        </div>
      ))}
    </div>
  ) : (
    <p className="note">No matching events.</p>
  );
}
function Inbox() {
  const { data, error } = useData<Snapshot[]>("/tasks");
  const { data: me } = useData<Me>("/me");
  // Actions agents wait on, for the approvals this user may decide.
  const { data: approvals } = useData<AgentAction[]>("/actions");
  const [q, set] = useState(""),
    [view, setView] = useState("all"),
    [selected, select] = useState(query().get("id"));
  if (!data) return <Feedback error={error} />;
  const rows = data.filter(
    (i) =>
      (view === "all" ||
        (view === "mine"
          ? !!i.Assignee && i.Assignee === me?.Subject
          : !i.Assignee)) &&
      [i.BusinessKey, i.Step, i.Process, i.Assignee, ...candidates(i)]
        .join(" ")
        .toLowerCase()
        .includes(q.toLowerCase()),
  );
  const waiting = (approvals || []).filter((a) =>
    [a.BusinessKey, a.Tool, a.Step, a.Process]
      .join(" ")
      .toLowerCase()
      .includes(q.toLowerCase()),
  );
  const approval = waiting.find((a) => approvalKey(a) === selected);
  const active = approval
    ? undefined
    : rows.find((i) => i.ID + ":" + i.Step === selected || i.ID === selected) ||
      (waiting.length ? undefined : rows[0]);
  return (
    <div className="inbox">
      <section>
        <div className="row">
          <h2>Tasks · {rows.length}</h2>
          <SearchBox value={q} set={set} />
        </div>
        <div className="row taskView" role="group" aria-label="Task filter">
          {[
            ["all", "All"],
            ["mine", "Assigned to me"],
            ["open", "Unassigned"],
          ].map(([k, label]) => (
            <button
              key={k}
              className={view === k ? "picked" : ""}
              aria-pressed={view === k}
              onClick={() => setView(k)}
            >
              {label}
            </button>
          ))}
        </div>
        {waiting.length > 0 && (
          <>
            <h3 className="approvals-head">
              Agent approvals · {waiting.length}
            </h3>
            {waiting.map((a) => (
              <button
                key={approvalKey(a)}
                className={"approval-item" + (approval === a ? " picked" : "")}
                onClick={() => select(approvalKey(a))}
              >
                <small>
                  {a.Process} · v{a.Version} · {a.Step}
                </small>
                <strong>{a.BusinessKey}</strong>
                <span>
                  <b className="kind kind-gate">Gate</b> {a.Tool}
                </span>
              </button>
            ))}
            <h3 className="approvals-head">Tasks</h3>
          </>
        )}
        {rows.map((i) => (
          <button
            key={i.ID + ":" + i.Step}
            className={active === i ? "picked" : ""}
            onClick={() => select(i.ID + ":" + i.Step)}
          >
            <small>
              {i.Process} · v{i.Version}
            </small>
            <strong>{i.BusinessKey}</strong>
            {i.Step} ·{" "}
            {i.Assignee
              ? i.Assignee === me?.Subject
                ? "You"
                : i.Assignee
              : candidates(i).length
                ? "Open · " + candidates(i).join(", ")
                : "Open"}
          </button>
        ))}
      </section>
      <article>
        {approval ? (
          <ApprovalPanel key={approvalKey(approval)} action={approval} />
        ) : active ? (
          <Instance
            key={active.ID + ":" + active.Step}
            id={active.ID}
            task={active.Step}
            inbox
          />
        ) : (
          <p className="note">No pending tasks match.</p>
        )}
      </article>
    </div>
  );
}
const ERP = lazy(() => import("./ERP"));
createRoot(document.getElementById("root")!).render(
  location.pathname === "/erp" ? (
    <Suspense fallback={<p>Loading…</p>}>
      <ERP />
    </Suspense>
  ) : (
    <App />
  ),
);
