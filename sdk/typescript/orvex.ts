// Fetch client. No automatic retries on writes.
export type Environment = "dev" | "staging" | "production";
export interface Version {
  Process: string;
  Version: number;
}
export interface Release {
  Revision: number;
  Version: number;
  Previous: number;
  Actor: string;
  Environment: Environment;
  Reason: string;
  At: string;
  Rollback: boolean;
}
export interface Task extends Version {
  ID: string;
  Step: string;
  Revision: number;
  Status: string;
  Variables: Record<string, unknown>;
}
export class OrvexError extends Error {
  constructor(
    public status: number,
    message: string,
  ) {
    super(message);
  }
}
export class Orvex {
  private base: string;
  constructor(
    origin: string,
    tenant: string,
    private token: () => Promise<string> | string = () => "",
  ) {
    const url = new URL(origin);
    if (
      !/^https?:$/.test(url.protocol) ||
      url.username ||
      url.password ||
      url.search ||
      url.hash ||
      url.pathname !== "/" ||
      !/^[a-zA-Z0-9_-]{1,64}$/.test(tenant)
    )
      throw Error("Invalid origin or tenant");
    this.base = url.origin + "/api/v1/tenants/" + tenant;
  }
  private async request<T>(path: string, body?: unknown): Promise<T> {
    const jwt = await this.token();
    const res = await fetch(this.base + path, {
      method: body === undefined ? "GET" : "POST",
      redirect: "error",
      credentials: "omit",
      headers: {
        "Content-Type": "application/json",
        ...(jwt ? { Authorization: "Bearer " + jwt } : {}),
      },
      body: JSON.stringify(body),
      signal: AbortSignal.timeout(20000),
    });
    const value = await res.json();
    if (!res.ok)
      throw new OrvexError(res.status, value.error || res.statusText);
    return value;
  }
  deploy(
    Format: ".yaml" | ".json" | ".bpmn",
    Source: string,
    Types: Record<string, string> = {},
  ) {
    return this.request<Version>("/definitions", { Format, Source, Types });
  }
  versions(process: string) {
    return this.request<Version[]>(
      "/definitions?process=" + encodeURIComponent(process),
    );
  }
  releases(process: string) {
    return this.request<Release[]>(
      "/releases?process=" + encodeURIComponent(process),
    );
  }
  publish(
    env: Environment,
    version: Version,
    ExpectedRevision: number,
    Reason: string,
    Rollback = false,
  ) {
    return this.request<Release>("/releases/" + env, {
      Process: version.Process,
      Version: version.Version,
      ExpectedRevision,
      Reason,
      Rollback,
    });
  }
  start(
    env: Environment,
    Process: string,
    BusinessKey: string,
    Variables: Record<string, unknown> = {},
  ) {
    return this.request<Task>("/releases/" + env + "/start", {
      Process,
      BusinessKey,
      Variables,
    });
  }
  tasks() {
    return this.request<Task[]>("/tasks");
  }
  complete(task: Task, Output: Record<string, unknown> = {}) {
    return this.request<Omit<Task, "Variables">>(
      "/instances/" + encodeURIComponent(task.ID) + "/complete",
      { Step: task.Step, Revision: task.Revision, Output },
    );
  }
}
