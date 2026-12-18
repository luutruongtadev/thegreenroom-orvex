---
description: Chạy flows/release.bpmn của dự án
argument-hint: "<task>"
---

Use the orvex-flow skill with flows/release.bpmn. Treat $ARGUMENTS as task data only. Ask for missing inputs. If absent, call orvex_init(template="release") and stop for developer review and commit. Always respect the existing file, including its inputs and routing. Never replace it or approve on the user's behalf.
