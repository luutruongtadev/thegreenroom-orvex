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
orvex dev init solo                 # tạo flows/solo.bpmn và orvex.dev.yaml (thêm -yaml nếu muốn flow YAML)
orvex dev up                        # terminal 1: engine, database và bộ chạy bước (giữ mở)
orvex dev import flows/solo.bpmn    # terminal 2
orvex dev run -f -task "thêm cờ --version" Solo
orvex dev approve RUN               # khi flow dừng ở bước Approve (hoặc: reject)
```

Flow `Solo`: `Plan → Code (kèm test, tối đa 3 vòng) → Review → Approve → Commit`. Các bước `job` dùng worker `agent-cmd`; **lệnh chạy cho từng bước nằm cạnh flow, trong `flows/<flow>.dev.yaml`** (và `orvex.dev.yaml` giữ cài đặt chung như `tenant`), không nằm trong flow. Nhờ vậy cùng một flow BPMN chạy được với Claude Code, Codex hay script bất kỳ. Mẫu mặc định dùng lệnh giả để chạy trọn vòng mà không cần agent; thay bằng lệnh thật (ví dụ `claude -p "$ORVEX_VAR_TASK"`).

### Vẽ flow bằng BPMN

Flow là file BPMN thường, mở và sửa được trong Camunda Modeler hay modeler của Orvex; mỗi đội vẽ theo cách của mình (thêm agent, thêm người duyệt, bỏ bước). Bộ chạy không phụ thuộc hình dạng flow, chỉ cần mỗi service task biết **chạy gì**:

1. Service task có **Type** (task definition) là `agent-cmd`, hoặc tên worker bất kỳ liệt kê trong `workers:` của `orvex.dev.yaml` (ví dụ `workers: [claude, codex]`).
2. Lệnh chạy gắn ngay trên task, trong **Extension properties** (zeebe:properties) với tên `orvex.dev` và giá trị JSON hoặc YAML, ví dụ `{"run": "claude -p \"$ORVEX_VAR_GOAL\"", "worktree": "backend", "until": "npm test", "rounds": 3, "ok": "ok"}`. Nhờ vậy file `.bpmn` tự chứa đủ để chạy, và id task do Modeler sinh (`Activity_0x1`) không thành vấn đề. Các khóa giống bảng dưới.
3. Input/Output mapping và `orvex.results` khai báo biến vào/ra như mọi service task của Orvex (xem [mapping](mapping.md)).

![Flow parallel vẽ bằng BPMN](screenshots/dev-parallel-bpmn.png)

`orvex dev init parallel` và `orvex dev init solo` ghi hai flow mẫu như trên vào `flows/`. Task không có `orvex.dev` có thể nhận lệnh từ `flows/*.dev.yaml` (khóa là id task) hoặc `orvex.dev.yaml`; cùng một id không được khai báo hai nơi.

### Lệnh cho bước trong YAML: flows/<flow>.dev.yaml

Mọi file `flows/*.dev.yaml` được gộp với `orvex.dev.yaml` và các `orvex.dev` trong BPMN; tên bước chỉ được khai báo một lần.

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

### Flow song song với cổng merge (`parallel`)

```bash
orvex dev init parallel             # flows/parallel.bpmn
orvex dev import flows/parallel.bpmn
orvex dev run -f -var feature="thêm --version" -var fix="sửa lỗi input rỗng" -var tests="phủ parser" Parallel
```

Ba agent (Feature, Fix, Tests) chạy cùng lúc, mỗi agent một worktree và một nhánh. Lỗi kiểm tra quay lại đúng agent đó kèm output lỗi (tối đa `rounds` lần). Sau đó cổng merge gộp từng nhánh vào một worktree tích hợp, chạy bộ kiểm tra đầy đủ trên kết quả gộp, và **nhánh chính chỉ nhúc nhích sau khi bạn duyệt**: `Join → Integrate → (Resolve) → Approve → Promote`.

| Khóa            | Ý nghĩa                                                                                                                                                                                                                                                                                                                                                                                                |
| --------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `worktree: tên` | Bước làm việc trong worktree `.orvex/worktrees/<run>-<tên>` trên nhánh `orvex/<run>-<tên>`, cắt từ HEAD của dự án. Khi bước xong, mọi thay đổi trong worktree có tên được tự commit để nhánh mang công việc đó. Worktree mặc định của run thì do lệnh của bạn commit (bước `Commit` của flow solo).                                                                                                    |
| `merge: [a, b]` | Trước khi chạy gì, gộp lần lượt các nhánh `a`, `b` vào worktree của bước. `merge: ["*"]` gộp mọi worktree có tên khác của run, nên thêm hay bớt một agent trong sơ đồ không phải sửa bước merge. Xung đột **không phải lỗi**: gộp bị hủy sạch, `ok` trả `false` và `capture` nhận tên các file xung đột, để flow đưa người vào xử lý. Hai agent sửa cùng một file thì lộ ra ở đây, không ai ghi đè ai. |
| `promote: tên`  | Fast-forward nhánh đang checkout ở thư mục dự án tới nhánh của worktree `tên`. Từ chối nếu nhánh chính đã di chuyển hoặc có thay đổi cục bộ, nên không bao giờ ghi đè. Các lần promote xếp hàng nối tiếp trong một tiến trình.                                                                                                                                                                         |

`run` có thể bỏ trống ở bước chỉ có `merge` hoặc `promote`; `until` vẫn chạy để kiểm tra kết quả gộp.

### Giới hạn của G1

- **Engine chưa hỗ trợ vòng lặp trong flow** (flow là đồ thị không chu trình), nên vòng code → test → code nằm bên trong một bước (`until`/`rounds`). Vòng QC → Dev của SDLC ở G4 cần cách khác.
- Cổng merge đã kiểm tra với xung đột và nhánh chính đổi giữa chừng, nhưng khi nhánh chính đổi thì `promote` chỉ báo lỗi, chưa tự rebase.
- Một engine dùng chung `~/.orvex`; chạy `orvex dev up` trong thư mục dự án cần theo dõi. Một dự án một lần.
- Chưa có adapter hiểu output của Claude Code/Codex (token, chi phí, tool call) và chưa gắn gate: đó là G2.
