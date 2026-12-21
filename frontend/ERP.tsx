import { useState } from "react";
import {
  OrvexInbox,
  OrvexModeler,
  OrvexOperations,
  type Deployment,
} from "../sdk/react";
import { client } from "./api";
import "./erp.css";

export default function ERP() {
  const tenant = new URLSearchParams(location.search).get("tenant") || "demo";
  const [token, setToken] = useState(""),
    [secret, setSecret] = useState(""),
    [view, setView] = useState("Inbox");
  const [deployment, setDeployment] = useState<Deployment>(),
    [id, setID] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  if (!/^[a-zA-Z0-9_-]{1,64}$/.test(tenant)) return <p>Invalid tenant</p>;
  const props = { tenant, token: () => token, accent: "#006b56" };
  async function submit() {
    setBusy(true);
    setError("");
    try {
      const api = client(tenant, token);
      const dep =
        deployment ??
        (await api<Deployment>("/definitions", {
          Format: ".yaml",
          Source:
            "apiVersion: orvex/v1\nkind: Workflow\nmetadata: {id: PurchaseRequest}\nspec:\n  start: Review\n  steps:\n    Review: {type: human, name: Approve purchase, next: Done}\n    Done: {type: end}\n",
        }));
      setDeployment(dep);
      const run = await api<{ ID: string }>("/instances", {
        ...dep,
        BusinessKey: "PO-" + crypto.randomUUID(),
        Variables: {},
      });
      setID(run.ID);
      setView("Operations");
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="erp">
      <header>
        <strong>Fieldstone · Purchasing</strong>
        <span>{tenant}</span>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            setToken(secret);
            setSecret("");
            setDeployment(undefined);
            setID("");
            setError("");
          }}
        >
          <input
            type="password"
            value={secret}
            placeholder="Access token"
            aria-label="Access token"
            autoComplete="off"
            onChange={(e) => setSecret(e.target.value)}
          />
          <button>Connect</button>
        </form>
      </header>
      <section>
        <div>
          <small>Procurement workspace</small>
          <h1>Purchase requests</h1>
        </div>
        <button className="primary" onClick={submit} disabled={busy}>
          New demo request
        </button>
      </section>
      <nav>
        {["Inbox", "Operations", "Modeler"].map((name) => (
          <button
            key={name}
            aria-pressed={view === name}
            onClick={() => setView(name)}
          >
            {name}
          </button>
        ))}
      </nav>
      {error && <p role="alert">{error}</p>}
      <div key={token} className="surface">
        {view === "Modeler" ? (
          <OrvexModeler
            {...props}
            onDeploy={() => {
              setID("");
              setView("Operations");
            }}
          />
        ) : view === "Inbox" ? (
          <OrvexInbox {...props} />
        ) : (
          <OrvexOperations {...props} instanceId={id} />
        )}
      </div>
    </div>
  );
}
