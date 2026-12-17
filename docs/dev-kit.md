# Orvex Dev Kit

Chạy quy trình làm việc của coding agent (Claude Code, Codex, ...) từ terminal. Không cần UI web. Kế hoạch theo giai đoạn: G0 nền tảng (có trong tài liệu này), G1 adapter generic và flow solo, G2 adapter Claude Code/Codex, G3 TUI, G4 ticket và SDLC, G5 đóng gói.

## G0: engine và database cục bộ

```bash
orvex dev doctor   # kiểm tra môi trường
orvex dev up       # chạy engine (HTTP 127.0.0.1:8788, worker gRPC 127.0.0.1:8789)
```

`orvex dev up` không cần bạn dựng database:

1. Nếu có `DATABASE_URL` thì dùng nó.
2. Nếu máy đã cài PostgreSQL (`PG_BIN`, `pg_ctl` trong PATH, `/usr/lib/postgresql/*`, Homebrew) thì tạo một cluster riêng trong `~/.orvex/pg` (đổi bằng `ORVEX_HOME`), chỉ lắng nghe `127.0.0.1` cổng 54320 (`ORVEX_DEV_PG_PORT`).
3. Còn không thì tải PostgreSQL nhúng từ Maven Central ở lần chạy đầu.

Dữ liệu được giữ giữa các lần chạy. Ctrl-C dừng cả engine lẫn database. PostgreSQL không chạy được bằng root, nên chạy bằng user thường (hoặc đặt `DATABASE_URL`).

Engine ở chế độ dev: chỉ nghe localhost, không đăng nhập, không nạp dữ liệu demo. `~/.orvex/engine.json` ghi địa chỉ và pid để các lệnh sau tìm thấy engine.
