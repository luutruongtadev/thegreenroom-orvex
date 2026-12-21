---
description: Xem bước, ngân sách và yêu cầu duyệt
argument-hint: "[RUN]"
---

Call orvex_run_status for $ARGUMENTS or the current run. If the run ID is not in $ARGUMENTS or this conversation, run `git worktree list` and mention any `.orvex/worktrees/<prefix>-*` entries as runs that may still be open, then ask for the full run ID. Summarize active steps, agents by role, role_results, any recoverable lease, approvals and budget. End with the one next action for the developer, e.g. `/orvex:approve <RUN>`, continue the claimed step, or `/orvex:report <RUN>` when the run finished.
