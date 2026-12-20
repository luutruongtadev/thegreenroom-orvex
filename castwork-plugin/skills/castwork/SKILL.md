---
name: castwork
description: Use the codemode tool when a task takes several MCP tool calls or returns large data, such as reading many files, querying then writing a report, or changing many records. Also when a codemode run is paused for approval or proposes a snippet.
---

The `codemode` tool runs TypeScript that calls MCP tools in a local sandbox. Prefer it to calling those tools one by one when a task takes several calls or returns large data.

- Do the work inside the code (loop, filter, join, write) and return only the answer. To learn the shape of data, return a sample.
- Find tools and tested snippets with `cast.search("words")`, read their types with `cast.describe("ns.tool")`, and call a snippet with `cast.run("name", input)`.
- A result too large to return comes with a handle: read parts of it with `cast.peek(handle, { path, offset, limit })`.
- Wrap values that change between runs, such as `Date.now()` and random numbers, in `cast.step("name", () => value)`.
- A run that stops `over budget` hit a limit the person set in `limits` of the config. Do the work in fewer calls or tell them; do not split it into runs to get around the limit.

A call that needs approval may be put to the person directly by the client while the run waits; their answer comes back as the call's result or a `rejected by a person` error. When the outcome is `paused`, a call waits for the person. Tell them what the call does and why, with its arguments, and ask. Call `approve` only after they agree, or `reject` with their reason. Claude Code asks them to confirm `approve`. Never approve on your own judgment.

When a run's logs mention a snippet candidate, or the person wants to reuse code, use the `snippets` tool: show the candidate's code and replay results to the person. Call `approve_snippet` only after they agree.

Connectors are the MCP servers in `~/.castwork/config.json`, in the same `mcpServers` form as Claude Code's `.mcp.json`. `/castwork:setup` helps add them.
