# Add approvals to a Spring Boot application

Try a purchase request on a disposable database. A buyer submits the request, an approver completes the task in Inbox and the buyer checks the result in Operations. The Go engine runs as a separate process. Your Java application keeps its own transaction boundary.

## Install the released Java libraries

Use JDK 17 or 21, Spring Boot 3.5 and Maven. Download the [0.2.0 release](https://github.com/luutruongtadev/thegreenroom-orvex/releases/tag/spring-boot-starter-v0.2.0) on Linux.

```bash
set -eu
base=https://github.com/luutruongtadev/thegreenroom-orvex/releases/download/spring-boot-starter-v0.2.0
file=orvex-spring-boot-starter-0.2.0.zip
curl -fLO "$base/$file"
curl -fLO "$base/$file.sha256"
sha256sum -c "$file.sha256"
unzip -n "$file" -d "$HOME/.m2/repository"
```

Add this dependency to the application POM. The archive also contains a test kit. Fetch other dependencies from your usual Maven repository.

```xml
<dependency>
  <groupId>io.github.luutruongtadev</groupId>
  <artifactId>orvex-spring-boot-starter</artifactId>
  <version>0.2.0</version>
</dependency>
```

Start with the [tested consumer at the release tag](https://github.com/luutruongtadev/thegreenroom-orvex/tree/spring-boot-starter-v0.2.0/sdk/spring-boot/consumer). Insert the order and its outbox record in one transaction. The relay retries delivery after commit. Keep the same idempotency key on retry and deduplicate external side effects in each worker. Test a rollback and a lost acknowledgement before connecting a payment provider.

## Try the development build

The React demo, benchmark CLI and optional enterprise integrations below require current main. They are outside the 0.2.0 ZIP. Use Node 24, Go per go.mod and a fresh PostgreSQL database. Set DATABASE_URL locally. Keep the development server isolated.

```bash
npm ci
npm run build
go build -o orvex ./cmd/orvex
ORVEX_DEV=1 ORVEX_DEV_TENANT=bench ORVEX_NO_DEMO=1 ./orvex engine
```

Open [the local ERP demo](http://127.0.0.1:8788/erp?tenant=bench). Select **New demo request**, find the request in **Inbox**, complete the task, then inspect its final state in **Operations**. This demo calls the engine directly. Run the Spring consumer separately to test the outbox. Follow the [React guide](../sdk/react/README.md) to embed the views behind your same-origin proxy. Require authenticated tenant access outside the lab.

## Evaluate before a pilot

With Python 3.10+ and the same test server running, execute `./orvex bench compare --scenario parallel --count 10 --concurrency 2 --out parallel`. Check failures and final states alongside tail latency. The [four-engine sample](results/lab-four.json) mixes embedded engines and HTTP, so it cannot predict your production capacity. See the [lab procedures](engine-lab.md) for recovery tests and a repeatable setup. Agree on a latency target, a recovery time and a rollback plan with the team that operates your service.
