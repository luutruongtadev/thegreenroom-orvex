# Operations

For trusted local development only. The following example enables unrestricted development mode. See [authenticated deployment](platform.md) for OIDC. Protect database credentials, logs, history and backups. Stop previous engines and drain old workers before upgrading. Job completion now requires a claim. Existing snapshots remain readable but lack replay timestamps and historical outbox events.

## Local stack

```sh
unset ORVEX_DB_PASSWORD
./scripts/local-db.sh init
export ORVEX_DEV=1
docker compose up -d --build
```

The helper creates a private, Git-ignored .env once. If you already have a .env, add ORVEX_DB_PASSWORD there yourself. Keep this file across restarts. A shell export overrides the file. To use a known existing password, configure it in .env before starting Compose. The Console at http://127.0.0.1:8788/ lists processes and their versions. Use history to inspect variables and failure reasons. Retry job requeues an incident after you fix its cause. The address inside the Compose network is accessible to other containers on that network.

If the build requires a trusted private CA, build with Docker BuildKit using `docker build --secret id=ca,src=/path/to/ca-bundle.pem -t thegreenroom-orvex-engine .` and run `docker compose up -d --no-build` from the default project directory. For local traces set ORVEX_TRACE=1 before starting the engine binary. It emits OpenTelemetry transition spans to stdout. Database history records actions and timestamps. The orvex_lease_audit table records claims and renewals without lease tokens.

## PostgreSQL password error (28P01)

PostgreSQL sets the role password only when it initializes an empty volume. Changing POSTGRES_PASSWORD later only changes container configuration. The health check tests an authenticated TCP connection to the same database as the engine.

If you know the original password, save it as ORVEX_DB_PASSWORD in .env, unset the shell override and restart Compose. If the original password is lost, the following recovery is for the dedicated local Orvex Compose database with the official image's default local socket authentication. It rotates the postgres role password to match .env, preserves data and verifies TCP login. Other clients using the old password must update their credentials. Do not use it on a shared server.

```sh
unset ORVEX_DB_PASSWORD
export ORVEX_DEV=1
./scripts/local-db.sh sync-password
docker compose up -d --build
```

Keep the same Compose project name and volume. Avoid docker compose down -v, which deletes the data. If you use OIDC, retain the existing issuer and audience configuration and omit ORVEX_DEV.

## Instance monitor

[Dashboard](screenshots/dashboard.png) · [Process overview](screenshots/operations.png) · [Instance detail](screenshots/instance.png) · [Inbox](screenshots/inbox.png)

The standalone Operations and Inbox pages use React, TypeScript, Carbon buttons and icons, and bpmn-js NavigatedViewer. Docker builds the assets automatically. For local development use Node 24, run `npm ci --ignore-scripts`, `npm test`, `npm run build` and then rebuild the Go binary. Rebuild after editing frontend files. CLI-only builds still work without npm. The separate designer, tenant administration and embedded SDK retain their existing implementation.

1. Open / with operator access. The dashboard groups versions and counts incidents as a subset of active instances. The chart shows starts and completions per UTC day, including today. Select Show all versions to inspect earlier deployments.
2. Choose a process and version. Each node badge counts active instances. Red indicates incidents. Select a task or badge to filter by current position. Clear the filter with the chip. Search matches business key or ID. The server returns 25 entries per page.
3. Open an instance. Green shows visited steps. Blue indicates current tokens and red indicates incidents. Select a step in Flow nodes or on the diagram for outgoing links. Variables shows the current snapshot. Timeline, Jobs and Incidents use persisted revision history. Manual refresh is the default. Optional polling intervals are 10, 30 and 60 seconds.
4. Open /inbox (also /embed) with approver access to complete pending human tasks. The inbox lists the first 100 matching tasks. Use /modeler for authoring and /admin for tenant settings. Supply credentials separately on each page.

The read API is relative to /api/v1/tenants/{tenant}. GET /processes returns per-version totals, /trend returns seven daily buckets, /processes/{version} returns a graph with node counts, and /processes/{version}/instances accepts node, status, q and offset. These APIs require operator access. GET /instances/{id}/diagram also allows approvers for active human tasks only. Role checks omit raw definitions and conditions from diagram responses.

The graph uses supported BPMN shape bounds and flow waypoints from the pinned definition. Native workflows and incomplete DI use bpmn-auto-layout. Labels and unsupported decorative elements may differ from the original model. Token projections use an array of ID, NodeID and Status. Each active wait has a token. The viewer groups tokens per node. Filters count each instance once. Arrivals records partial joins. See the [migration guide](mapping.md). Dashboard, diagram and list queries are separate reads and may briefly differ during transitions.

## Delivery contract

Use the [engine demo](engine.md) to create work. All paths below are relative to /api/v1/tenants/{tenant}.

1. POST jobs/claim with {"worker":"pay"}. A successful claim returns ID, Step, Revision, Lease and Expires. No available job returns 404. Workers compete with SKIP LOCKED. Never log lease tokens. POST jobs/activate claims a batch and long-polls; gRPC offers the same calls. See [out-of-process workers](workers.md).
2. POST instances/{id}/heartbeat every 10 seconds with step, revision and lease. Each renewal extends the deadline by 30 seconds from database time. WorkOne does this automatically. Stop work on a lost lease.
3. POST instances/{id}/complete with step, revision, lease and optional output. For failure POST instances/{id}/fail with step, revision, lease and a sanitized reason. Stale claims return 409. Use tenant, instance ID and step ID as the external idempotency key, plus the visit number when a [loop](loops.md) enters the step again (the gRPC job carries it in `idempotency_key`). The revision changes during retries.
4. Tick processes expired leases and retries. The retries field sets total attempts, default 3, minimum 1. Each failure waits 1, 2, 4 seconds and so on up to 256 seconds. Exhaustion opens an incident. POST instances/{id}/resolve with the incident step and revision resets the budget. A timer, lease expiry or boundary deadline whose transition fails for a reason a retry will not fix (a definition that no longer compiles, an expression error) halts as an incident of that instance, with the failure in `Failure`, so it stops failing every tick and holding up the batch. Database, network and cancellation errors are not halted; Tick returns them and tries again. Resolving a halted wait restores its previous status, and the timer fires on the next tick.
5. GET events polls the oldest 100 unacknowledged transitions. Each state change and outbox entry commits together. Publish to your destination, then POST events/{EventID}/ack. Acknowledge only after delivery. Use one logical consumer and deduplicate by tenant, ID and revision. Claims and heartbeats are audit records only. This is at-least-once delivery.
6. GET instances/{id}/replay checks routing against recorded variables, timestamps and the pinned definition using the current interpreter. It skips operational revisions and never calls workers or rewrites state. It cannot validate external effects or reconstruct missing history.

## Backup drill

Pause writers, including Tick and outbox consumers. Keep the database running. Use a fresh archive path and database name. Trust only your own archives.

```sh
docker compose stop engine
scripts/backup.sh ../orvex.dump
scripts/restore.sh ../orvex.dump orvex_drill
for db in orvex orvex_drill; do
  docker compose exec -T db psql -U postgres -XAt -v ON_ERROR_STOP=1 -d "$db" < scripts/reconcile.sql
done
docker compose start engine
```

Compare counts and fingerprints for definitions, instances (including jobs and timers), history, outbox and lease audit. This checks small development datasets for accidental differences. For actual recovery, keep the original offline, reconcile external payments and delivered events, then point DATABASE_URL at the verified database before restarting. Expired claims can retry immediately. Never run both copies against live services.
