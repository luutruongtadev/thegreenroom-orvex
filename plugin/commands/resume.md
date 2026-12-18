---
description: Tiếp tục một run Orvex từ trạng thái đã lưu
argument-hint: RUN
---

Use the orvex-flow skill with orvex_run_status for $ARGUMENTS. Ask for a missing run ID. Never start another run. Show completed roles, outstanding work and any live lease. Do not take over active assignments. Only for a pending recover entry and with explicit human confirmation, call orvex_recover with its run, step and exact recover value as key. Refresh status before delegating remaining work.

If an entry in assignments is abandoned, first have the developer confirm all workers on that step have stopped and explicitly request release. Call orvex_release_step(run, step, key) with the current assignment key. This stops local renewal for the entire task. Wait for lease expiry and refresh status. Never discard worktrees, reset Git or delete local run data.
