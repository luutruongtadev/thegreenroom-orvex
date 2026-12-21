# Orvex Dev Kit

> **[Dùng Dev Kit trong Claude Code](claude-plugin.md)**. Cài plugin bằng `/plugin marketplace add luutruongtadev/thegreenroom-orvex` rồi `/plugin install orvex@orvex-dev-kit`, sau đó gọi `/orvex:run` để Claude tự thực hiện các bước. MCP mở Engine và PostgreSQL trong phiên. Hook áp dụng luật của bước đang giữ. [Nguyên tắc sản phẩm](../CLAUDE.md) áp dụng riêng cho Dev Kit.

Phần dưới mô tả chế độ **headless** G0–G2 cho CI hoặc chạy tự động. Trong chế độ này bộ chạy tự gọi CLI của agent.

## G0: engine và database cục bộ

```bash
orvex dev doctor   # kiểm tra môi trường
orvex dev up       # chạy engine (HTTP 127.0.0.1:8788, worker gRPC 127.0.0.1:8789)
```

`orvex dev up` không cần bạn dựng database:

1. Nếu có `DATABASE_URL` thì dùng nó.
2. Nếu máy đã cài PostgreSQL (`PG_BIN`, `pg_ctl` trong PATH, `/usr/lib/postgresql/*`, Homebrew, trên Windows là `C:\Program Files\PostgreSQL\*\bin`) thì tạo một cluster riêng trong `~/.orvex/pg` (đổi bằng `ORVEX_HOME`), chỉ lắng nghe `127.0.0.1` cổng 54320 (`ORVEX_DEV_PG_PORT`).
3. Còn không thì tải PostgreSQL nhúng từ Maven Central ở lần chạy đầu.

Dữ liệu được giữ giữa các lần chạy. Ctrl-C dừng cả engine lẫn database. PostgreSQL không chạy được bằng root, nên chạy bằng user thường (hoặc đặt `DATABASE_URL`).

Engine ở chế độ dev: chỉ nghe localhost, không đăng nhập, không nạp dữ liệu demo. `~/.orvex/engine.json` ghi địa chỉ và pid để các lệnh sau tìm thấy engine.

### Windows

Dev Kit chạy trên Windows 10 trở lên, amd64 và arm64, không cần WSL.

- **Lệnh `run` và `until`** chạy bằng bash của Git for Windows (Claude Code trên Windows cũng cần Git for Windows), nên flow viết cho `sh` như `test -s file` và `$ORVEX_VAR_GOAL` chạy giống trên Linux và macOS. Orvex tìm bash qua `ORVEX_SHELL`, `CLAUDE_CODE_GIT_BASH_PATH`, rồi thư mục cài Git. Không có Git Bash thì dùng `cmd.exe /c`; đặt `ORVEX_SHELL=cmd` để luôn dùng `cmd.exe`. `orvex dev doctor` in ra shell đang dùng.
- **Hết giờ** (`timeout`) dừng cả cây tiến trình của bước bằng Job Object. Windows không có tín hiệu dừng nhẹ nhàng như SIGTERM, nên các tiến trình bị dừng ngay.
- **PostgreSQL** gắn với tiến trình `orvex`: khi Claude Code tắt MCP server hoặc `orvex dev up` bị dừng đột ngột, database dừng theo thay vì giữ cổng. Lần sau PostgreSQL tự phục hồi.
- Nếu `claude` được cài qua npm (`claude.cmd`), Go từ chối truyền prompt có ký tự đặc biệt cho file `.cmd`. Dùng bản cài native (`claude.exe`) hoặc đặt `bin` của bước.

## G1: chạy flow của bạn, mỗi bước là một lệnh trong git worktree

**File flow là nguồn duy nhất.** Tool không biết trước flow nào: bạn vẽ flow (BPMN, YAML hay JSON) theo cách của đội mình, `orvex dev run` chạy đúng theo file đó.

```bash
cd my-project                        # một git repo có ít nhất một commit
orvex dev init                       # tạo orvex.dev.yaml và thư mục flows/
orvex dev up                         # terminal 1: engine, database và bộ chạy bước (giữ mở)
orvex dev run -f -var task="thêm cờ --version" flows/my-flow.bpmn   # terminal 2
orvex dev approve RUN                # khi flow dừng ở một bước của người (hoặc: reject)
```

`orvex dev run FILE` nạp file vào engine nếu nó đổi so với lần trước (không đổi thì dùng lại bản đã nạp), rồi chạy. `-var` truyền biến đầu vào của flow; `-task T` là viết tắt của `-var task=T`. Đã nạp rồi thì cũng chạy được bằng tên process: `orvex dev run MyFlow`.

Muốn có chỗ bắt đầu, `orvex dev init -example solo` hoặc `-example parallel` chép một flow mẫu vào `flows/` (thêm `-yaml` để lấy bản YAML). Mẫu chỉ là ví dụ, không bắt buộc. Mẫu dùng lệnh giả để chạy trọn vòng mà không cần agent; thay bằng lệnh thật (ví dụ `claude -p "$ORVEX_VAR_TASK"`).

