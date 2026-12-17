# Orvex Verify

Run two workflow versions against the same JSON suite from the repository root.

```sh
go build -o orvex ./cmd/orvex
./orvex verify examples/verify/before.yaml examples/verify/before.yaml examples/verify/suite.json
./orvex verify examples/verify/before.yaml examples/verify/after.yaml examples/verify/suite.json > report.json
```

The first command after the build is a passing control. The second comparison deliberately fails. Increasing the review threshold from 10M to 50M changes the paths of 15M, 20M, 25M and 50M. The policy requires Manager for amounts strictly above 20M. Only 25M and 50M violate it.

## CI

Capture stdout as JSON and retain stderr for diagnostics. Exit 0 means all supplied cases passed the candidate policies. Exit 1 indicates a violation or input/execution error. Violations produce a complete report. Input errors stop the run. Path changes and static findings alone are advisory. To test a single version, supply it twice.

## Contract

- [Native example](../examples/verify/before.yaml) uses ordered choice routes. The first true guard wins. The last route is an unconditional default. A choice with only next merges paths. BPMN exclusiveGateway uses sequenceFlow XML document order and an explicit default flow ID. Use stable step IDs across versions.
- [Suite](../examples/verify/suite.json) declares types int (signed 64-bit), string and bool. Give each case a unique ID and typed variables. CEL guards must return bool. A reserved integer now starts at case.now in Unix seconds, default 0.
- Each visited service task requires a mock keyed by worker name. Each call advances now by seconds and updates variables with output. Human steps complete immediately. Native timers advance the virtual clock. Verify makes no network requests and performs no retries or durable writes. Each version gets fresh inputs.
- Each policy evaluates CEL against the original case variables and clock. If true, require must appear anywhere in the path. Violations counts candidate cases missing at least one required step. Changed compares ordered step IDs, mapped task inputs and outputs, and final variables. Set failOnMappingChange to true to turn mapping differences into CI violations. Decisions records selected flow IDs. Untested lists unvisited choice routes.
- Static analysis evaluates integer thresholds and their immediate neighbors, including for conjunctions on one variable. Boundaries lists these probes. Findings describe local first-match behavior. Shadowed means earlier routes cover every matching value. Contradiction means no matching integer. Overlap means some matches were taken earlier. Other forms or more than 64 comparisons per gateway can yield unanalyzed. Probes do not count as workflow cases.
- Native expressions default to CEL. For FEEL, set `spec.expressionLanguage` to `feel` or use the BPMN Zeebe namespace on definitions. FEEL supports integer comparisons against integer literals, string and boolean equality or inequality using `=` and `!=`, and boolean variables and literals. Combine them with `and`, `or` and parentheses. Declare operand types and supply values for the expressions the run evaluates. Dates, functions, and FEEL null semantics are outside this subset.
- Verify supports structured parallel forks and joins in acyclic workflows. The join takes the latest incoming virtual time. Mock human forms by task ID. See the [review suite](../examples/review-suite.json). The validate and simulate commands and the Structure panel apply the same compile rules as deploy, including type-checked choices; pass undeclared types with `-types`. Use verify to run choices against data.

## Rework loops

Verify can simulate a cyclic workflow with one scope and one active token. Use an exclusive gateway to merge the first entry and the return path. Loops combined with subprocesses, parallel or event-based gateways, and boundary events are outside this subset. Each version of each case can visit up to 1,000 steps, including repeated visits. Exceeding the limit stops Verify with an error. Deploy and Engine still require an acyclic workflow.

Set `visits` on a user task or worker mock to provide different outputs and durations on successive calls. Calls after the list use the base mock. Counters reset for each version of each case. The trace includes repeated step IDs and records task inputs and outputs on each visit when either model is cyclic.

```sh
./orvex verify examples/verify/rework/review.bpmn examples/verify/rework/review.bpmn examples/verify/rework/suite.json
```

The sample returns the case for revision once, then approves it on the second visit.

## Gin

Start the standalone Modeler with `./orvex modeler` and POST JSON to /api/v1/verify. Use inline sources to keep the server independent of client file paths.

```sh
jq -n --rawfile old examples/verify/before.yaml --rawfile new examples/verify/after.yaml \
  --slurpfile suite examples/verify/suite.json \
  '{before:{format:".yaml",source:$old},after:{format:".yaml",source:$new},suite:$suite[0]}' |
curl -sS -H 'Content-Type: application/json' --data-binary @- http://127.0.0.1:8788/api/v1/verify
```

Use .yaml, .json or .bpmn for format. HTTP 200 returns the report even on violations. Check Violations explicitly. Invalid requests return HTTP 400. The local endpoint accepts up to 4 MiB.
