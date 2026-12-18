---
description: Mô phỏng đường đi BPMN bằng kết quả giả lập
argument-hint: FILE [SUITE.json]
---

Use $ARGUMENTS as project paths. Call orvex_flow_plan(file). Read the specified Verify suite or construct mock cases with typed inputs and outputs for success and failure. Use per-case Mocks keyed by step or worker, with Visits for repeats. Call orvex_dry_run(file, suite) with the JSON object. Show actual simulated paths, missing mocks, errors and untested branches. Do not start workers, execute model commands, deploy, change project files or claim the checks ran.
