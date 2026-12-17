# Orvex v0.1.0 Public Alpha

[Website and interactive report](https://orvex-alpha.t-l-u-5104.chatgpt.site) · [Source](https://github.com/luutruongtadev/thegreenroom-orvex) · [Report an issue](https://github.com/luutruongtadev/thegreenroom-orvex/issues)

Orvex runs a subset of BPMN, YAML and JSON workflows on Go and PostgreSQL. This release is for local evaluation with synthetic data. APIs, schemas and supported BPMN elements may change. Keep production data and credentials outside the playground.

## Try an approval in your browser

Open **Try Verify** on the website. Select 25M, then switch between Before and After. The new threshold lets a payment skip a required approval. Select 55M to see both versions go to the manager. This browser demo plays back six recorded cases from Orvex Verify. It has no live engine or access to your workflows.

## Run the engine locally

Install Git, Docker with Compose v2 and BuildKit, OpenSSL, curl and a POSIX shell. Linux or macOS works with a compatible Docker installation. On Windows use a Linux shell with Docker integration. Free local ports 8788 and 8789. The first build downloads the frontend, Go modules and container images. Time varies with network and CPU.

```sh
git clone --depth 1 --branch v0.1.0 https://github.com/luutruongtadev/thegreenroom-orvex.git
cd thegreenroom-orvex
./scripts/playground.sh
```

1. Open [Operations](http://127.0.0.1:8788/?tenant=demo) and select the Expenses process and its sample instance. The token should be at Manager.
2. Open [Inbox](http://127.0.0.1:8788/inbox?tenant=demo) and complete the task. Refresh Operations. Select Debugger and step back to revision 1. Use Fork in sandbox to test an output without changing the recorded run.
3. Open [Verify](http://127.0.0.1:8788/verify?tenant=demo) and select Compare versions. Expect six cases and two violations. Export HTML to inspect the trace offline.
4. Run `./scripts/playground.sh stop` to stop the local stack. Run `./scripts/playground.sh start` to restart with the same image, volume and password. Do not delete .playground/password while the volume exists.

Use `./scripts/playground.sh logs` for diagnostics. GET /healthz should return ok and GET /readyz should return ready. The local stack disables authentication and stores handler outputs. Never put this configuration behind a public reverse proxy.

## Reproduce the measurements

With Python 3.10+ and the local stack running, use a disposable tenant. The load script writes an immutable test definition and five cases.

```sh
python3 scripts/pilot.py check --dev
python3 scripts/pilot.py preview --dev --requests 20 --concurrency 1
python3 -B scripts/load.py --disposable --count 5 --rate 2 --concurrency 2
```

[Raw Docker run](results/alpha-load.json) · [Method and limitations](benchmark.md) · [Prometheus examples](../monitoring)

The website shows a local process run. A separate Docker Compose repeat used PostgreSQL 17.12, loopback HTTP and a 1 KiB string. All five approvals matched the expected two revisions. Median scheduled start to completion acknowledgement was 38.558 ms. The generator was paced at two starts per second. Neither short run measures peak throughput or justifies a production SLA.

## Scope and feedback

- The sandbox advances one recorded checkpoint at a time. Replay checks routing using recorded values. It cannot reverse external side effects.
- Migration creates review files and native JSON for supported BPMN. Verify uses Orvex on both sides. Validate Camunda behavior independently, including worker contracts and timeouts.
- Dev, staging and production release channels share a tenant. Use separate installations to isolate data. No production HA or cross-engine instance migration is promised.
- See the [developer guide](alpha.md), [application SDKs](../sdk), [workers](workers.md) and [roadmap](roadmap.md).
- For a useful bug report include the release tag, OS, anonymized definition, minimal inputs, expected route and observed route. Remove secrets and personal information.
