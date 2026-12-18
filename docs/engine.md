# Orvex Engine — Phase 3

Local development runtime for workflows with structured parallel execution and single-token [loops](loops.md). Use a dedicated PostgreSQL database and a role allowed to create the Orvex tables and indexes. The server creates missing tables on startup and records a digest of the schema in orvex_schema. Later starts with the same schema skip the DDL, so a new replica does not lock tables in use. It binds to loopback. Tenant names scope queries and keys. See [authentication and roles](platform.md). The following local demo enables unrestricted development mode. Keep this API private.

```sh
export DATABASE_URL='postgres://user:password@localhost:5432/orvex'
export ORVEX_DEV=1
npm ci --ignore-scripts
npm run build
go build -o orvex ./cmd/orvex
./orvex engine
```

## Restart demo

In a second terminal, from the repository root, run these commands with jq installed. Use a fresh business key for each order.

```sh
base=http://127.0.0.1:8788/api/v1/tenants/demo
post() { curl -fsS -H 'Content-Type: application/json' --data-binary @- "$base/$1"; }
deployment=$(jq -n --rawfile source examples/verify/before.yaml \
  '{format:".yaml",source:$source,types:{amount:"int"}}' | post definitions)
instance=$(echo "$deployment" | jq '. + {BusinessKey:"order-001",Variables:{amount:25000000}}' | post instances)
id=$(echo "$instance" | jq -r .ID)
curl -fsS "$base/tasks"
```

Stop the engine, restart it against the same database and keep the second terminal open. Manager should still be pending. Only complete Pay after the payment handler succeeds. The demo simulates that acknowledgement.

```sh
curl -fsS "$base/instances/$id"
echo '{"revision":1}' | post "instances/$id/complete"
curl -fsS "$base/tasks?status=job&worker=pay"
claim=$(echo '{"worker":"pay"}' | post jobs/claim)
echo "$claim" | jq -e --arg id "$id" 'select(.ID == $id) | {revision:.Revision, lease:.Lease}' | post "instances/$id/complete"
curl -fsS "$base/instances/$id/history"
```

## Runtime contract

- POST definitions accepts format, source and types as in Verify. Each deployment inserts an immutable source snapshot with a database-generated version. Use the returned process and version explicitly. The current binary recompiles the pinned source on transition. Interpreter upgrades still require compatibility testing.
- POST instances starts one instance per tenant, process and business key. Variables support int64, bool, string, object and array. A revision records one transaction through automatic steps until a human, job, timer or end. Waits holds active tasks. Step summarizes one wait. Path and Decisions track traversal.
- POST instances/{id}/complete accepts the task Step, its Revision and optional Output object. POST instances/{id}/cancel accepts revision. State, variable changes and history commit together. Duplicate starts and stale revisions return HTTP 409. Invalid outputs roll back the transition. History retains variable values. Avoid secrets.
- Native timers use `{type: timer, seconds: 60, next: Done}`. Verify advances virtual time. Engine stores an absolute database deadline. The server polls every second for up to 100 due timers. Embedded callers must schedule Tick. A failed wake remains pending. Inspect server logs for errors. Tick also fires [boundary timers and accepts messages through Correlate](events.md).
- GET tasks returns the first 100 pending human tasks by ID. Use status=job and worker for service tasks. Use [Phase 4 operations](operations.md) for claims, retries and incident recovery. WorkOne handles the lease and records handler failures. Embedded hosts should also run Tick regularly. Run the example in a fresh tenant with no other jobs.

```go
worked, err := e.WorkOne(ctx, "demo", "pay", func(ctx context.Context, job engine.Instance) (map[string]any, error) {
    key := fmt.Sprintf("demo/%s/%s", job.ID, job.Step)
    return nil, payments.Charge(ctx, key, job.Variables["amount"].(int64))
})
```

The host supplies payments and should validate inputs before charging. A crash after a charge and before commit can repeat the handler. Deduplicate external effects using the key. The idempotency key must remain stable across job retries and incident resolution. Workers in other processes and languages use [gRPC or HTTP long-polling](workers.md). Read the [parallel execution and mapping contract](mapping.md) before upgrading.

## Test

Set ORVEX_TEST_DB to a disposable PostgreSQL connection string and run `go test -count=1 ./...`. The integration test creates a unique tenant and leaves its data in that database. Without the variable it skips the database test.
