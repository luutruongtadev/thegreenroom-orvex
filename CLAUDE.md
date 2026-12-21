# Nguyên tắc sản phẩm

## Orvex Dev Kit bổ sung cho AI coding agent, không thay thế nó

Nguyên tắc này áp dụng cho **Orvex Dev Kit** (`orvex dev`, `internal/devkit`, [docs/dev-kit.md](docs/dev-kit.md)), phần dành cho developer dùng coding agent. Nó **không** áp dụng cho toàn bộ sản phẩm: workflow engine, Verify, Embedded Platform, Console và các SDK worker giữ định vị riêng của chúng.

Developer làm việc trong Claude Code (hoặc Codex, Cursor...). Dev Kit là **một phần của việc dùng agent đó**: một skill, một connector (MCP), một hook, đóng gói thành plugin. Dev Kit không phải là một agent, một giao diện thay thế, hay một chương trình bọc ngoài điều khiển agent.

Khi thiết kế hoặc review một tính năng của Dev Kit, hỏi:

1. **Người dùng có ở lại trong Claude Code không?** Tính năng nên dùng được ngay trong phiên Claude Code đang mở (tool MCP, skill, slash command, hook, status line). Một cửa sổ riêng, một dashboard riêng, hay một lệnh bắt người dùng rời agent là dấu hiệu sai hướng.
2. **Agent có phải là người làm việc không?** Claude Code tự làm phần việc (đọc, sửa code, chạy test). Dev Kit, dựa trên engine của Orvex, giữ thứ agent không tự giữ được: quy trình (BPMN/YAML) và trạng thái của nó, luật cho phép tool call, người duyệt, ngân sách, cổng merge, lịch sử để kiểm tra lại.
3. **Có đang làm lại thứ agent đã có không?** Worktree, subagent, permission mode, chạy song song, telemetry đã có trong Claude Code thì dùng lại hoặc nối vào, không xây bản thứ hai.
4. **Chế độ headless** (Dev Kit tự gọi `claude -p` cho CI, chạy đêm, nhiều agent song song không người ngồi) là phụ, không phải cách dùng chính, và không được định hình sản phẩm.

## Castwork theo cùng nguyên tắc

**Castwork** (`orvex cast`, `internal/cast`, [docs/castwork.md](docs/castwork.md)) là sản phẩm riêng cho coding agent: một MCP server cho agent viết code gọi tool trong sandbox local, ghi log và tự đề xuất snippet. Nó dùng chung binary và repo với Orvex, và theo đúng bốn câu hỏi trên: agent tự viết code; Castwork giữ log, luật, người duyệt, replay và snippet. Castwork phải chạy được một mình, không cần PostgreSQL hay flow của Dev Kit.

## Cách làm việc trong repo

- Phát triển trên nhánh được giao; chỉ push main khi được yêu cầu.
- Kiểm tra: `gofmt -l .`, `go vet ./...`, `ORVEX_TEST_DB=... go test ./...`, `npx prettier --check` cho docs và frontend.
- Castwork cho Node.js: `cd castwork-node && npm ci && node build.mjs && npm test`. Mọi sản phẩm phát hành cùng tag `orvex-vX.Y.Z`, xem [docs/products.md](docs/products.md).
- Tài liệu viết tiếng Việt, trong `docs/`.
