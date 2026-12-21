# Orvex Verify

[Compatibility results, verdicts and reproduction steps](verify-compatibility.md)

[Score AI tasks and fail when the score drops](ai-task.md#đo-chất-lượng-trong-verify) · [Mock BPMN errors, repeated steps and called processes](flow.md)

## Visual cases and regression

1. Open `/modeler` with the invoice sample. Choose **Test suite → + New case**.
2. Click **Check invoice** on the canvas, choose **Start here** and set mock seconds to 4. Select **Approve payment**, choose **Stop before this**, select **Must wait here** and add the assertion.
3. Use **Duplicate** for variants. Input and output names use schema and scope suggestions. **Suite JSON** preserves advanced fields such as multi-node starts, before assertions and policies. **Export suite** includes inherited types and mocks. Use **Import suite** to load a suite.
4. Choose **Open baseline file** for BPMN, YAML or JSON. Local comparisons use the draft DMN tables on both sides. Choose a deployed baseline under **Versions** to compare its own tables. Without a baseline, Verify runs the draft against itself.
5. Click **Verify**. Switch between **Canvas coverage** and **Regression**. Red marks elements referenced by failed checks, blue added elements, orange untested edits, green tested edits and gray unchanged elements. The list includes removals and coverage of new elements. Global failures may have no associated node.

The report lists cases whose visits changed or whose behavior changed while touching an edited element. This association does not establish causality. For a two-way integer gateway with a direct `>` or `>=` comparison and fallback, moving the threshold from `amount > 50000000` to `amount > 20000000` routes 20000001 through 50000000 to the first target. The interval refers to values at the gateway. More complex conditions display their expressions for review.

## CLI

Run two workflow versions against the same JSON suite from the repository root.

```sh
go build -o orvex ./cmd/orvex
./orvex verify examples/verify/before.yaml examples/verify/before.yaml examples/verify/suite.json
./orvex verify examples/verify/before.yaml examples/verify/after.yaml examples/verify/suite.json > report.json
```

The first command after the build is a passing control. The second comparison deliberately fails. Increasing the review threshold from 10M to 50M changes the paths of 15M, 20M, 25M and 50M. The policy requires Manager for amounts strictly above 20M. Only 25M and 50M violate it.

## Verify v2

Run the [v2 suite](../examples/verify/v2.json) from the repository root. The example changes the Manager threshold from 50M to 10M. Both assertions and the full policy checks still apply when the two versions are identical.

```sh
d=examples/verify
./orvex verify "$d/after.yaml" "$d/before.yaml" "$d/v2.json" --summary
./orvex verify "$d/after.yaml" "$d/before.yaml" "$d/v2.json" --generate suggestions.json
./orvex verify "$d/after.yaml" "$d/before.yaml" "$d/v2.json" --min-branch 80 --min-node 95 --min-flow 90 > result.json
```

The last command intentionally exits 3. The two cases visit every node but only one of the two branches. Beginning at Manager never traverses the incoming high-value flow. Review `suggestions.json`, copy the desired cases into a **new** suite and re-run. The generator refuses to overwrite a file. The **Suggest cases** button in the Verify dashboard downloads the same separate proposal. The HTTP equivalent is `POST /api/v1/verify?suggest=1` with the ordinary comparison request.

### Case inputs and segments

- Suite `variables` maps names to `{"type":"int","default":10000000}` declarations. Existing `types` still works. Shared declarations must agree. A missing variable is diagnosed when the workflow reads it, so outputs do not need dummy defaults.
- Each case starts with a fresh set of defaults. Override them in case `variables`. Objects merge recursively, arrays replace and null deletes a key. A case mock replaces the corresponding suite mock as a unit. Use task IDs for individual overrides or worker/message names for shared mocks.
- Omit `start` for full execution. A node ID starts immediately before that node at case `now` (Unix seconds, default zero). For parallel sections use `"start":["Risk","Loyalty"]`. Supplying just one branch makes the join assume the others already completed. Read `Warnings` and supply their outputs if needed. Starting inside a subprocess arms ancestor events from the case clock.
- A string or list in `stop` pauses at the first matching node before execution. The incoming flow counts, the paused node does not. An unreachable stop fails the case. Use `"startOnly":"after"` for a segment only present in the candidate. This skips the baseline and disables comparison for that case. Do not combine it with `assertBefore`.
- The shorter case still evaluates suite policies. A global policy requiring a step outside the segment may therefore fail. Use a separate focused suite if the policy only applies to full runs.

### Assertions

Use arrays of CEL strings in `assert` for AFTER and `assertBefore` for BEFORE. Each expression must evaluate to true. IDs must be literal strings. Invalid IDs or syntax are validation errors, even in short-circuited expressions. Missing observations and failed predicates are reported with the expression and actual result.

| Question | CEL examples |
|---|---|
| Visited, skipped, outside segment | `isNodeExecuted('Manager')`, `isNodeSkipped('Manager')`, `isNodeNotReached('Review')` |
| Frequency and routing | `nodeExecCount('Manager') == 1`, `isFlowTaken('Review.routes[0]')` |
| Order | `pathContains(['Review','Pay','Done'])` allows intervening steps. `executedBefore('Manager','Pay')` checks completion and excludes independent parallel branches. |
| State | `endedAt('Done')`, `isCompleted()`, `isWaitingAt('Pay')` |
| Variables and mapping | `global.customer.id == 'C001'`, `varAt('Pay','paid')`, `input('Manager').amount > 0`, `output('Pay').paid` |
| Decision | `decisionResult('tier').tier == 'gold'`, `decisionRule('tier') == 'gold'`. Use the decision ID or calling task ID. |
| Virtual time | `tokenLiveTime('Manager') <= duration('PT48H')`, `elapsed('Manager','Pay') < duration('P1D')`, `totalDuration() == duration('PT2S')` |
| Events | `timerFired('Late')`, `messageCorrelated('Cancel')` |

For repeated visits, mapped data and snapshots refer to the latest completed write. Token duration refers to the first visit. A skipped node belongs to an unchosen path. Nodes outside a segment are not reached. Time constants accept fixed ISO weeks, days, hours, minutes and seconds.

### Coverage and suggestions

The original `Cases` traces and `Coverage` summaries remain available. The lowercase `cases` field lists segment boundaries, effective values, origins, warnings and assertion outcomes. `generated` counts cases marked generated in the input. Lowercase `coverage` describes AFTER, with BEFORE under `coverage.before`. Each metric includes counts, one-decimal percentages, `uncovered` metadata and `coveredBy` case IDs. A zero denominator is exempt from CLI thresholds.

- Node counts activities, events, gateways and subprocess containers, including scoped children. Native models include their implicit start and flow. Flow counts actual traversals. Branch counts alternatives at splitting exclusive, inclusive and event gateways, including defaults. The engine runs inclusive gateways too; see [loops](loops.md#inclusive-gateway).
- Event counts boundary events and event subprocess triggers. Rule counts decision rows. DMN keys use the decision ID and rule ID. Native rows use their indexed trace ID.
- `coverage.changed` and `changedCoverage` count edits by element ID. Deleted elements use BEFORE hits. A changed flow requires actual traversal of that flow in AFTER. A hit shows exercised code, not proof of business correctness.
- **Modeler** → **Verify** → **Results** shows the selected case's assertions. Green solid elements were covered. Orange dashed elements were not. Select a node or flow to see case IDs. Toggle **Canvas coverage** to return to path inspection.
- `--generate FILE` prioritizes untouched edits, adjacent alternatives, thresholds and remaining uncovered branches. It probes defaults, integer boundaries, existing inputs and explicit domains. It suggests short segments and end-to-end checks for edits. Read `reason` and `unreachable` before copying cases. A failed search means no witness within the supported inputs and budget. It does not establish mathematical unreachability. Review suggested assertions independently, especially for a change that may itself be a regression.

## Legacy boundary expansion

```sh
./orvex verify -generate examples/verify/before.yaml examples/verify/after.yaml examples/verify/suite.json > expanded.json
./orvex verify examples/verify/before.yaml examples/verify/after.yaml expanded.json
```

Use a separate output file so shell redirection preserves the input suite. The single-dash `-generate` form writes an expanded copy to stdout. The Verify HTTP endpoint accepts the same comparison body with `?generate=1` and returns a suite.

The generator reads direct comparisons of a declared integer variable against an integer literal in both versions' route conditions, decision rules and suite policies. It recognizes CEL and supported FEEL, including comparisons inside logical conditions. For each threshold it proposes the preceding integer, the threshold and the next integer within signed 64-bit range. Use the CLI for integers beyond JavaScript's safe range.

The first case supplies the other variables and virtual clock. With an empty case list the template starts at time zero with empty inputs. The generator takes the Cartesian product of all integer boundary sets and explicit suite domains, with `now` mapped to the initial clock. For example, `"domains": {"approved":[true,false],"country":["VN","SG"]}` combines four pairs with every boundary. Declare both variables in the schema. At most 512 combinations are accepted before duplicate elimination. Split larger sets. Generated cases do not inherit case expectations. Existing cases, policies and mocks stay in the suite. Identical inputs and clock values are skipped. Generated additions are limited to 4 MiB. The Order example adds six cases and reveals two additional missing Manager approvals at 20,000,001 and 49,999,999. The second command therefore exits 1.

Review each generated case before accepting it. Add required inputs and mock outputs for upstream tasks, and check the actual path and Untested routes. A task can overwrite a proposed input before the gateway. Computed operands, nested fields and functions need manual cases. Generation alone does not execute the models or determine expected results.

## CI

Capture stdout as JSON and retain stderr for diagnostics. Exit 0 means all supplied cases passed the candidate policies. Exit 1 means a policy, expectation, stop, assertion or enabled change gate failed. Exit 2 means invalid input or execution error. Exit 3 means coverage fell below a configured threshold. Violations take precedence over low coverage. Violations produce a complete report. Input errors stop the run. Path changes and static findings alone are advisory. To test a single version, supply it twice.

### GitHub Actions

This repo runs **Orvex Verify gate** on pull requests to `main` and pushes to `main`. The PR run compares the example model from the base commit with the candidate from the proposed merge. It reads the suite from the base commit so editing the suite in the same PR does not remove its current policies.

To use the composite action in another repository, check out the files first and use a reviewed commit SHA for the action reference.

```yaml
- uses: luutruongtadev/thegreenroom-orvex/.github/actions/orvex-verify@<commit-sha>
  with:
    before: baseline/workflow.bpmn
    after: candidate/workflow.bpmn
    suite: tests/workflow-suite.json
```

Use the [gate workflow](../.github/workflows/orvex-verify.yml) as an example for computing the baseline from Git. The action preserves the CLI exit code and uploads the HTML report, JUnit XML and diagnostics for 14 days, including on policy violations. Model or suite errors also fail the check and produce a report pointing to the diagnostic log.

The repository's [comment workflow](../.github/workflows/orvex-verify-comment.yml) runs from the default branch with PR write permission. It creates or updates one bot comment for the current PR head, including fork PRs whose validation runs have been allowed. The comment links to the check and its artifact. The comment workflow uses GitHub metadata and never runs code from the candidate branch.

To enforce merging, require **Orvex Verify gate** in the target branch's GitHub ruleset or branch protection after it first runs. Keep Verify enabled on every PR to that branch, and require review for changes to workflow files and suites. If you use a merge queue, add the `merge_group` trigger and choose the merge-group baseline. Reports can contain fixture values. Use sanitized fixtures and follow your repository's artifact access policy.

### GitLab CI

Copy [the GitLab template](../examples/ci/gitlab-verify.yml) into your repository or include it from your `.gitlab-ci.yml`. Set `ORVEX_MODEL`, `ORVEX_SUITE` and the reviewed `ORVEX_VERSION`. The example reads the baseline and suite from the MR diff base and compares them with the checked-out candidate. If your project defines top-level workflow rules, ensure they allow a merge request pipeline. GitLab keeps the HTML and log artifact on pass or failure for 14 days. Enable **Pipelines must succeed** in the project merge checks to block merging when the Verify job fails.

## Contract

- [Native example](../examples/verify/before.yaml) uses ordered choice routes. The first true guard wins. The last route is an unconditional default. A choice with only next merges paths. BPMN exclusiveGateway uses sequenceFlow XML document order and an explicit default flow ID. Use stable step IDs across versions.
- [Suite](../examples/verify/suite.json) declares types int (signed 64-bit), string and bool. Give each case a unique ID and typed variables. CEL guards must return bool. A reserved integer now starts at case.now in Unix seconds, default 0.
- Each visited service task requires a mock keyed by worker name. Each call advances now by seconds and updates variables with output. Human steps complete immediately unless mocked. Native timers and simulated retry delays advance the virtual clock. CLI simulation is local and makes no calls to real workers. Each version gets fresh inputs.
- Each policy evaluates CEL against the original case variables and clock. Omitting the condition applies it to every case. Violations counts candidate cases with any failing assertion. Untested lists unvisited choice routes. See the examples below.
- Static analysis evaluates integer thresholds and their immediate neighbors, including for conjunctions on one variable. Boundaries lists these probes. Findings describe local first-match behavior. Shadowed means earlier routes cover every matching value. Contradiction means no matching integer. Overlap means some matches were taken earlier. Other forms or more than 64 comparisons per gateway can yield unanalyzed. Probes do not count as workflow cases.
- Native expressions default to CEL. For FEEL, set `spec.expressionLanguage` to `feel` or use the BPMN Zeebe namespace on definitions. FEEL supports integer comparisons against integer literals, string and boolean equality or inequality using `=` and `!=`, and boolean variables and literals. Combine them with `and`, `or` and parentheses. Declare operand types and supply values for the expressions the run evaluates. Dates, functions, and FEEL null semantics are outside this subset.
- Verify supports structured parallel forks and joins, also inside loops. The join takes the latest incoming virtual time. Mock human forms by task ID. See the [review suite](../examples/review-suite.json). The validate and simulate commands and the Structure panel apply the same compile rules as deploy, including type-checked choices; pass undeclared types with `-types`. Use verify to run choices against data.

## Rework loops

Verify simulates the loops the engine runs: a flow back to an earlier step, with parallel blocks, event-based gateways, subprocesses and boundary events inside the loop. When the flow goes back, Verify runs the body of the loop again; entering a subprocess again arms its events again. The loop rules are in [loops](loops.md#quy-tắc-khi-deploy). Each version of each case can visit up to 1,000 steps, including repeated visits. Exceeding the limit stops Verify with an error.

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

## Release assertions

An example suite for `examples/verify/before.yaml` follows. A failed worker attempt costs one second plus a one-second retry delay, then the successful attempt costs two seconds.

```json
{
  "types": {"amount":"int","approved":"bool","paid":"bool"},
  "mocks": {
    "Manager":{"output":{"approved":true}},
    "pay":{"failures":[{"kind":"timeout","seconds":1}],"seconds":2,"output":{"paid":true}}
  },
  "policies":[
    {"when":"amount > 20000000","require":"Manager","before":"Pay","type":"human","maxExecutions":1},
    {"when":"amount > 20000000","at":"Pay","variables":{"approved":true}},
    {"maxSeconds":5,"forbid":"Reject"}
  ],
  "cases":[{"id":"large","variables":{"amount":25000000},
    "expect":{"variables":{"paid":true},"seconds":4}}]
}
```

- `require` checks completion. Interrupted steps do not count. `before` checks prior completion on every visit to the target. Independent parallel branches do not establish order. To require the target to execute too, add a standalone requirement for it. `at` checks process or branch variables on entry before task input mapping. Dotted object paths are allowed. `maxSeconds` bounds total elapsed virtual time.
- Candidate `expect.path` and `expect.decisions` compare exact ordered arrays including repeated visits. Native models have a synthetic `__start`. `expect.variables` checks selected final values. Set `expect.incident` to the failed node ID for an intentional incident. An unexpected incident fails the case.
- Worker mocks accept an ordered list of `error` and `timeout` failures before success. Specify elapsed seconds for each. The default attempt limit is three. Delays double from 1s to a maximum of 256s. Exhaustion stops the simulation at the first incident. These scenarios model elapsed time and control flow. They do not exercise lease recovery, concurrent worker execution or external side effects.
- `Changed` includes path, decisions, mapping, selected worker, resolved assignee, attempts, interruption and timing differences. `Differences` lists structural edits, including on unvisited branches. `failOnChange:true` blocks case changes and flags every case on a structural difference. `failOnMappingChange:true` only adds failures for changed payloads or variables. Coverage counts visited compiled nodes, selectable exclusive/event routes and decision rows on each side. A total of zero means not applicable. Full coverage does not prove equivalence.
- Use `orvex verify -before-dmn old.dmn -after-dmn new.dmn before.bpmn after.bpmn suite.json` for different tables. Repeat flags for multiple documents. Trailing DMN paths apply to both sides.

## Jenkins and required checks

Use the [Jenkinsfile](../examples/ci/Jenkinsfile) on a multibranch agent with Git history, the target branch ref, the JUnit plugin and a pinned Orvex build on PATH. The job reads baseline policies from the merge base and publishes HTML and XML even on violations. The CLI also accepts `-junit results.xml` alongside JSON or `-html`. Invalid models produce a JUnit validation error. Treat reports as sensitive data.

A failed job blocks merging only when the host requires it. A GitHub administrator can apply the [example ruleset](../examples/ci/github-ruleset.json) after checking the status name and existing rules. For Jenkins require the status published by your SCM integration. Protect the pipeline definition. GitLab projects must enable **Pipelines must succeed**.

## Shared runs and approval

In a PostgreSQL-backed engine, open `/verify`, enter a suite name and choose **Run & save version**. **Load history** shows the last 50 runs. **Open** restores both models, the suite and report. **Use baseline + suite** loads an approved candidate as Before and restores its suite while keeping the current After. Changes to Before clear the baseline link. The server resolves the baseline by ID, name and tenant. New suite edits are stored in the new run. An approved baseline is a reviewed snapshot, not a check of the deployed production version.

Under `/api/v1/tenants/:tenant/modeler/verify/runs`:

- `POST` with `{Name, Baseline?, Request:{Before,After,Suite}}` requires `designer` and recomputes results. The response is the ID.
- `GET` with optional `?name=...` lists summaries. `GET /:id` retrieves the snapshot and HTML. Designers and `verify-reviewer` can read.
- `POST /:id/review` with `{"approved":true,"reason":"Reviewed the routing change"}` requires `verify-reviewer`. Admins can perform either role. A distinct actor is mandatory even for admins. Dev mode has a single identity. Use separate OIDC identities for review. Failed runs can only be rejected. Decisions are final through this API and record actor, reason and time. Re-run to revise. Review does not authorize Git merges. It can gate production releases, see below.

Saved inputs and reports persist in PostgreSQL. Use sanitized fixtures, restrict access and plan retention. The CLI and ordinary comparison endpoint do not save history.

## Production gate

Set `ORVEX_REQUIRE_VERIFY=1` on the engine. Publishing to `production` then requires an approved run, saved above, that meets all of these:

- Its After model is exactly the version being promoted.
- Its Before model is exactly the version production runs now. A run of the candidate against itself or against an older baseline does not count. The first production release has no baseline, so only After is matched.
- It has zero violations and was approved by a reviewer other than the author.

Without one, the release request returns 409. Rollbacks are exempt because they restore a version that already shipped. The flag affects only `production`. Matching compares workflow source and format, not DMN tables or suite contents, so the reviewer remains responsible for the suite being meaningful.

## Production replay

Replay turns completed instances into regression cases, so nobody writes the suite by hand. Start the engine with `ORVEX_CAPTURE_OUTPUT=1` before the runs you want to replay. Instances recorded without it lack worker output and are skipped with the reason listed.

```sh
curl -H "Authorization: Bearer $TOKEN" \
  "$ORVEX/api/v1/tenants/$TENANT/replay?process=Order&limit=200&since=2026-12-01T00:00:00Z" > replay.json
```

Parameters: `process` (required), `version` (default: newest version with completed instances), `since` (RFC 3339, by completion time) and `limit` (default 100, maximum 500). Operators only. The response holds `Version`, `Suite` and `Skipped`. Save `Suite` as `suite.json`, then compare the production version (Before) with the candidate (After):

```sh
./orvex verify production.yaml candidate.yaml suite.json
```

Each case replays one instance's start variables and worker outputs. It expects the path, decisions, final variables and duration production produced. A case fails when the candidate would have handled that real instance differently. Because the expectation comes from the recorded run, a deliberate change also fails for the cases it affects, so read the failed cases as a list of who is affected.

Limits:

- Only completed instances of one version. Running and failed instances are not replayed.
- Suites expose real variables and worker output to every operator of the tenant. They are not anonymized. Mask them before storing in Git or sharing.
- Worker errors, retries and message timing are not reproduced beyond what Fixture already covers.
- The suite uses the types of the chosen version. A candidate that adds variables needs those added to the suite by hand.

## Camunda 7 reference run

Use a JDK 21 and Maven in an isolated environment. Only run trusted BPMN because Camunda expressions and delegates may execute code. The adapter runs embedded Camunda 7.24 with H2 and full history, replacing each case's expected path with the observed activity IDs. Preserve IDs during conversion.

```sh
d=examples/verify/camunda7
tmp=$(mktemp -d)
mvn -q -f "$d/pom.xml" dependency:build-classpath -Dmdep.outputFile="$tmp/cp"
java -cp "$(cat "$tmp/cp")" "$d/Reference.java" "$d/order.bpmn" "$d/suite.json" "$tmp/reference.json"
./orvex verify "$d/mapped.bpmn" "$d/mapped.bpmn" "$tmp/reference.json"
```

The fixture tests below, equal and above 10M. Change the mapped threshold to 10000001 and only the above case should fail. This adapter targets synchronous single-token processes and completes user tasks without output. It compares paths only. It does not replay workers, timers, parallel schedules, DMN outputs or production traffic.

### Luật của agent

Suite có thể chứa `ActionCases` để kiểm tra những gì [cổng kiểm soát](action-gate.md#kiểm-tra-luật-bằng-verify) cho phép, và chạy lại các hành động agent đã làm thật trên production.
