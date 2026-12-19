---
description: Hỏi bạn muốn làm gì và chỉ lệnh Orvex phù hợp
argument-hint: "[việc bạn muốn làm]"
---

Route the developer to one Orvex command. If $ARGUMENTS is empty, ask one question: "Bạn muốn làm gì? (sửa lỗi, làm tính năng, chạy song song, review, xem trạng thái, duyệt)". Answer with the command in backticks and one sentence. Do not run it.

Use /orvex:create to design BPMN, /orvex:validate FILE to inspect and /orvex:dry-run FILE to simulate. Use /orvex:feature, /orvex:fix, /orvex:review (team-review.bpmn) or /orvex:release for the corresponding project files. Use /orvex:init for templates including parallel, /orvex:run FILE for custom workflows, /orvex:status RUN to inspect, /orvex:resume RUN to continue, /orvex:approve RUN for human decisions and /orvex:report RUN for evidence. Explain behavior only from the actual workflow.
