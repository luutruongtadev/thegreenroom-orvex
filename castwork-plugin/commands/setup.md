---
description: Thêm MCP server vào Castwork
argument-hint: "[server...]"
---

Help the person choose which MCP servers Castwork's codemode should reach. Read the project's `.mcp.json` and `~/.castwork/config.json` if they exist, and run `claude mcp list` to see the other servers. Castwork runs stdio servers only (those with a `command`); say which ones cannot be added. If $ARGUMENTS names servers, propose those; otherwise list the candidates and ask. Each connector name must be a JavaScript identifier other than cast, console or snippet: turn `my-db` into `my_db`. Show the exact JSON you will write, and write `~/.castwork/config.json` (mode 600, keeping its other entries and `rules`) only after the person agrees. Never copy secrets from the environment into the file; keep `env` entries as the servers already had them. Then ask the person to reconnect the castwork server in `/mcp`. Mention that a server can stay in Claude Code too; to save context they may remove it there once codemode reaches it.
