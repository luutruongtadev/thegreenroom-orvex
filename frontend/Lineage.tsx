import { useState } from "react";
import { useData, timestamp } from "./api";
import type { Snapshot } from "./types";

function fields(
  data: Record<string, unknown>,
  prefix = "",
): Map<string, string> {
  const result = new Map<string, string>();
  for (const [key, v] of Object.entries(data || {})) {
    const name = prefix + key;
    if (
      v &&
      typeof v === "object" &&
      !Array.isArray(v) &&
      Object.keys(v).length
    ) {
      for (const [k, value] of fields(v as Record<string, unknown>, name + "."))
        result.set(k, value);
    } else result.set(name, JSON.stringify(v));
  }
  return result;
}
export default function Lineage({ path }: { path: string }) {
  const { data, error } = useData<Snapshot[]>(path + "/history");
  const [filter, set] = useState("");
  if (!data) return <p className="note">{error || "Loading history…"}</p>;
  let before = new Map<string, string>();
  const changes = data.flatMap((h) => {
    const after = fields(h.Variables);
    const rows = [...new Set([...before.keys(), ...after.keys()])]
      .filter(
        (k) =>
          before.get(k) !== after.get(k) &&
          k.toLowerCase().includes(filter.toLowerCase()),
      )
      .map((k) => ({ h, k, old: before.get(k), value: after.get(k) }));
    before = after;
    return rows;
  });
  return (
    <>
      <div className="row">
        <input
          placeholder="Filter variable path"
          value={filter}
          onChange={(e) => set(e.target.value)}
        />
        {changes.length} changes
      </div>
      <div className="scroll">
        <table>
          <thead>
            <tr>
              {[
                "Revision",
                "Task",
                "Variable",
                "Before",
                "After",
                "Actor",
                "Time",
              ].map((k) => (
                <th key={k}>{k}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {changes.map(({ h, k, old, value }) => (
              <tr key={h.Revision + ":" + k}>
                <td>r{h.Revision}</td>
                <td>
                  {h.Action === "start"
                    ? "Start"
                    : h.Handled || data[h.Revision - 2]?.Step}
                </td>
                <td>{k}</td>
                <td>
                  <code>{old ?? "—"}</code>
                </td>
                <td>
                  <code>{value ?? "—"}</code>
                </td>
                <td>{h.Actor || "—"}</td>
                <td>{timestamp(h.At)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}
