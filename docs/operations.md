# Phase 4 operations

For trusted local development only. The following example enables unrestricted development mode. See [authenticated deployment](platform.md) for OIDC. Protect database credentials, logs, history and backups. Stop previous engines and drain old workers before upgrading. Job completion now requires a claim. Existing snapshots remain readable but lack replay timestamps and historical outbox events.

## Local stack

```sh
export ORVEX_DB_PASSWORD=$(openssl rand -hex 24)
export ORVEX_DEV=1
docker compose up -d --build
```

Retain that password for the lifetime of the volume. The Console at http://127.0.0.1:8788/ lists up to 100 instances per status and tenant. Use history to inspect variables and failure reasons. Retry job requeues an incident after you fix its cause. The address inside the Compose network is accessible to other containers on that network.

If the build requires a trusted private CA, build with Docker BuildKit using `docker build --secret id=ca,src=/path/to/ca-bundle.pem -t thegreenroom-orvex-engine .` and run `docker compose up -d --no-build` from the default project directory. For local traces set ORVEX_TRACE=1 before starting the engine binary. It emits OpenTelemetry transition spans to stdout. Database history records actions and timestamps. The orvex_lease_audit table records claims and renewals without lease tokens.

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
