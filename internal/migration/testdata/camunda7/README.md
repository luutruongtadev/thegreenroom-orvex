# Camunda 7 public fixtures

These unmodified fixtures come from the Apache-2.0 licensed [Camunda BPM examples](https://github.com/camunda/camunda-bpm-examples/tree/6c7f4c4adb4beb9a2f5d4c5e49fc1ddfc6dab3fc) at commit `6c7f4c4adb4beb9a2f5d4c5e49fc1ddfc6dab3fc`. The Apache-2.0 license text is in the repository root.

| Fixture | Upstream path | Assessment coverage |
| --- | --- | --- |
| loanApproval.bpmn | `deployment/embedded-spring-rest/src/main/resources/loanApproval.bpmn` | Java delegate |
| invoiceApproval.bpmn | `usertask/task-camunda-forms/src/main/resources/invoiceApproval.bpmn` | Start form, task form and assignee |
| loan-granting.bpmn | `spring-boot-starter/external-task-client/loan-granting-spring-boot-webapp/src/main/resources/bpmn/loan-granting.bpmn` | External workers, script mapping, multi-instance, JUEL and timer start |
