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

## Compatibility follow-up on the 145 blocked files

[Current evidence by file](verify-triage.csv) · [Original smoke results at 67e25db](verify-corpus.csv) · [SHA-256 manifest](../scripts/verify/models.txt)

We submitted **all 154 files** to their corresponding embedded engines for deployment, one resource per deployment. Camunda 7.24.0 with H2 accepted 53 of 54 and Zeebe 8.7.0 accepted 55 of 100. The Camunda 7 job executor was disabled. Deployment does not exercise delegates, services or business outcomes. Files include negative test fixtures and duplicates (146 distinct contents). Counts refer to files and do not predict adoption or production compatibility.

The original nine passing files still pass. Here is the disposition of the other 145.

| Classification | C7 | C8 | How to act |
|---|---:|---:|---|
| EMPTY_PASS | 6 | 5 | Re-run with realistic business assertions. These eleven now run with empty input. |
| NEEDS_MOCK | 14 | 4 | All eighteen passed a separate run with explicit empty task mocks. Supply realistic worker results. |
| FEATURE_GAP | 28 | 42 | Deployment succeeded but Verify reported unsupported semantics. Extend Verify or migrate that element. |
| XML_SCHEMA | 0 | 3 | Fix schema violations reported by the Camunda XML validator. |
| NO_EXECUTABLE | 0 | 13 | Zeebe found no executable process. Check whether this was intended as a diagram only. |
| PLUGIN_REQUIRED | 1 | 0 | 031 uses a connector. Recheck with the Camunda Connect plugin, absent in the embedded setup. |
| ENGINE_REJECTED | 0 | 29 | Inspect the deployment diagnostic for the target engine version. These are not necessarily XML defects. |
| **Total** | **49** | **96** | |

The categories use a single primary blocker. An engine rejection takes precedence over an Orvex error. Schema diagnostics take priority over missing executable processes. A reference rejection applies only to the specified engine and configuration. For example, the connector model has not been retested with the plugin. The CSV stores the number of deployed definitions for accepted files and up to 600 characters of reference diagnostics for rejected files.

Of the 70 confirmed feature gaps, the first Orvex diagnostic identifies 17 compensation boundary events, 7 multi-instance constructs and 6 Camunda properties containers. Addressing one diagnostic can expose another. Compensation and multi-instance subprocesses have since been added ([events](bpmn-events.md)); the corpus has not been recounted. The rest remain UNSUPPORTED with the blocking element named, and an item is reconsidered only when a customer model requires it.

### Reading a local failure

The CLI and HTTP comparison error payloads retain `Status` and `error` and add `Reason` and `Hint`. Local reasons are `INVALID_XML` for malformed XML, `NO_EXECUTABLE`, `NEEDS_MOCK`, `UNSUPPORTED_FEATURE` and `REVIEW`. Local Verify does not contact Camunda. Confirm target engine acceptance separately before classifying an unsupported feature as a compatibility gap.

Verify simulates literal Camunda 7 assignments and candidates. Check tenant identities before deploying. Static `formKey` values produce warnings. Supply form data in the suite. Java `class` and `delegateExpression` bindings require explicit mocks when reached. For example, after downloading the corpus, use the following suite for 004.

```json
{"mocks":{"ServiceTask_1":{"seconds":2}},"cases":[{"id":"handler","assert":["isNodeExecuted('ServiceTask_1')","totalDuration() == duration('PT2S')"]}]}
```

Java code never runs inside Verify. Orvex runtime compilation continues to reject Java delegates and form keys. For preview, passive pools, lanes and explicitly non-executable companion processes carry warnings. Multiple executable processes, message flows between pools, dynamic assignment, execution listeners and conditional events remain blocked. Lanes do not convey access rights.

### Multi-instance tasks

