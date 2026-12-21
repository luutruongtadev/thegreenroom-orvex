import { useContext, useState } from "react";
import { Session, timestamp } from "./api";
import type { AgentAction } from "./types";

export const approvalKey = (a: AgentAction) =>
  "action:" + a.ID + ":" + a.Step + ":" + a.Key;

// ApprovalPanel lets a candidate approve or reject an action an agent is
// waiting on. The agent resumes as soon as the decision is saved.
export function ApprovalPanel({ action }: { action: AgentAction }) {
  const { api, refresh } = useContext(Session);
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const decide = async (approve: boolean) => {
    if (!reason.trim()) {
      setMessage("Write a reason. It is recorded with your decision.");
      return;
    }
    setBusy(true);
    try {
      await api(
        "/instances/" +
          encodeURIComponent(action.ID) +
          "/actions/" +
          encodeURIComponent(action.Step) +
          "/" +
          encodeURIComponent(action.Key),
        { Approve: approve, Reason: reason },
      );
      refresh();
    } catch (e) {
      setMessage(String(e));
      setBusy(false);
    }
  };
  const args = Object.entries(action.Args || {});
  return (
    <div className="approval">
      <div className="title">
        <h1>
          <b className="kind kind-gate">Gate</b> {action.Tool}
        </h1>
        <span className="spacer" />
        <a
          href={
            "/?" +
            new URLSearchParams({
              tenant: new URLSearchParams(location.search).get("tenant") || "",
              id: action.ID,
            })
          }
        >
          {action.BusinessKey} ↗
        </a>
      </div>
      <p className="note">
        An agent working on <strong>{action.Step}</strong> of {action.Process} ·
        v{action.Version} is waiting for this decision. {action.Reason}.
      </p>
      <h3>Arguments</h3>
      {args.length ? (
        <table>
          <tbody>
            {args.map(([k, v]) => (
              <tr key={k}>
                <th>{k}</th>
                <td>
                  <code>
                    {typeof v === "number"
                      ? v.toLocaleString()
                      : typeof v === "string"
                        ? v
                        : JSON.stringify(v)}
                  </code>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      ) : (
        <p className="note">No arguments.</p>
      )}
      <dl>
        <dt>Requested</dt>
        <dd>{timestamp(action.Requested)}</dd>
        <dt>Candidates</dt>
        <dd>
          {[
            ...(action.CandidateGroups || []),
            ...(action.CandidateUsers || []),
          ].join(", ")}
        </dd>
      </dl>
      <label>
        Reason
        <textarea
          value={reason}
          onChange={(e) => setReason(e.target.value)}
          placeholder="Why you approve or reject"
        />
      </label>
      {message && <p role="alert">{message}</p>}
      <div className="row">
        <span className="spacer" />
        <button disabled={busy} onClick={() => decide(false)}>
          Reject
        </button>
        <button
          className="primary"
          disabled={busy}
          onClick={() => decide(true)}
        >
          Approve
        </button>
      </div>
    </div>
  );
}
