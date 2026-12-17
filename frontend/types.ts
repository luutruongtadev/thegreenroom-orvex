export type Token = { ID: string; NodeID: string; Status: string };
export type NodeInfo = {
  ID: string;
  Name: string;
  Kind: string;
  Next: string[] | null;
};
export type Counts = { NodeID: string; Active: number; Incidents: number };
export type Process = {
  Process: string;
  Version: number;
  Active: number;
  Completed: number;
  Incidents: number;
  Cancelled: number;
};
export type Point = { X: number; Y: number };
export type Layout = {
  Shapes: { ID: string; Bounds: Point & { Width: number; Height: number } }[];
  Edges: { ID: string; Points: Point[] }[];
  Flows: { Source: string; Target: string; ID: string }[];
};
export type Graph = { Nodes: NodeInfo[]; Layout: Layout | null };
export type Overview = Graph & { Counts: Counts[] };
export type Run = {
  ID: string;
  BusinessKey: string;
  Status: string;
  Revision: number;
  Updated: string;
  Started: string;
  Tokens: Token[];
};
export type Snapshot = {
  Form?: Record<string, string>;
  Assignee?: string;
  Handled?: string;
  ID: string;
  Process: string;
  Version: number;
  BusinessKey: string;
  Status: string;
  Step: string;
  Revision: number;
  Variables: Record<string, unknown>;
  At: string;
  Due: string | null;
  Worker: string;
  Failure: string;
  Failures: number;
  MaxAttempts: number;
  Actor: string;
  Action: string;
  Path: string[];
};
export type Detail = Graph & { Instance: Snapshot; Tokens: Token[] };
export function aggregate(tokens: Token[]) {
  const counts = new Map<string, Counts>();
  for (const t of tokens) {
    const c = counts.get(t.NodeID) ?? {
      NodeID: t.NodeID,
      Active: 0,
      Incidents: 0,
    };
    c.Active++;
    if (t.Status === "incident") c.Incidents++;
    counts.set(t.NodeID, c);
  }
  return [...counts.values()];
}
