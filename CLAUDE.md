# Nguyên tắc sản phẩm

## Orvex bổ sung cho AI coding agent, không thay thế nó

Developer làm việc trong Claude Code (hoặc Codex, Cursor...). Orvex là **một phần của việc dùng agent đó**: một skill, một connector (MCP), một hook, đóng gói thành plugin. Orvex không phải là một agent, một giao diện thay thế, hay một chương trình bọc ngoài điều khiển agent.

Khi thiết kế hoặc review một tính năng, hỏi:

1. **Người dùng có ở lại trong Claude Code không?** Tính năng nên dùng được ngay trong phiên Claude Code đang mở (tool MCP, skill, slash command, hook, status line). Một cửa sổ riêng, một dashboard riêng, hay một lệnh bắt người dùng rời agent là dấu hiệu sai hướng.
2. **Agent có phải là người làm việc không?** Claude Code tự làm phần việc (đọc, sửa code, chạy test). Orvex giữ thứ agent không tự giữ được: quy trình (BPMN/YAML) và trạng thái của nó, luật cho phép tool call, người duyệt, ngân sách, cổng merge, lịch sử để kiểm tra lại.
3. **Có đang làm lại thứ agent đã có không?** Worktree, subagent, permission mode, chạy song song, telemetry đã có trong Claude Code thì dùng lại hoặc nối vào, không xây bản thứ hai.
4. **Chế độ headless** (Orvex tự gọi `claude -p` cho CI, chạy đêm, nhiều agent song song không người ngồi) là phụ, không phải cách dùng chính, và không được định hình sản phẩm.

## Cách làm việc trong repo

- Phát triển trên nhánh được giao; chỉ push main khi được yêu cầu.
- Kiểm tra: `gofmt -l .`, `go vet ./...`, `ORVEX_TEST_DB=... go test ./...`, `npx prettier --check` cho docs và frontend.
- Tài liệu viết tiếng Việt, trong `docs/`.
