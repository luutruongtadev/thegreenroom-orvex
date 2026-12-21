export type Token = { ID: string; NodeID: string; Status: string };
export type NodeInfo = {
  ID: string;
  Name: string;
  Kind: string;
  Next: string[] | null;
  AttachedTo?: string;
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
export type Assignment = {
  Step: string;
  Status: string;
  Revision: number;
  Assignee?: string;
  CandidateGroups?: string[] | null;
  CandidateUsers?: string[] | null;
  Claimed?: boolean;
  Correlation?: string;
};
export type Me = {
  Subject: string;
  Roles: string[] | null;
  Groups: string[] | null;
  Supervisor: boolean;
};
export type Snapshot = {
  Form?: Record<string, string>;
  Assignee?: string;
  CandidateGroups?: string[] | null;
  CandidateUsers?: string[] | null;
  Claimed?: boolean;
  Waits?: Assignment[] | null;
  Parent?: { ID: string; Step: string };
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
export function candidates(a: Assignment) {
  return [...(a.CandidateGroups || []), ...(a.CandidateUsers || [])];
}
// Mirrors the engine: owners act, pooled or claimed tasks can be released,
// and supervisors may release or reassign any user task.
export function permissions(a: Assignment, me?: Me) {
  const mine = !!me && !!a.Assignee && a.Assignee === me.Subject;
  const pool = candidates(a).length > 0;
  return {
    mine,
    claim: !!me?.Subject && !a.Assignee,
    release: !!a.Assignee && (a.Claimed || pool) && (mine || !!me?.Supervisor),
    assign: mine || !!me?.Supervisor,
    complete: !a.Assignee || mine,
  };
}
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

// One agent activity inside a job attempt, from /instances/:id/activities.
export type Activity = {
  ID: string;
  Parent?: string;
  Kind: string;
  Name: string;
  Status: "running" | "ok" | "error";
  Started: string;
  Finished?: string;
  InputTokens?: number;
  OutputTokens?: number;
  CostMicros?: number;
  Attributes?: Record<string, unknown>;
  Error?: string;
  Input?: unknown;
  Output?: unknown;
  Step: string;
  Revision: number;
  Seq: number;
};

// An action an agent asked to take, from /actions and /instances/:id/actions.
export type AgentAction = {
  ID: string;
  BusinessKey: string;
  Process: string;
  Version: number;
  Step: string;
  Key: string;
  Tool: string;
  Activity: string;
  Args: Record<string, unknown> | null;
  Revision: number;
  Rule: number;
  Status: "allowed" | "denied" | "pending" | "approved" | "rejected";
  Reason: string;
  CandidateGroups: string[] | null;
  CandidateUsers: string[] | null;
  Requested: string;
  Decided?: string;
  Decider: string;
  Note: string;
};
