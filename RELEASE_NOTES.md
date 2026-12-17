# Orvex v0.1.0 Public Alpha

[Try the interactive demo](https://orvex-alpha.t-l-u-5104.chatgpt.site) · [Quickstart](https://github.com/luutruongtadev/thegreenroom-orvex/blob/v0.1.0/docs/public-alpha.md) · [Benchmarks](https://github.com/luutruongtadev/thegreenroom-orvex/blob/v0.1.0/docs/benchmark.md)

The first public preview of the Go and PostgreSQL workflow engine includes BPMN modeling, service workers, human tasks, a historical debugger, regression reports, a migration toolkit and a read-only MCP integration.

With Docker Compose v2, Git, curl, OpenSSL and a POSIX shell, run

```sh
git clone --depth 1 --branch v0.1.0 https://github.com/luutruongtadev/thegreenroom-orvex.git
cd thegreenroom-orvex
./scripts/playground.sh
```

Open http://127.0.0.1:8788/?tenant=demo and try Expenses. The local playground disables authentication and records handler outputs. Use synthetic data only. BPMN support is partial, interfaces may change, and production load testing is pending.

[Report issues with a minimal example](https://github.com/luutruongtadev/thegreenroom-orvex/issues).