Ví dụ `solo`: `Plan → Code (kèm test, tối đa 3 vòng) → Review → Approve → Commit`.

### Vẽ flow bằng BPMN

Flow là file BPMN thường, mở và sửa được trong Camunda Modeler hay modeler của Orvex; mỗi đội vẽ theo cách của mình (thêm agent, thêm người duyệt, bỏ bước). Bộ chạy không phụ thuộc hình dạng flow, chỉ cần mỗi service task biết **chạy gì**:

1. Service task có **Type** (task definition) là `agent-cmd`, hoặc tên worker bất kỳ liệt kê trong `workers:` của `orvex.dev.yaml` (ví dụ `workers: [claude, codex]`).
2. Lệnh chạy gắn ngay trên task, trong **Extension properties** (zeebe:properties) với tên `orvex.dev` và giá trị JSON hoặc YAML, ví dụ `{"run": "claude -p \"$ORVEX_VAR_GOAL\"", "worktree": "backend", "until": "npm test", "rounds": 3, "ok": "ok"}`. Nhờ vậy file `.bpmn` tự chứa đủ để chạy, và id task do Modeler sinh (`Activity_0x1`) không thành vấn đề. Các khóa giống bảng dưới.
3. Input/Output mapping và `orvex.results` khai báo biến vào/ra như mọi service task của Orvex (xem [mapping](mapping.md)).

![Flow parallel vẽ bằng BPMN](screenshots/dev-parallel-bpmn.png)

Task không có `orvex.dev` có thể nhận lệnh từ `flows/*.dev.yaml` (khóa là id task) hoặc `orvex.dev.yaml`; cùng một id không được khai báo hai nơi.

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

### Ví dụ song song với cổng merge (`parallel`)

```bash
orvex dev init -example parallel    # chép flows/parallel.bpmn (sơ đồ ở trên)
orvex dev run -f -var feature="thêm --version" -var fix="sửa lỗi input rỗng" -var tests="phủ parser" flows/parallel.bpmn
```

Ba agent (Feature, Fix, Tests) chạy cùng lúc, mỗi agent một worktree và một nhánh. Lỗi kiểm tra quay lại đúng agent đó kèm output lỗi (tối đa `rounds` lần). Sau đó cổng merge gộp từng nhánh vào một worktree tích hợp, chạy bộ kiểm tra đầy đủ trên kết quả gộp, và **nhánh chính chỉ nhúc nhích sau khi bạn duyệt**: `Join → Integrate → (Resolve) → Approve → Promote`.

| Khóa            | Ý nghĩa                                                                                                                                                                                                                                                                                                                                                                                                |
| --------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `worktree: tên` | Bước làm việc trong worktree `.orvex/worktrees/<run>-<tên>` trên nhánh `orvex/<run>-<tên>`, cắt từ HEAD của dự án. Khi bước xong, mọi thay đổi trong worktree có tên được tự commit để nhánh mang công việc đó. Worktree mặc định của run thì do lệnh của bạn commit (bước `Commit` của flow solo).                                                                                                    |
| `merge: [a, b]` | Trước khi chạy gì, gộp lần lượt các nhánh `a`, `b` vào worktree của bước. `merge: ["*"]` gộp mọi worktree có tên khác của run, nên thêm hay bớt một agent trong sơ đồ không phải sửa bước merge. Xung đột **không phải lỗi**: gộp bị hủy sạch, `ok` trả `false` và `capture` nhận tên các file xung đột, để flow đưa người vào xử lý. Hai agent sửa cùng một file thì lộ ra ở đây, không ai ghi đè ai. |
| `promote: tên`  | Fast-forward nhánh đang checkout ở thư mục dự án tới nhánh của worktree `tên`. Từ chối nếu nhánh chính đã di chuyển hoặc có thay đổi cục bộ, nên không bao giờ ghi đè. Các lần promote xếp hàng nối tiếp trong một tiến trình.                                                                                                                                                                         |

`run` có thể bỏ trống ở bước chỉ có `merge` hoặc `promote`; `until` vẫn chạy để kiểm tra kết quả gộp.

### Giới hạn của G1

- Vòng code → test → code ngắn nằm bên trong một bước (`until`/`rounds`). Vòng dài hơn, như QC trả về Dev, vẽ bằng một mũi tên đi lùi trong flow ([vòng lặp](loops.md)); vòng lặp đó có thể chứa cả các bước song song.
- Cổng merge đã kiểm tra với xung đột và nhánh chính đổi giữa chừng, nhưng khi nhánh chính đổi thì `promote` chỉ báo lỗi, chưa tự rebase.
- Một engine dùng chung `~/.orvex`; chạy `orvex dev up` trong thư mục dự án cần theo dõi. Một dự án một lần.
- Xem G2 để bật adapter và gate trong chế độ headless.

## G2: điều khiển Claude Code và Codex, cổng kiểm soát, ngân sách

Thay `run` bằng `agent` để bộ chạy tự điều khiển agent và đọc luồng sự kiện của nó:

