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

## G1: flow solo chạy bằng lệnh trong git worktree

```bash
cd my-project                       # một git repo có ít nhất một commit
orvex dev init solo                 # tạo flows/solo.yaml và orvex.dev.yaml
orvex dev up                        # terminal 1: engine, database và bộ chạy bước (giữ mở)
orvex dev import flows/solo.yaml    # terminal 2
orvex dev run -f -task "thêm cờ --version" Solo
orvex dev approve RUN               # khi flow dừng ở bước Approve (hoặc: reject)
```

Flow `Solo`: `Plan → Code (kèm test, tối đa 3 vòng) → Review → Approve → Commit`. Các bước `job` dùng worker `agent-cmd`; **lệnh chạy cho từng bước nằm trong `orvex.dev.yaml`**, không nằm trong flow. Nhờ vậy cùng một flow BPMN chạy được với Claude Code, Codex hay script bất kỳ. Mẫu mặc định dùng lệnh giả để chạy trọn vòng mà không cần agent; thay bằng lệnh thật (ví dụ `claude -p "$ORVEX_VAR_TASK"`).

### orvex.dev.yaml

| Khóa của bước     | Ý nghĩa                                                                                                                                                                                                                                   |
| ----------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `run`             | Lệnh shell. Biến của flow đến dưới dạng `ORVEX_VAR_<TÊN>`, cộng `ORVEX_RUN`, `ORVEX_STEP`, `ORVEX_WORKTREE`. Giá trị chỉ là biến môi trường, không bao giờ được ghép vào chuỗi lệnh, nên task chứa dấu nháy hay `$(...)` không chạy được. |
| `until`, `rounds` | Lệnh kiểm tra (ví dụ test). Khi nó lỗi, `run` chạy lại, tối đa `rounds` lần, với `ORVEX_ROUND` và kết quả lỗi trong `ORVEX_FEEDBACK` để agent sửa.                                                                                        |
| `ok`              | Tên kết quả bool. Có `until` thì là "kiểm tra có qua không"; không có thì là "lệnh thoát 0". Thoát khác 0 khi có `ok` là một câu trả lời để flow rẽ nhánh, không phải lỗi job.                                                            |
| `capture`         | Tên kết quả chuỗi nhận phần cuối của output (32 KB).                                                                                                                                                                                      |
| `timeout`         | Dừng lệnh và mọi tiến trình con (mặc định 30 phút).                                                                                                                                                                                       |
| `env`             | Biến môi trường cố định.                                                                                                                                                                                                                  |

Không có `ok` mà lệnh thoát khác 0 thì job lỗi và engine thử lại theo `retries` của bước.

### Worktree và log

- Mỗi run có worktree riêng ở `.orvex/worktrees/<8 ký tự đầu của run>` trên nhánh `orvex/<8 ký tự>`, nên nhánh chính không bị đụng. Duyệt xong thì merge nhánh đó, rồi `git worktree remove`. `.orvex/` tự được đưa vào `.git/info/exclude`.
- Ngoài git repo (hoặc `worktree: false`) các bước chạy ngay trong thư mục dự án.
- `orvex dev logs RUN [BƯỚC]` đọc output đầy đủ ở `.orvex/runs/<run>/<bước>.log`. Mỗi lệnh cũng là một span `tool` trong activity tracing của engine.

### Giới hạn của G1

- **Engine chưa hỗ trợ vòng lặp trong flow** (flow là đồ thị không chu trình), nên vòng code → test → code nằm bên trong một bước (`until`/`rounds`). Vòng QC → Dev của SDLC ở G4 cần cách khác.
- Một engine dùng chung `~/.orvex`; chạy `orvex dev up` trong thư mục dự án cần theo dõi. Một dự án một lần.
- Chưa có adapter hiểu output của Claude Code/Codex (token, chi phí, tool call) và chưa gắn gate: đó là G2.
