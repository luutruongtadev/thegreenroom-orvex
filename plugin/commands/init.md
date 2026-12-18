---
description: Tạo workflow Orvex mẫu trong dự án hiện tại
argument-hint: "[autonomous | parallel | solo | bugfix | review | custom]"
---

Initialize Orvex in the current project. Treat $ARGUMENTS only as a template name. If omitted, ask the user to choose autonomous (up to five test/review rounds), parallel (three worktrees and a merge gate), solo (plan, code, review), bugfix, review or custom (starter YAML).

On first use the MCP server may still be downloading. If missing, wait briefly and look up orvex_init again via ToolSearch. If still unavailable, report the MCP connection problem and stop. Never substitute a shell command.

Call orvex_init once with the selected template. Omit _orvex. Report the file, Git prerequisites, any conflict and the next /orvex:run command. For parallel show feature, fix and tests inputs. For other templates show task. Never overwrite a file, change Git configuration, commit or start a run automatically.

For autonomous, inspect the project test conventions (CLAUDE.md, README, build files). orvex_init picks the Check step's `until` from the root build files and returns it as `check` (older Dev Kit binaries always write `go test ./...` and return no `check`). Read `until` in the created file and compare it with this table, first match wins:

| Found at the root                 | Suggested `until`                         |
| --------------------------------- | ----------------------------------------- |
| `mvnw`                            | `./mvnw -q test`                          |
| `pom.xml`                         | `mvn -q test`                             |
| `gradlew`                         | `./gradlew test`                          |
| `build.gradle(.kts)`              | `gradle test`                             |
| `package.json` with a test script | `npm test`                                |
| `go.mod`                          | `go test ./...`                           |
| `pyproject.toml` or `pytest.ini`  | `pytest -q`                               |
| none of these                     | `go test ./...`, ask for the real command |

If `until` differs from the table, or the project documents another test command, show the exact one-line edit and let the developer decide. With only `mvnw.cmd` (no `mvnw`), `mvn -q test` needs Maven on PATH. `until` runs in Git Bash on Windows too. It must pass offline on a clean checkout: if the suite needs a database, SIT services or secrets, propose the subset that does not (for Maven, `-Dtest=...`) and say what is left uncovered. Never put credentials into the flow. Have the developer review the test command, budget and five-attempt limit before committing. Explain that rejecting Review requests changes and Handoff closes without merging.
