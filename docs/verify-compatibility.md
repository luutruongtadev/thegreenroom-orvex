# Verify 2.1–2.3 evidence and limits

## What a result means

Read the top-level JSON `Status` and the diagnostic together. A completed case has its own status. Exit codes remain compatible with existing CI.

| Status | CLI exit | Scope |
|---|---|---|
| PASS | 0 | Supplied cases passed enabled checks. A changed route can pass unless an assertion, policy or change gate forbids it. |
| FAIL | 1 or 3 | A check failed (1), or the CLI coverage minimum was missed (3). |
| UNSUPPORTED | 2 | A comparison diagnostic identifies an unsupported construct, including repeating timers in Verify. |
| INCONCLUSIVE | 2 | The comparison could not establish a result. Examples include missing mocks, ambiguous processes and invalid input. |

Blocked status uses diagnostic text and may classify unfamiliar unsupported features as inconclusive. Both block the run. CLI argument and file errors before comparison can exit without JSON. Verify uses simulated workers and virtual time. It does not run Java delegates. An interrupted timer no longer satisfies `timerFired`.

## Public BPMN smoke run

The [manifest](../scripts/verify/models.txt) pins raw GitHub paths and SHA-256 for 154 files (146 unique contents). This convenience sample mixes examples and engine test resources, including intentionally invalid files. [Per-file results](verify-corpus.csv) record one cold CLI process per file with the same source on both sides, empty input and no mocks or assertions. PASS here means only that this scenario ran. These counts cannot estimate customer model compatibility.

| Source | Files | PASS | FAIL | UNSUPPORTED | INCONCLUSIVE |
|---|---:|---:|---:|---:|---:|
| camunda/camunda-bpm-examples | 54 | 5 | 0 | 45 | 4 |
| camunda/camunda, Zeebe fixtures | 100 | 4 | 0 | 59 | 37 |
| Total | 154 | 9 | 0 | 104 | 41 |

Linux amd64, Go 1.24.6, sequential wall time including process startup and JSON output, excluding downloads. Nearest-rank p50 **13.08 ms**, p95 **24.63 ms** across all 154 attempts. Early rejections dominate. No load, throughput, memory or production claim follows from these times. The first diagnostics include 24 unsupported compensation definitions and 20 files where Verify expected one process with an ID.

## Differential execution

We selected the ten initially successful smoke files for engine checks. IDs below are zero-based manifest positions. Only these ten public files were submitted to reference engines.

- Camunda 7.24.0 embedded with H2 ran 010, 027, 046, 047, 053. The harness completes the single human task immediately. These five paths have no timer.
- Zeebe 8.7.0 embedded ran 056, 060, 062 and 149. File 062 includes a one-second timer. All nine completed paths, modeled delays and terminal outcomes agreed with Verify.
- Zeebe rejected 146 because its BPMNPlane had unqualified `stroke`. Verify initially ignored this invalid layout attribute. The parser now rejects unqualified stroke/fill on BPMN DI children and accepts namespaced colors. Both reject 146. This check covers a specific defect, not full XML schema validation.

The [order fixture](../examples/verify/parity/) uses equivalent Camunda 7 and 8 bindings. Both reference engines matched all three Orvex results below. The harness checks ordered completed activity IDs, the DMN output variable, timer due interval in seconds and process completion. Actual scheduler latency, concurrency and the full variable history are outside this test.

| amount | Path after Start → Classify → Route | tierResult | Delay |
|---:|---|---|---:|
| 99 | Immediate | standard | 0 s |
| 100 | Immediate | standard | 0 s |
| 101 | Delay → Delayed | premium | 3600 s |

The suggestion generator replays minimized proposals and checks their stops and assertions. It preserves cases that expose user policy violations. The [mutation test](../internal/verify/verdict_test.go) changes a 50M threshold to each of 11M through 22M, replays suggestions, then restores 50M. All twelve suites detected the reversal. Independently review generated expectations because they reflect observed behavior.

## Reproduce locally

From the repository root with Go, Node, Python 3, JDK 21 and Maven. The first run downloads public BPMNs and Maven dependencies. Use an isolated development machine. Only reviewed, hash-checked fixture IDs are deployed by the Java harness.

```sh
set -eu
tmp=$(mktemp -d)
npm ci
npm run build
go build -buildvcs=false -o "$tmp/orvex" ./cmd/orvex
go test ./internal/verify ./internal/bpmn
python3 scripts/verify/corpus.py "$tmp/orvex" "$tmp/models" "$tmp/results.csv"
for version in 7 8; do
  mvn -f "examples/verify/camunda$version/pom.xml" dependency:build-classpath \
    -Dmdep.outputFile="$tmp/cp$version"
done
(cd examples/verify/parity && python3 compare.py "$tmp/orvex" "$tmp/cp7" "$tmp/cp8" "$tmp/models")
```

Omit the last argument to compare.py for just the three order cases. The CSV contains the Orvex smoke run only. The reference harness prints matches and exits nonzero on a mismatch.
