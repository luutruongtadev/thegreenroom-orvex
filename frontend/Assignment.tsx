import { useContext, useState } from "react";
import Button from "@carbon/react/es/components/Button";
import { Session } from "./api";
import { candidates, permissions, type Assignment, type Me } from "./types";

// Claim, release and reassign controls for one user task.
export function AssignmentBar({
  path,
  task,
  me,
  onChange,
}: {
  path: string;
  task: Assignment;
  me?: Me;
  onChange: (message: string) => void;
}) {
  const { api, refresh } = useContext(Session);
  const [target, setTarget] = useState("");
  const [busy, setBusy] = useState(false);
  const can = permissions(task, me);
  const pool = candidates(task);
  async function send(action: string, assignee = "") {
    setBusy(true);
    try {
      await api(path + "/" + action, {
        Step: task.Step,
        Revision: task.Revision,
        Assignee: assignee,
      });
      onChange(
        action === "claim"
          ? "Task claimed"
          : action === "unclaim"
            ? "Task returned to candidates"
            : "Task assigned to " + assignee,
      );
      setTarget("");
      refresh();
    } catch (e) {
      onChange(
        String(e).includes("stale")
          ? "The task changed meanwhile. Reload and try again."
          : String(e),
      );
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="assignment">
      <span>
        <strong>{task.Step}</strong> ·{" "}
        {task.Assignee
          ? can.mine
            ? "Assigned to you"
            : "Assigned to " + task.Assignee
          : "Unassigned"}
        {pool.length > 0 && <small>Candidates: {pool.join(", ")}</small>}
      </span>
      {can.claim && (
        <Button size="sm" disabled={busy} onClick={() => send("claim")}>
          Claim
        </Button>
      )}
      {can.release && (
        <Button
          size="sm"
          kind="secondary"
          disabled={busy}
          onClick={() => send("unclaim")}
        >
          Release
        </Button>
      )}
      {can.assign && (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (target.trim()) send("assign", target.trim());
          }}
        >
          <input
            aria-label={"Reassign " + task.Step}
            placeholder="Subject"
            value={target}
            onChange={(e) => setTarget(e.target.value)}
          />
          <Button
            size="sm"
            kind="tertiary"
            type="submit"
            disabled={busy || !target.trim()}
          >
            Reassign
          </Button>
        </form>
      )}
    </div>
  );
}
