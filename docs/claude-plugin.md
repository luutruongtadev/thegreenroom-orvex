# Orvex Dev Kit trong Claude Code

## Kiểm chứng giao thức

Đã thử Claude Code 2.1.352 bằng API mô hình giả lập trên loopback. CLI thực thi hook thật. Với Bash, PreToolUse có `session_id`, `cwd`, `tool_name`, `tool_input` và `tool_use_id`. Khi gọi Agent, hook trong subagent có thêm `agent_id` và `agent_type`, dùng chung phiên và có thể trùng thư mục với phiên chính. Vì vậy mỗi bước cần gắn với cặp phiên và agent. Mỗi lượt gọi tool dùng ID riêng để đối chiếu kết quả.

Tham khảo [manifest](https://code.claude.com/docs/en/plugins-reference), [marketplace](https://code.claude.com/docs/en/plugin-marketplaces) và [hook](https://code.claude.com/docs/en/hooks). Chỉ manifest nằm trong thư mục metadata của plugin. Claude Code tự tìm cấu hình MCP, hook, skill và lệnh ở thư mục gốc plugin.
