---
description: Tạo workflow Orvex mẫu trong dự án hiện tại
argument-hint: "[delivery | hotfix | consensus | feature | fix | team-review | release | autonomous | parallel | solo | bugfix | review | custom]"
---

Initialize Orvex in the current project. Treat $ARGUMENTS only as a template name. If omitted, ask which template in the argument hint to use.

On first use the MCP server may still be downloading. If missing, wait briefly and look up orvex_init again via ToolSearch. If still unavailable, report the MCP connection problem and stop. Never substitute a shell command.

Call orvex_init once with the selected template. Omit _orvex. Report the file, Git prerequisites, any conflict and the next /orvex:run command. For parallel show feature, fix and tests inputs. For other templates show task. Never overwrite a file, change Git configuration, commit or start a run automatically.

If check is returned, show it and compare it to the project test conventions. Ask the developer to review commands, permissions, budgets and routing before committing. Only use trusted checks on clean checkouts.
