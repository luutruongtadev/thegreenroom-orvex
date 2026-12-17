# Phase 4 operations

For trusted local development only. The following example enables unrestricted development mode. See [authenticated deployment](platform.md) for OIDC. Protect database credentials, logs, history and backups. Stop previous engines and drain old workers before upgrading. Job completion now requires a claim. Existing snapshots remain readable but lack replay timestamps and historical outbox events.

## Local stack

```sh
unset ORVEX_DB_PASSWORD
./scripts/local-db.sh init
export ORVEX_DEV=1
docker compose up -d --build
```

The helper creates a private, Git-ignored .env once. If you already have a .env, add ORVEX_DB_PASSWORD there yourself. Keep this file across restarts. A shell export overrides the file. To use a known existing password, configure it in .env before starting Compose. The Console at http://127.0.0.1:8788/ lists up to 100 instances per status and tenant. Use history to inspect variables and failure reasons. Retry job requeues an incident after you fix its cause. The address inside the Compose network is accessible to other containers on that network.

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

[Operations screenshot](screenshots/operations.png) · [Inbox screenshot](screenshots/inbox.png)

Open / for Operations and /inbox for the task queue. The /embed alias opens Inbox. Use /designer for authoring and /admin for tenant settings. In authenticated mode, each page accepts a token separately.

Select an instance to see the graph from its deployed version. Blue marks the current token, red marks a blocked incident, green shows visited steps and grey shows unvisited steps. Completed and cancelled instances have no live token. Select a node for its ID, type and outgoing steps. Center returns the viewport to the current or last step. Layout is generated from the graph and can differ from the original BPMN diagram. Complex routes may overlap. Path shows the recorded sequence; History shows persisted revisions.

Operations loads up to 100 instances per queue. Search filters the loaded records. Manual and optional 10, 30 or 60 second refresh keep the selected instance pinned when it leaves the queue. Changing filters releases the pin. Inbox refreshes on request and after completion to avoid interrupting edits. Step names do not imply assignment to a specific person.

GET /api/v1/tenants/{tenant}/instances/{id}/diagram returns the instance snapshot and the version's node IDs, names, types and outgoing references. Operators can inspect all instances. Approvers can inspect pending human tasks. The diagram omits expression text and deployment source.

## Delivery contract

Use the [engine demo](engine.md) to create work. All paths below are relative to /api/v1/tenants/{tenant}.

1. POST jobs/claim with {"worker":"pay"}. A successful claim returns ID, Revision, Lease and Expires. No available job returns 404. Workers compete with SKIP LOCKED. Never log lease tokens.
2. POST instances/{id}/heartbeat every 10 seconds with revision and lease. Each renewal extends the deadline by 30 seconds from database time. WorkOne does this automatically. Stop work on a lost lease.
3. POST instances/{id}/complete with revision, lease and optional output. For failure POST instances/{id}/fail with revision, lease and a sanitized reason. Stale claims return 409. Use tenant, instance ID and step ID as the external idempotency key for these acyclic workflows. The revision changes during retries.
4. Tick processes expired leases and retries. The retries field sets total attempts, default 3, minimum 1. Each failure waits 1, 2, 4 seconds and so on up to 256 seconds. Exhaustion opens an incident. POST instances/{id}/resolve with the incident revision resets the budget. Timer evaluation errors remain logged for manual investigation.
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
