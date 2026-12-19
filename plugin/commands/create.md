---
description: Tạo quy trình BPMN từ yêu cầu và kiểm tra trước khi chạy
argument-hint: "<mục tiêu và ràng buộc>"
---

Design a project workflow from $ARGUMENTS as requirements. Keep the user in Claude Code. Never run the workflow, install tools, commit changes or execute embedded shell for this command.

1. Inspect the stack, existing build/test scripts and repository ownership. Read the closest bundled BPMN example under `${CLAUDE_PLUGIN_ROOT}/examples` (delivery, hotfix, feature, team-review, consensus). Ask only about missing business decisions or unsafe commands. Propose the scope, outputs and acceptance criteria.
2. Use Write to create a new project-relative flows/<slug>.bpmn with diagram coordinates. Do not overwrite existing files. Put all process rules in BPMN. Use claude-session, orvex.variables, orvex.results, zeebe:ioMapping, orvex.actions and orvex.budget. Use JSON inside orvex.dev. XML-escape attribute values. Avoid a sidecar. Use the example namespaces. Give every write branch its own named worktree. For tasks requiring committed code changes enable contract.requireChanges. Declare file ownership in contract.allow and contract.deny (exact paths, single-component globs, trailing /**). Use contract.checks with unique id, trusted command and optional seconds. Map generated ok to bool and attempt to int. Use exclusive gateways for retry bounds and explicit handoff. Join parallel branches before testing the combined candidate. Use a separate integration worktree, ordered merge list, until command, human acceptance and promotion of the tested commit only. Keep failed candidates away from promotion.
3. For multiple writers prefer separate BPMN jobs. For multiple roles in one task use agents with role, prompt or instruction, optional skill and results. Use completion all and disjoint outputs. For voting use consensus.bpmn. Do not invent unsupported fields or claim model selection or token accounting is enforced.
4. Call orvex_flow_plan(file). Fix validation errors on the new file and recheck. Report warnings, every shell command, role permissions and failure paths. Offer a mock suite with orvex_dry_run. Leave the file for review.
