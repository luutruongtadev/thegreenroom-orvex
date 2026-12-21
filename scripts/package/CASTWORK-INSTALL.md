# Cài Castwork cho Claude Code

Thư mục này là một marketplace của Claude Code, có sẵn plugin `castwork`. Không cần mạng để cài. Cần Claude Code CLI và Git (trên Windows là Git for Windows).

Có hai loại gói:

- `castwork-plugin-<os>-<arch>-<version>.zip`: có binary `orvex` cho máy của bạn và bản Castwork cho Node.js. Plugin chạy binary. Nếu binary không chạy được, ví dụ bị policy của máy chặn, plugin chuyển sang Node.js.
- `castwork-plugin-node-<version>.zip`: không có file exe nào, dùng cho mọi hệ điều hành. Plugin luôn chạy Castwork trên Node.js. Cần Node.js 22.16 trở lên trong PATH.

Bản cho Node.js là cùng mã Castwork, biên dịch sang WebAssembly. Node.js chạy file `castwork.mjs`, `sandbox.mjs` và `castwork.wasm` trong `castwork-plugin/scripts/castwork-node`. Launcher kiểm tra SHA-256 của ba file với `NODE_SHA256SUMS` trước khi chạy.

## Cài

1. Giải nén vào một thư mục cố định, ví dụ `C:\Users\<bạn>\castwork-plugin` hoặc `~/castwork-plugin`. Trên Windows, sau khi giải nén chạy trong PowerShell: `Get-ChildItem -Recurse <thư mục> | Unblock-File`.
2. Nếu đã cài Castwork từ GitHub, gỡ trước vì cùng tên marketplace: `/plugin uninstall castwork@orvex-dev-kit` và `/plugin marketplace remove orvex-dev-kit`.
3. Trong Claude Code (dùng `/` kể cả trên Windows):

   ```text
   /plugin marketplace add C:/Users/<bạn>/castwork-plugin
   /plugin install castwork@orvex-dev-kit
   /reload-plugins
   ```

4. Mở `/mcp` và kiểm tra `plugin:castwork:castwork` ở trạng thái Connected. Dùng `/castwork:setup` để chọn MCP server cho codemode.

## Chọn cách chạy

Đặt `CASTWORK_RUNTIME` trước khi mở Claude Code: `auto` (mặc định với gói có binary), `native` (chỉ dùng binary) hoặc `node` (chỉ dùng Node.js).

Tài liệu đầy đủ: https://github.com/luutruongtadev/thegreenroom-orvex/blob/main/docs/castwork.md
