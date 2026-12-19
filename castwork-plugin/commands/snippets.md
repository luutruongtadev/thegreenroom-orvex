---
description: Xem và duyệt snippet của Castwork
argument-hint: "[ID]"
---

Call the castwork `snippets` tool with action `mine`, then `list` (or `show` for $ARGUMENTS). For each candidate show its parameters, the tools it calls, how many replays of earlier runs pass, and its code. Ask the person whether to approve it and under which lower-case name, or to reject it. Only after their answer call `approve_snippet` with the id, the name and a one-line description, or `snippets` with action `reject`. A `failed` candidate cannot be approved: explain the replay error instead.
