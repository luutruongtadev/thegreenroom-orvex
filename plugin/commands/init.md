---
description: Tạo workflow Orvex mẫu trong dự án hiện tại
argument-hint: "[parallel | solo | bugfix | review | custom]"
---

Initialize Orvex in the current project. Treat $ARGUMENTS only as a template name. If omitted, ask the user to choose parallel (three worktrees and a merge gate), solo (plan, code, review), bugfix, review or custom (starter YAML).

On first use the MCP server may still be downloading. If missing, wait briefly and look up orvex_init again via ToolSearch. If still unavailable, report the MCP connection problem and stop. Never substitute a shell command.

Call orvex_init once with the selected template. Omit _orvex. Report the file, Git prerequisites, any conflict and the next /orvex:run command. For parallel show feature, fix and tests inputs. For other templates show task. Never overwrite a file, change Git configuration, commit or start a run automatically.