Verify and the engine run sequential and parallel User Tasks, Service Tasks and Call Activities. See [repeating work](flow.md#lặp-theo-danh-sách-multi-instance). Camunda 7 accepts a literal or integer variable path for cardinality, or an array path for `camunda:collection`. A user task can bind its assignee to the current `camunda:elementVariable` with a simple expression such as `${reviewer}`. Zeebe accepts array paths, JSON-style lists, and literal ranges such as `=for i in 1..3 return i`. Each iteration receives its own input element. The execution trace includes per-iteration timings and `nodeExecCount` counts iterations. Sequential duration sums mock times and parallel duration uses the longest mock.

The limit is 1,000 iterations per activity visit and 10,000 per execution. Completion conditions, output collections, mocked outputs, retries and errors, and boundary events are simulated. A repeated subprocess runs its steps once per element with variables of its own.

The 154-file smoke totals were unchanged. At that time 104 and 105 stopped at compensation and four other files at multi-instance subprocesses, both supported since. File 141 reports multiple executable processes. The two new parity fixtures exercise sequential Camunda 7 assignment and parallel Zeebe job inputs. The reference harness compares all three assignees or input items and completion.

## Differential execution

Manifest positions start at zero. The parity harness starts only reviewed fixtures after verifying their hashes.

- Camunda 7 runs 010, 015, 016, 020, 027, 039, 046, 047, 048, 052 and 053. The harness completes one or two human tasks immediately and compares assignees as well as the completed paths. These fixtures have no timers.
- Zeebe runs 056, 060, 062, 078, 088, 132, 143, 145 and 149. It also runs 057, 061, 152 and 153 with completed jobs and empty outputs. Case 061 has ten worker steps and two 20-minute timers.
- All 24 matched on completed paths, modeled delays and completion. Java-backed cases tested with mocks only are excluded. Both engines in the 146 comparison (Zeebe and Orvex) rejected the unqualified BPMNPlane stroke attribute. This was a false acceptance before 67e25db.

The original smoke timings in verify-corpus.csv describe one cold process per file on Linux amd64 with Go 1.24.6, identical versions, no mocks or assertions. Nearest-rank p50 was 13.08 ms and p95 was 24.63 ms including startup. These historical measurements include early rejections and do not measure current throughput.

The [order fixture](../examples/verify/parity/) uses equivalent Camunda 7 and 8 bindings. Both reference engines matched all three Orvex results below. The harness checks ordered completed activity IDs, the DMN output variable, timer due interval in seconds and process completion. Actual scheduler latency, concurrency and the full variable history are outside this test.

| amount | Path after Start → Classify → Route | tierResult | Delay |
|---:|---|---|---:|
| 99 | Immediate | standard | 0 s |
| 100 | Immediate | standard | 0 s |
| 101 | Delay → Delayed | premium | 3600 s |

The suggestion generator replays minimized proposals and checks their stops and assertions. It preserves cases that expose user policy violations. The [mutation test](../internal/verify/verdict_test.go) changes a 50M threshold to each of 11M through 22M, replays suggestions, then restores 50M. All twelve suites detected the reversal. Independently review generated expectations because they reflect observed behavior.

## Reproduce locally

From the repository root with Go, Node, Python 3, JDK 21 and Maven. The first run downloads public BPMNs and Maven dependencies. Use an isolated development machine. The deployment sweep submits all pinned files locally. The separate parity harness starts a reviewed subset.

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
python3 scripts/verify/deploy.py "$tmp/models" "$tmp/cp7" "$tmp/cp8" "$tmp/deploy.csv"
python3 scripts/verify/triage.py "$tmp/orvex" "$tmp/models" "$tmp/results.csv" "$tmp/deploy.csv" "$tmp/triage.csv"
(cd examples/verify/parity && python3 compare.py "$tmp/orvex" "$tmp/cp7" "$tmp/cp8" "$tmp/models")
```

Omit the last argument to compare.py for just the three order cases. Use Python 3.10 or later. Rebuild the Maven classpath to pick up camunda-xml-model 7.22.0. An older transitive version can crash Zeebe validation. Timeouts abort the sweep. No timeout is counted as a rejection. The reference harness prints matches and exits nonzero on a mismatch.
