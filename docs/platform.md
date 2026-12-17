# Embedded Platform — Phase 5

## Local walkthrough

With DATABASE_URL set to a dedicated PostgreSQL database, run the following from the repository root. Development mode grants all roles in all tenants. Use it only on a trusted local machine.

```sh
npm ci --ignore-scripts
npm run build
go build -o orvex ./cmd/orvex
export ORVEX_DEV=1
export ORVEX_POLICIES='{"demo":{"Approval":"Manager","Workers":["pay"]}}'
./orvex engine
```

Open http://127.0.0.1:8788/designer. Keep the Manager approval, deploy, start the new version and complete the task at /inbox. Return to Designer and open Versions, load the previous source and deploy again to publish a copy. Change Manager to another ID and deployment should fail. Create another tenant in the [Operations Console](tenants.md) and switch to it in the workspace.

The visual builder creates linear JSON with human, job and timer steps. Generate JSON before editing the source. Editing the visual steps replaces the source draft. Loading a historical version populates the source editor only. Use that editor for existing YAML, JSON or BPMN, including choices. The demo starts workflows with empty input. Use the SDK for typed inputs.

## Authentication and roles

The engine refuses startup without an explicit development opt-in or both OIDC settings. For an authenticated environment unset ORVEX_DEV and configure ORVEX_ISSUER as the HTTPS discovery issuer and ORVEX_AUDIENCE as a dedicated API audience. Use TLS in front of Gin. The host handles sign-in, refresh and logout. Supply a signed JWT access token as Authorization Bearer. Use an audience distinct from all sign-in client IDs. The verifier checks the issuer, signature, audience and expiry. Configure the provider to issue trusted claims similar to these.

```json
{"sub":"user-42","tenant":"acme","roles":["designer","starter","approver"]}
```

Tenant users, including tenant admins, must match the token tenant. Host-configured [platform administrators](tenants.md) manage the registry across tenants. Explicit membership overrides replace token roles within a tenant. Denied access returns 403. Missing or invalid tokens return 401. The console and demo shells are public. They can accept a token in memory for local testing. Keep secrets out of query strings. The engine records the subject on instance history for authenticated transitions. Automated transitions have no user subject.

| Role | Tenant permissions |
|---|---|
| designer | Publish, list versions and read definition source |
| starter | Start an explicit version |
| approver | List and complete any human task in this tenant |
| worker | Claim, heartbeat, fail or complete leased jobs |
| operator | Inspect queues and history, replay, cancel and resolve incidents |
| publisher | Read and acknowledge outbox events |
| admin | All of the above in the claimed tenant |

There is no per-task assignment, separation of duties, token revocation service or database row-level security. The Go engine API is a trusted host interface. Its callers must enforce their own access control.

## Host policy

ORVEX_POLICIES is a server-owned JSON object keyed by tenant. The Approval field requires that exact human step on every possible path before any worker or end. The check considers even branches that appear unreachable. Workers is an optional allowlist of worker names. An empty list blocks all workers. Omitted tenants have no extra constraints. Restart the engine to change policies. Deployment and start both enforce them, including starts against older versions. Running instances keep their original definitions. Policies govern step presence, not the meaning of output variables.

## Browser SDK

Serve the application and engine under one origin, with /embed.js, /monitor.js and /api/v1 routed to Gin. Pass a token callback from your identity library. Mount each component into an empty element.

```html
<div id="designer"></div>
<div id="tasks"></div>
<script type="module">
  import {client, designer, inbox} from '/embed.js'
  const options = {tenant:'acme', token: () => window.hostAuth.getAccessToken()}
  const api = client(options)
  const refresh = inbox(document.querySelector('#tasks'), options)
  designer(document.querySelector('#designer'), {
    ...options, onDeploy: deployment => console.log(deployment)
  })
  // On a host action, using a version chosen by the host:
  // await api.start(deployment, 'order-001', {amount: 25000000})
  // await refresh()
</script>
```

The SDK also exposes deploy, versions(process), definition(version), tasks and complete(task, output). Values are browser JSON. Keep integer inputs within JavaScript's safe range. The inbox shows up to 100 pending human tasks. Output must match the deployment's variable types. A stale task returns 409. Refresh before retrying.

The tenant API adds GET definitions?process=Order and GET definitions/{version}. Versions are immutable. Republish a saved source for rollback. Version IDs are database-generated and may have gaps.

For the PostgreSQL integration and local HTTPS discovery tests set ORVEX_TEST_DB and run go test -count=1 ./... against a disposable database. External identity provider integration and an independent ERP pilot remain to be validated.
