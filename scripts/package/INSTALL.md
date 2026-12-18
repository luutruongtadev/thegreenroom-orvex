# Cài Orvex Dev Kit cho Claude Code

Thư mục này là một marketplace của Claude Code, có sẵn plugin `orvex` và binary cho máy của bạn. Không cần mạng để cài, không cần Go hay Node.js. Cần Claude Code CLI và Git (trên Windows là Git for Windows).

## Cách nhanh nhất: cài từ GitHub, không cần file zip này

Nếu máy vào được GitHub, gõ trong phiên Claude Code:

```text
/plugin marketplace add luutruongtadev/thegreenroom-orvex
/plugin install orvex@orvex-dev-kit
```

Plugin tự tải binary đúng hệ điều hành và CPU lần đầu MCP kết nối. Dùng file zip này khi máy không tải được từ GitHub hoặc cần cài một bản cố định.

## Cài từ file zip

1. Giải nén file zip vào một thư mục cố định và giữ nguyên thư mục đó, ví dụ `C:\Users\<bạn>\orvex-plugin` hoặc `~/orvex-plugin`. Trên Windows, sau khi giải nén chạy trong PowerShell: `Get-ChildItem -Recurse <thư mục> | Unblock-File`.
2. Nếu đã cài Orvex từ GitHub trước đó, gỡ ra trước vì cùng tên marketplace:

   ```text
   /plugin uninstall orvex@orvex-dev-kit
   /plugin marketplace remove orvex-dev-kit
   ```

3. Trong Claude Code, trỏ tới thư mục chứa file này (dùng `/` kể cả trên Windows):

   ```text
   /plugin marketplace add C:/Users/<bạn>/orvex-plugin
   /plugin install orvex@orvex-dev-kit
   /reload-plugins
   ```

4. Mở `/mcp` và kiểm tra `plugin:orvex:orvex` ở trạng thái Connected. Bắt đầu với `/orvex:init`.

## Cập nhật

Giải nén bản mới đè lên cùng thư mục, rồi chạy `/plugin marketplace update orvex-dev-kit`, cập nhật Orvex trong `/plugin` và `/reload-plugins`.

## Database

Orvex không dùng DATABASE_URL của dự án. Nếu máy có PostgreSQL, Orvex tạo một cluster riêng dưới `~/.orvex/pg`. Nếu không, lần đầu sẽ tải PostgreSQL nhúng (Windows trên ARM không có bản nhúng, cần cài PostgreSQL). Muốn dùng database riêng, đặt `ORVEX_PLUGIN_DATABASE_URL` trước khi mở Claude Code. Không trỏ tới production.

Tài liệu đầy đủ: https://github.com/luutruongtadev/thegreenroom-orvex/blob/main/docs/claude-plugin.md
