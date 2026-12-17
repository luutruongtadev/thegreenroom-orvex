# Orvex Verify

Run two workflow versions against the same JSON suite from the repository root.

```sh
go build -o orvex ./cmd/orvex
./orvex verify examples/verify/before.yaml examples/verify/before.yaml examples/verify/suite.json
./orvex verify examples/verify/before.yaml examples/verify/after.yaml examples/verify/suite.json > report.json
```

The first command after the build is a passing control. The second comparison deliberately fails. Increasing the review threshold from 10M to 50M changes the paths of 15M, 20M, 25M and 50M. The policy requires Manager for amounts strictly above 20M. Only 25M and 50M violate it.

## Generate boundary cases

```sh
./orvex verify -generate examples/verify/before.yaml examples/verify/after.yaml examples/verify/suite.json > expanded.json
./orvex verify examples/verify/before.yaml examples/verify/after.yaml expanded.json
```

Use a separate output file so shell redirection preserves the input suite. In the Verify dashboard, select **Generate boundary cases**, review the suite, then select **Compare versions** or **Download suite**. The Verify HTTP endpoint accepts the same comparison body with `?generate=1` and returns a suite.

The generator reads direct comparisons of a declared integer variable against an integer literal in both versions' route conditions, decision rules and suite policies. It recognizes CEL and supported FEEL, including comparisons inside logical conditions. For each threshold it proposes the preceding integer, the threshold and the next integer within signed 64-bit range. Use the CLI for integers beyond JavaScript's safe range.

The first case supplies the other variables and virtual clock. With an empty case list the template starts at time zero with empty inputs. The generator takes the Cartesian product of all integer boundary sets and explicit suite domains, with `now` mapped to the initial clock. For example, `"domains": {"approved":[true,false],"country":["VN","SG"]}` combines four pairs with every boundary. Declare both variables in the schema. At most 512 combinations are accepted before duplicate elimination. Split larger sets. Generated cases do not inherit case expectations. Existing cases, policies and mocks stay in the suite. Identical inputs and clock values are skipped. Generated additions are limited to 4 MiB. The Order example adds six cases and reveals two additional missing Manager approvals at 20,000,001 and 49,999,999. The second command therefore exits 1.

Review each generated case before accepting it. Add required inputs and mock outputs for upstream tasks, and check the actual path and Untested routes. A task can overwrite a proposed input before the gateway. Computed operands, nested fields and functions need manual cases. Generation alone does not execute the models or determine expected results.

## CI

Capture stdout as JSON and retain stderr for diagnostics. Exit 0 means all supplied cases passed the candidate policies. Exit 1 indicates a violation or input/execution error. Violations produce a complete report. Input errors stop the run. Path changes and static findings alone are advisory. To test a single version, supply it twice.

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
- `POST /:id/review` with `{"approved":true,"reason":"Reviewed the routing change"}` requires `verify-reviewer`. Admins can perform either role. A distinct actor is mandatory even for admins. Dev mode has a single identity. Use separate OIDC identities for review. Failed runs can only be rejected. Decisions are final through this API and record actor, reason and time. Re-run to revise. Review does not automatically authorize deployment or Git merges.

Saved inputs and reports persist in PostgreSQL. Use sanitized fixtures, restrict access and plan retention. The CLI and ordinary comparison endpoint do not save history.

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
