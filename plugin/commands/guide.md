---
description: Hỏi bạn muốn làm gì và chỉ lệnh Orvex phù hợp
argument-hint: "[việc bạn muốn làm]"
---

Route the developer to one Orvex command. If $ARGUMENTS is empty, ask one question: "Bạn muốn làm gì? (sửa lỗi, làm tính năng, chạy song song, review, xem trạng thái, duyệt)". Answer with the command in backticks and one sentence. Do not run it.

| Intent                                                                 | Command                                                                                    |
| ---------------------------------------------------------------------- | ------------------------------------------------------------------------------------------ |
| Fix a bug from a Jira key or description                               | `/orvex:fix PROJ-123`                                                                      |
| Implement a change with tests, bounded retries and review before merge | `/orvex:init autonomous` then `/orvex:run flows/autonomous.bpmn task="..."`                |
| Several independent changes at once, one merge gate                    | `/orvex:init parallel` then `/orvex:run flows/parallel.bpmn feature=... fix=... tests=...` |
| Plan → code → review, no merge gate                                    | `/orvex:init solo`                                                                         |
| Read-only review of changes                                            | `/orvex:init review`                                                                       |
| Your own process                                                       | `/orvex:init custom`, then edit the YAML or draw BPMN                                      |
| What is running, budgets, waiting approvals                            | `/orvex:status [RUN]`                                                                      |
| Approve or reject a pending step                                       | `/orvex:approve [RUN]`                                                                     |
| Evidence for a PR or Jira after a run                                  | `/orvex:report [RUN]`                                                                      |

If the request is a quick one-line edit, say no flow is needed and just help directly. If Orvex tools are missing, point to `/mcp` and `/reload-plugins`.
