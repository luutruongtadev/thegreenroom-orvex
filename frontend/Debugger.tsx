import { useContext, useEffect, useState } from "react";
import { Session, useData, timestamp } from "./api";
import type { Snapshot } from "./types";
type Frame = Snapshot & { Decisions?: string[]; Branches?: unknown };
type Fixture = { Suite: unknown; Missing?: string[]; Warnings?: string[] };
const pretty = (v: unknown) => JSON.stringify(v, null, 2);
export default function Debugger({
  path,
  select,
}: {
  path: string;
  select: (f: Snapshot) => void;
}) {
  const { data, error } = useData<Frame[]>(path + "/history");
  const [index, set] = useState(0);
  const initial = data?.[0]?.Revision;
  useEffect(() => {
    if (data?.length) {
      set(0);
      select(data[0]);
    }
  }, [initial, path]);
  if (!data?.length)
    return <p className="note">{error || "Loading checkpoints…"}</p>;
  const frame = data[index] || data[0];
  function seek(k: number) {
    set(k);
    select(data![k]);
  }
  return (
    <div className="debugger">
      <div className="row">
        <button disabled={!index} onClick={() => seek(index - 1)}>
          ← Previous
        </button>
        <select
          aria-label="Checkpoint"
          value={index}
          onChange={(e) => seek(+e.target.value)}
        >
          {data.map((f, k) => (
            <option key={f.Revision} value={k}>
              r{f.Revision} · {f.Action} · {f.Handled || f.Step}
            </option>
          ))}
        </select>
        <button
          disabled={index >= data.length - 1}
          onClick={() => seek(index + 1)}
        >
          Next →
        </button>
        <small>
          {timestamp(frame.At)} · {frame.Status} · {frame.Actor}
        </small>
      </div>
      <Checkpoint
        key={frame.Revision}
        frame={frame}
        path={path}
        select={select}
      />
    </div>
  );
}
function Checkpoint({
  frame: f,
  path,
  select,
}: {
  frame: Frame;
  path: string;
  select: (f: Snapshot) => void;
}) {
  const { api } = useContext(Session);
  const { data: labels } = useData<Record<string, string>>(path + "/decisions");
  const [vars, setVars] = useState(pretty(f.Variables || {})),
    [output, setOutput] = useState("{}"),
    [step, pick] = useState(f.Waits?.[0]?.Step || "");
  const [preview, show] = useState<Frame>(),
    [message, say] = useState(""),
    [busy, wait] = useState(false);
  async function run(mode: string) {
    wait(true);
    say("");
    try {
      if (mode === "test") {
        const fixture = await api<Fixture>(path + "/fixture");
        const a = document.createElement("a");
        a.href = URL.createObjectURL(
          new Blob([pretty(fixture.Suite)], { type: "application/json" }),
        );
        a.download = f.ID + ".suite.json";
        a.click();
        setTimeout(() => URL.revokeObjectURL(a.href), 1000);
        say(
          [
            "Verify suite downloaded for the whole run.",
            ...(fixture.Warnings || []),
            ...(fixture.Missing || []).map((v) => "Supply output for " + v),
          ].join(" "),
        );
      } else if (mode === "replay") {
        const r = await api<{ verified: number }>(path + "/replay");
        say(
          r.verified + " routing transitions verified across the recorded run.",
        );
      } else {
        const p = await api<Frame>(path + "/fork", {
          Step: step,
          Revision: f.Revision,
          Variables: JSON.parse(vars),
          Output: step ? JSON.parse(output) : {},
          Timeout: mode === "timeout",
        });
        show(p);
        select(p);
      }
    } catch (e) {
      say(String(e));
    } finally {
      wait(false);
    }
  }
  function reset() {
    show(undefined);
    select(f);
    say("");
  }
  return (
    <>
      <p className="note">
        {f.Path.join(" → ")} {f.Failure && " · " + f.Failure}
      </p>
      {f.Decisions?.map((d, k) => (
        <p key={k}>{labels?.[d] || d}</p>
      ))}
      <div className="row">
        <button disabled={busy} onClick={() => run("replay")}>
          Replay history
        </button>
        <button disabled={busy} onClick={() => run("test")}>
          Export Verify suite
        </button>
      </div>
      <details>
        <summary>Recorded waits and local variables</summary>
        <pre>{pretty({ Waits: f.Waits, Branches: f.Branches })}</pre>
      </details>
      <fieldset disabled={busy} onChange={reset}>
        <legend>Sandbox · one transition, no writes or workers</legend>
        <div className="debugInputs">
          <label>
            Process variables
            <textarea
              readOnly={!f.Waits?.length && f.Revision !== 1}
              value={vars}
              onChange={(e) => setVars(e.target.value)}
            />
          </label>
          {step && (
            <label>
              Mock output
              <textarea
                value={output}
                onChange={(e) => setOutput(e.target.value)}
              />
            </label>
          )}
        </div>
        {f.Waits?.length || f.Revision === 1 ? (
          <div className="row">
            <select
              aria-label="Sandbox step"
              value={step}
              onChange={(e) => pick(e.target.value)}
            >
              {f.Revision === 1 && <option value="">Restart from input</option>}
              {f.Waits?.map((w) => (
                <option key={w.Step} value={w.Step}>
                  {w.Step} · {w.Status}
                </option>
              ))}
            </select>
            <button className="cds--btn" onClick={() => run("fork")}>
              Fork in sandbox
            </button>
            {f.Waits?.some(
              (w) => w.Step === step && "Deadline" in w && w.Deadline,
            ) && (
              <button onClick={() => run("timeout")}>
                Fire boundary timer
              </button>
            )}
            {preview && <button onClick={reset}>Return to checkpoint</button>}
          </div>
        ) : (
          <p>Terminal checkpoint. Select an earlier revision to fork.</p>
        )}
      </fieldset>
      {message && <p role="status">{message}</p>}
      {preview && (
        <div className="sandbox">
          <strong>Sandbox · {preview.Status}</strong>
          <p>{preview.Path.join(" → ")}</p>
          <pre>
            {pretty({
              Decisions: preview.Decisions?.map((d) => labels?.[d] || d),
              Variables: preview.Variables,
              Waits: preview.Waits,
            })}
          </pre>
        </div>
      )}
    </>
  );
}