```yaml
# flows/my.dev.yaml, hoặc cùng các khóa đó trong orvex.dev của service task BPMN
steps:
  Code:
    agent: claude # hoặc codex
    prompt: "Sửa lỗi: ${bug}" # ${tên} là biến của flow; thêm ${round}, ${feedback}, ${step}, ${worktree}
    gate: true # mọi tool call đi qua luật actions của bước
    until: npm test # lỗi thì chạy lại, kèm output lỗi
    rounds: 3
    ok: tested
    capture: answer # câu trả lời cuối của agent
    model: claude-sonnet-5-5 # tùy chọn; args: [...] thêm tham số, bin: đường dẫn chương trình
```

- **Prompt** đến agent như một tham số duy nhất, không qua shell, nên biến chứa `$(...)` hay `--cờ` không chạy được và không thành cờ. Khi `until` lỗi, output lỗi được thêm vào cuối prompt của vòng sau (hoặc đặt `${feedback}` ở chỗ bạn muốn).
- **Theo dõi:** Claude Code chạy với `-p --output-format stream-json`, Codex với `exec --json`. Mỗi lượt gọi model là một activity `model` có token, mỗi tool call là một activity `tool`, chi phí của Claude ghi ở cuối phiên (Codex không báo chi phí, chỉ token). Log dễ đọc ở `orvex dev logs RUN`.
- **Cổng kiểm soát** (`gate: true`, chỉ Claude Code): bộ chạy cài một hook `PreToolUse` gọi `orvex dev hook` trước mỗi tool call. Hook hỏi engine theo luật `actions` của bước (YAML `actions:`, BPMN `orvex.actions`), giống [cổng kiểm soát](action-gate.md): cho phép, từ chối, hoặc giữ lại chờ người duyệt. Quyết định nằm dưới đúng tool call trong activity. Không với tới engine thì từ chối. Bước có `gate` mà không có luật nào thì mọi tool call bị từ chối.
- **Duyệt trong terminal:** `orvex dev run -f` dừng lại khi agent xin chạy một lệnh cần duyệt và in lệnh đó; `orvex dev approve RUN` (hoặc `reject`) trả lời, agent chạy tiếp. `orvex dev status RUN` liệt kê các lệnh đang chờ và mức dùng ngân sách.
- **Ngân sách:** `budget: {tokens, cost, toolCalls, seconds}` trên bước của flow (BPMN `orvex.budget`). Vượt thì engine mở incident, không thử lại, và agent bị dừng ngay (cả nhóm tiến trình). Token và tool call được tính trong lúc chạy; chi phí của Claude chỉ đến lúc kết thúc phiên, nên giới hạn chi phí chặn vòng `rounds` tiếp theo chứ không cắt ngang phiên đang chạy.

Ví dụ luật cho Claude Code (`expressionLanguage: cel`):

```yaml
actions:
  - {
      tool: Bash,
      args: { command: string },
      when: 'args.command.contains("rm ")',
      decision: deny,
    }
  - {
      tool: Bash,
      args: { command: string },
      when: 'args.command.startsWith("git push")',
      decision: approve,
      candidateGroups: [me],
    }
  - { tool: "*", decision: allow }
```

Ở chế độ dev, bạn thuộc mọi nhóm, nên `candidateGroups` nào cũng được.

Agent dùng [Castwork](castwork.md) (`codemode`) thì mỗi lệnh gọi tool trong code của nó cũng qua luật `actions` của bước, dưới tên `mcp__<server>__<tool>`, và được tính vào `toolCalls`. Xem [Castwork trong một bước của Dev Kit](castwork.md#trong-một-bước-của-dev-kit).

### Đã kiểm tra

- Với Claude Code 2.1.351 thật: Write và `ls` được cho phép, `rm` bị luật từ chối và Claude báo lại; ở lần khác `rm` dừng chờ duyệt, `orvex dev approve` cho chạy tiếp, mọi thay đổi chỉ nằm trong worktree. Một phiên được ghi lại làm dữ liệu test (`internal/devkit/testdata/claude-stream.jsonl`).
- Bằng agent giả gọi đúng hook như Claude Code: cho phép, từ chối, chờ duyệt, quyết định nằm dưới tool call, token và chi phí cộng đúng, vượt `toolCalls` thì agent bị dừng giữa chừng.

### Giới hạn của G2

- **Codex** chỉ được theo dõi (tool call, token), chưa qua cổng: Codex không có hook trước tool call. Đặt `gate: true` cho Codex bị từ chối khi đọc cấu hình; mặc định chạy với `--sandbox workspace-write`. Định dạng `codex exec --json` lấy theo tài liệu, chưa chạy với Codex thật.
- Agent dùng cấu hình Claude Code của máy (đăng nhập, MCP server, settings của người dùng); bộ chạy chỉ thêm hook và quyền.
- Định dạng luồng sự kiện có thể đổi theo phiên bản CLI. Phiên bản đã thử: Claude Code 2.1.351.
