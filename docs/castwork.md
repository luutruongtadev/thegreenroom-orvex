# Castwork: Code Mode chạy local, tự học snippet

Castwork là một MCP server chạy trên máy dev. Nó gom các MCP server khác lại và cho coding agent (Claude Code, Codex, Cursor…) **viết code để gọi tool** thay vì gọi từng tool một. Code chạy trong sandbox local, mọi lệnh gọi được ghi log. Những đoạn code lặp lại được **tự phát hiện và đề xuất thành snippet** có tham số và có test.

Castwork là sản phẩm riêng, có plugin riêng, nhưng nằm chung repo và chung binary `orvex` để dùng lại những gì Orvex đã có. Lệnh: `orvex cast …`.

## Mục tiêu

**Khác Code Mode của Cloudflare ở 3 điểm:** chạy local (không cần Workers), dùng được với mọi agent, và snippet được tự đề xuất thay vì phải lưu tay.

**Không làm (giai đoạn này):** agent riêng; cloud hay đồng bộ; UI web (chỉ CLI); nén output Bash (RTK đã làm); memory (claude-mem đã có).

**Đo thành công:**

- Bài benchmark nhiều bước: giảm ≥ 50% input token và ≥ 50% số lượt gọi model, tỉ lệ hoàn thành không thấp hơn gọi MCP trực tiếp.
- Context ban đầu ≤ 1,5K token dù gắn 5+ MCP server. Chỉ số này có ý nghĩa với Codex và Cursor. Claude Code đã tự hoãn tải schema của MCP tool, nên với Claude Code đo phần lợi thật: gộp nhiều bước vào một lần gọi, giữ kết quả lớn ngoài context, và snippet.
- Trong 1 tuần dùng thật, có ≥ 3 snippet được đề xuất và được duyệt.

## Nguyên tắc

Castwork theo đúng [nguyên tắc của Dev Kit](../CLAUDE.md): bổ sung cho coding agent, không thay thế nó. Agent tự viết code; Castwork giữ thứ agent không tự giữ được: log các lệnh gọi, luật cho phép, người duyệt, replay và snippet.

## Kiến trúc

```
Claude Code / Codex / Cursor
        │  (MCP, 1 server duy nhất: orvex cast mcp)
        ▼
┌───────────────── Castwork ─────────────────┐
│ MCP facade: tool `codemode`, `approve`     │
│        │                                   │
│ Runtime ─── Policy (action rules của Orvex)│
│   │  ├─ Execution log (SQLite)             │
│   │  ├─ Result store (file + handle)       │
│   │  └─ Snippet miner                      │
│   ▼                                        │
│ Executor: QuickJS trong wazero             │
│   (không mạng, fs là thư mục tạm rỗng,     │
│    timeout, giới hạn RAM)                  │
│   │  gọi qua bridge                        │
│   ▼                                        │
│ Connectors: MCP client tới server thật     │
└────────────────────────────────────────────┘
```

Tách lớp như Cloudflare: **Executor** không giữ state, **Connector** giữ credential, **Runtime** giữ log và chính sách.

## Lựa chọn kỹ thuật

| Hạng mục        | Chọn                                                | Lý do                                                                                                                                                                                           |
| --------------- | --------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Ngôn ngữ        | Go, trong binary `orvex`                            | Dùng lại luật, duyệt, replay, log và kênh phát hành của Orvex. Một binary cho 6 nền tảng, không cần Node (người cài Claude Code bản native thường không có Node).                               |
| Code agent viết | TypeScript                                          | Model viết TS tốt. esbuild (thư viện Go) bỏ phần kiểu trước khi chạy.                                                                                                                           |
| Sandbox         | QuickJS trong wazero (`github.com/fastschema/qjs`)  | Go thuần, không build native, có async/await, giới hạn RAM và thời gian. Dự phòng: goja. Đặt sau interface `Executor`. Không dùng `isolated-vm` vì phải build native; chậm hơn V8, nên phải đo. |
| MCP             | Server dùng lại `mcpLoop` của Orvex; client tự viết | Server đã chạy với Claude Code. Client stdio chỉ cần `initialize`, `tools/list`, `tools/call`.                                                                                                  |
| Sinh kiểu       | JSON Schema → `.d.ts`, tự viết                      | Đủ cho các kiểu thường gặp của MCP tool.                                                                                                                                                        |
| Lưu trữ         | SQLite Go thuần (`modernc.org/sqlite`)              | Một file `~/.castwork/castwork.db`. Không cần PostgreSQL như Dev Kit.                                                                                                                           |
| Miner           | AST của esbuild, hoặc `acorn` chạy trong sandbox    | Chuẩn hóa code và tìm literal cần tham số hóa. Thử ở P3.                                                                                                                                        |
| Giấy phép       | Apache-2.0                                          | Giống repo Orvex; dễ lan truyền như MIT, có thêm điều khoản bằng sáng chế.                                                                                                                      |

## Dùng lại từ Orvex

| Castwork cần                                | Orvex đã có                                                                      |
| ------------------------------------------- | -------------------------------------------------------------------------------- |
| Luật approve/deny cho từng lệnh gọi         | Action rules: tên tool, kiểu tham số, điều kiện CEL, người duyệt                 |
| Dừng → duyệt → chạy tiếp, không gọi lặp     | Park/unpark, `WaitAction`; cùng key trả lại quyết định cũ; key tách theo lần ghé |
| Execution log, thống kê token               | Agent activity tracing: span, token, chi phí, ngân sách                          |
| Replay với kết quả đã ghi, test cho snippet | Verify chạy với mock theo từng lần ghé (`Visits`), Production Replay             |
| MCP server, hook, plugin                    | `orvex mcp`, hook Claude Code, marketplace                                       |
| Phát hành đa nền tảng                       | Release 6 binary, launcher tự tải và kiểm tra checksum                           |

Khi chạy cùng Dev Kit: lệnh gọi qua `codemode` trong một bước của flow chịu luật action và ngân sách của bước đó; snippet đã duyệt có thể nâng thành một bước của flow (code tự do → snippet có test → bước trong workflow). Không bắt buộc: Castwork chạy một mình được.

## Giao diện cho agent

```ts
codemode({ code: "async () => { ... }" })
→ { status: "completed", executionId, result, logs, stats }
| { status: "paused", executionId, pending: [{ seq, connector, method, args }] }   // từ P2
| { status: "error", executionId, error, logs, stats }
```

Mô tả tool chỉ liệt kê **tên namespace** (`fs`, `github`, `db`…) kèm vài dòng hướng dẫn. Trong sandbox:

- `cast.search(q)`, `cast.describe(path)`: tìm tool và xem khai báo kiểu khi cần.
- `cast.step(name, fn)`: ghi lại giá trị không tất định (P2).
- `cast.run(snippet, input)`: gọi snippet đã duyệt (P3).
- `cast.peek(handle, opts)`, `cast.load(handle)`: đọc một phần hoặc cả kết quả lớn đã cất (P1).
- `console.log`: ghi vào `logs` trả về.

Tool phụ `approve(executionId)` / `reject(executionId)` khi client không hỏi được người dùng giữa chừng (P2).

Cấu hình connector ở `~/.castwork/config.json` (đổi bằng `CASTWORK_CONFIG`), cùng dạng `mcpServers` của Claude Code:

```json
{
  "mcpServers": {
    "fs": {
      "command": "npx",
      "args": [
        "-y",
        "@modelcontextprotocol/server-filesystem",
        "/path/to/project"
      ]
    }
  }
}
```

## Các giai đoạn (ước khoảng 4 tuần, chờ P0 xác nhận)

### P0: Spike kiểm chứng (3–4 ngày)

- esbuild + QuickJS/wazero; code trong sandbox gọi ngược hàm Go.
- Một connector MCP (filesystem), sinh khai báo `.d.ts`.
- Claude Code dùng qua tool `codemode`.
- **Đạt khi:** Claude Code làm xong một việc 3+ bước trong một lần gọi `codemode`; ghi số đo token và thời gian so với gọi MCP trực tiếp.

### P1: MVP runtime (1 tuần)

- Gom nhiều MCP server từ cấu hình, mỗi server một namespace.
- Execution log trong SQLite: mỗi lệnh gọi có số thứ tự, tham số, kết quả, thời gian.
- Result store: kết quả lớn hơn N KB được cất ra file, agent nhận preview và handle.
- Giới hạn số lệnh gọi; `orvex cast init` thêm Castwork vào cấu hình MCP của Claude Code/Codex và ghi hướng dẫn vào `AGENTS.md`/`CLAUDE.md`.
- **Đạt khi:** 5 bài benchmark chạy được; context ban đầu ≤ 1,5K token.
- Plugin `castwork` dời sang P4: plugin tải binary theo bản release, mà bản release hiện có chưa có `orvex cast`.

### P2: Bền vững và an toàn (vài ngày, dùng lại action gate)

- Method cần duyệt theo action rules và theo annotation của MCP tool (`destructiveHint`).
- Tạm dừng → duyệt → replay: lệnh gọi đã chạy trả kết quả đã lưu; phát hiện replay lệch.
- `step()` cho giá trị không tất định; thống kê kích thước dữ liệu thô so với kết quả trả cho model.
- **Đạt khi:** một việc có bước ghi chạy hết luồng dừng → duyệt → chạy tiếp mà không gọi lặp.

### P3: Snippet miner (1,5–2 tuần)

1. **Vân tay:** mỗi execution thành công thành chuỗi `connector.method` + AST đã chuẩn hóa (literal thay bằng chỗ trống).
2. **Gom cụm:** ≥ 3 execution cùng hoặc gần cùng vân tay thì thành ứng viên.
3. **Tham số hóa:** literal khác nhau giữa các lần chạy thành tham số; kiểu suy từ schema của method.
4. **Sinh test:** replay các execution cũ với connector giả lập (cơ chế mock của Verify).
5. **Duyệt:** `orvex cast snippets review`.
6. Snippet đã duyệt xuất hiện trong `cast.search()`, gọi bằng `cast.run()`; có thể nâng thành bước của flow.

### P4: Benchmark và phát hành (1 tuần)

Bộ benchmark công khai, báo cáo trước/sau, plugin `castwork` trong cùng marketplace, dùng chung launcher và release.

## Cách đo

5 việc nhiều bước với MCP server phổ biến (GitHub, filesystem, SQLite/Postgres): PR mở > 7 ngày nhóm theo người review; file cấu hình bị lặp key; truy vấn DB rồi ghi báo cáo; đóng hàng loạt issue theo nhãn (có duyệt); lặp lại việc 1 với repo khác (kiểm tra miner). So 3 cấu hình: gọi MCP trực tiếp / Castwork không snippet / Castwork có snippet, mỗi bài 3 lần. Chỉ số: input và output token, số lượt gọi model, thời gian, tỉ lệ thành công.

## Rủi ro

| Rủi ro                                                                                        | Cách giảm                                                                                                     |
| --------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------- |
| Model viết code sai kiểu hoặc gọi sai                                                         | Khai báo kiểu chặt; lỗi ngắn gọn kèm gợi ý `cast.describe`                                                    |
| Thoát sandbox                                                                                 | QuickJS trong wasm; không truyền object host; WASI không có mạng; fs là thư mục tạm rỗng xóa sau mỗi lần chạy |
| QuickJS chậm hơn V8                                                                           | Đo ở P0; code agent viết chủ yếu chờ I/O                                                                      |
| Client không hỏi được người dùng giữa chừng                                                   | Trả `paused` + tool `approve`                                                                                 |
| Miner đề xuất rác                                                                             | Ngưỡng ≥ 3 lần, bắt buộc test replay pass, người duyệt cuối                                                   |
| Anthropic đã có tính năng cho model gọi tool bằng code trong API (chưa kiểm tra lại chi tiết) | Chỗ đứng: chạy local, mọi agent, có luật và người duyệt, miner kèm test replay                                |

## Khác với kế hoạch ban đầu và vì sao

Kế hoạch ban đầu (tên tạm `duc`) định làm một repo TypeScript riêng. Mục tiêu, giao diện cho agent, các bước của miner, benchmark và danh sách không làm giữ nguyên. Phần đổi:

| Hạng mục                    | Ban đầu                              | Bây giờ                                        | Vì sao                                                    |
| --------------------------- | ------------------------------------ | ---------------------------------------------- | --------------------------------------------------------- |
| Ngôn ngữ                    | TypeScript / Node 22                 | Go; agent vẫn viết TS                          | Dùng lại Orvex; một binary; không cần Node                |
| Sandbox                     | `isolated-vm`, dự phòng QuickJS-wasm | QuickJS-wasm trong wazero, dự phòng goja       | Không build native; đổi lại chậm hơn V8                   |
| Lưu trữ                     | `better-sqlite3`                     | `modernc.org/sqlite`                           | SQLite Go thuần                                           |
| MCP                         | SDK TS chính thức                    | Server có sẵn của Orvex + client tự viết       | Server đã chạy với Claude Code                            |
| Repo                        | Repo riêng `duc/`                    | `internal/cast/` trong repo Orvex              | Dùng chung engine, Verify, phát hành                      |
| Sản phẩm                    | Độc lập                              | Plugin `castwork` riêng, cùng marketplace      | Cài riêng, nhẹ, không bắt hiểu flow BPMN                  |
| Tên                         | `duc`, `~/.duc`                      | `castwork`, `orvex cast`, `~/.castwork`        | Tên đã chọn                                               |
| Policy, duyệt, replay       | Viết mới                             | Action rules, park/unpark, key theo lần ghé    | Đã có và đã chạy thật                                     |
| Test snippet                | Connector giả lập tự viết            | Mock theo lần ghé của Verify                   | Verify đã replay được                                     |
| Phát hành                   | `npx duc init`                       | Release 6 binary + launcher, `orvex cast init` | Đã giải xong Windows và checksum                          |
| Thời gian                   | 6–7 tuần                             | Khoảng 4 tuần, chờ P0                          | P1 và P2 ngắn lại nhờ dùng lại                            |
| Giấy phép                   | MIT hay AGPL                         | Apache-2.0                                     | Giống repo                                                |
| Chỉ số context ≤ 1,5K token | Mục tiêu chính                       | Giữ cho Codex/Cursor; Claude Code đo phần khác | Claude Code đã tự hoãn tải schema MCP                     |
| Rủi ro cạnh tranh           | "Có thể ra tính năng tương tự"       | Coi là đã có một phần                          | Chỗ đứng dựa vào local, xuyên agent, luật và duyệt, miner |

Rủi ro lớn nhất là sandbox: QuickJS-wasm đổi tốc độ lấy việc một binary cài đâu cũng chạy. P0 đo trước khi chốt.

## Dùng thử

Thêm Castwork vào Claude Code và ghi vài dòng hướng dẫn vào `CLAUDE.md` của dự án:

```bash
orvex cast init
```

- `--client codex` thêm bảng `[mcp_servers.castwork]` vào `~/.codex/config.toml` (hoặc `$CODEX_HOME`) và ghi hướng dẫn vào `AGENTS.md`; `--client all` làm cả hai.
- Với Claude Code, init gọi `claude mcp add --scope user castwork -- …/orvex cast mcp` (đổi bằng `--scope project|local`). Không có lệnh `claude` thì init in lệnh để tự chạy.
- `--import .mcp.json` chép các server stdio trong file đó vào `~/.castwork/config.json`, mỗi server một namespace (tên có dấu `-` đổi thành `_`). Server HTTP bị bỏ qua: Castwork chưa gọi được.
- Phần hướng dẫn nằm giữa `<!-- castwork:begin -->` và `<!-- castwork:end -->`; chạy init lần nữa thì thay phần đó, không thêm bản thứ hai. `--guide=false` bỏ bước này, `--dry-run` chỉ in việc sẽ làm.

Chạy thử một đoạn code mà không cần agent:

```bash
echo 'async () => (await cast.search("read")).map((t: any) => t.path)' | orvex cast run -
```

Xem lại các lần chạy:

```bash
orvex cast log
```

```bash
orvex cast show EXECUTION_ID
```

`orvex cast show EXECUTION_ID --result` in kết quả đầy đủ của lần chạy đó.

### Execution log và result store

- Log nằm trong `~/.castwork/castwork.db` (SQLite, chỉ người dùng đọc được). Mỗi lần chạy có code, trạng thái, lỗi, `console.log` và thống kê. Mỗi lệnh gọi tool có số thứ tự, tham số, số byte, thời gian và lỗi.
- Giá trị mỗi lệnh gọi tool trả về được lưu ở `~/.castwork/results/<executionId>/<seq>.json`, để P2 replay mà không gọi lại. Kết quả của cả lần chạy được lưu ở `result.json` cùng thư mục.
- Dữ liệu cũ hơn 30 ngày bị xóa khi Castwork mở log.
- Kết quả dài hơn 16 KB không đưa vào context. Agent nhận một bản xem trước, `shape` (ví dụ `array(120) of {deps: array(3) of string, name: string}`) và `handle` (chính là `executionId`). Lần chạy sau đọc lại bằng:
  - `cast.peek(handle, { path, offset, limit })`: lấy một phần. Mảng trả về phần tử, object trả về các key theo thứ tự chữ cái, chuỗi trả về ký tự. Kèm theo là độ dài toàn bộ để lật trang. `path` có dạng `items.3.name` hoặc `items[3].name`.
  - `cast.load(handle)`: lấy cả giá trị vào sandbox, để lọc tiếp bằng code.

## P0 đã làm

- `internal/cast`: executor QuickJS/wazero, prelude (namespace, `cast.search`, `cast.describe`, `console`), MCP client stdio, sinh khai báo TypeScript từ JSON Schema, runtime `Codemode`.
- `orvex cast mcp` (tool `codemode`) và `orvex cast run FILE|-`.
- Sandbox:
  - TypeScript được esbuild bỏ phần kiểu.
  - Không có `fetch`, `require` hay `process`; WASI của wazero không có mạng.
  - Thư mục gốc trong sandbox là một thư mục tạm rỗng, xóa sau mỗi lần chạy. Có test thử đọc `/etc/passwd` và liệt kê thư mục gốc.
  - Giới hạn thời gian dùng hủy context.
  - Giới hạn heap của chính QuickJS không có tác dụng trong WebAssembly (đã thử: tiến trình ăn bộ nhớ tới khi bị kernel giết), nên Castwork theo dõi kích thước bộ nhớ wasm và dừng lần chạy khi vượt giới hạn (mặc định 64 MB).
- Giới hạn khác: 200 lệnh gọi tool mỗi lần chạy (từ P2 đổi được bằng `limits`); kết quả trả về agent tối đa 16 KB, dài hơn thì trả bản xem trước (từ P1 kèm handle).
- Binary `orvex` tăng khoảng 10 MB (37 → 47 MB, bản đã strip) vì có thêm esbuild và QuickJS. Build được cho cả 6 nền tảng.

### Số đo P0

Đề bài cho Claude Code (CLI 2.1.352, model mặc định, `claude -p`): trong một thư mục có mỗi service một file JSON với `deps`, tìm các dependency trỏ tới service không có file, ghi `report.md` kèm service cần nó và owner. Connector là `@modelcontextprotocol/server-filesystem`. Tool có sẵn của Claude (Read, Bash…) bị tắt để cả hai cấu hình đều phải đi qua MCP. Mỗi cấu hình chạy một lần; cả bốn lần đều ra báo cáo đúng.

| Thư mục          | Cấu hình          | Lượt | Input token (gồm cache) | Output token | Chi phí | Thời gian |
| ---------------- | ----------------- | ---- | ----------------------- | ------------ | ------- | --------- |
| 24 file, 14 KB   | Gọi MCP trực tiếp | 4    | 54.050                  | 1.615        | $0,206  | 12,5 s    |
| 24 file, 14 KB   | Castwork          | 4    | 43.930                  | 1.192        | $0,171  | 11,3 s    |
| 120 file, 484 KB | Gọi MCP trực tiếp | 6    | 146.324                 | 5.696        | $0,614  | 39,5 s    |
| 120 file, 484 KB | Castwork          | 5    | 29.931                  | 1.535        | $0,101  | 14,9 s    |

- Với 120 file, Castwork giảm 80% input token, 84% chi phí và 62% thời gian. Một lần `codemode` gọi 121 tool (1 liệt kê, 120 đọc) và chỉ trả 1 KB về context; cách gọi trực tiếp đưa nội dung các file vào context.
- Với 24 file, chênh lệch nhỏ (khoảng 18%). Ở lần chạy đầu, Claude lấy toàn bộ khai báo kiểu (6 KB) và trả nguyên dữ liệu về để xem cấu trúc. Sau khi sửa mô tả tool (làm việc trong code, chỉ trả mẫu khi cần xem cấu trúc, `describe` từng tool), lần chạy 120 file chỉ còn lấy mẫu nhỏ.
- Số lượt gọi model chưa giảm nhiều (6 → 5): Claude vẫn dùng một lượt để tìm tool, một lượt xem mẫu dữ liệu, rồi mới viết code làm việc. Đây là chỗ snippet ở P3 có thể giúp.
- Mới đo một lần mỗi cấu hình trên một bài; bộ benchmark 5 bài, mỗi bài 3 lần, để dành cho P1 và P4.

## P1 đã làm

- Execution log trong SQLite (`modernc.org/sqlite`, Go thuần, binary tăng khoảng 4,5 MB). Giá trị mỗi lệnh gọi tool lưu thành file để P2 replay. Xem log bằng `orvex cast log` và `orvex cast show`.
- Result store: kết quả quá 16 KB trả về bản xem trước, `shape` và `handle`; code đọc lại bằng `cast.peek` và `cast.load`.
- `orvex cast init` cho Claude Code và Codex, nhập connector từ `.mcp.json`, ghi hướng dẫn vào `CLAUDE.md`/`AGENTS.md`.
- `cast.search` xếp hạng theo số từ khớp thay cho đòi khớp mọi từ. Log của benchmark cho thấy Claude hay tìm bằng một câu nhiều từ (`"sql query schema tables write file"`), không ra gì, rồi mất thêm một lượt tìm lại.
- Bộ benchmark `scripts/castwork/bench.py` với 5 bài. Bài DB dùng `scripts/castwork/sqlite_mcp.py`, một server SQLite nhỏ chỉ dùng thư viện chuẩn Python, cùng tên tool với `mcp-server-sqlite`. Bản tham chiếu đó không còn chạy với bản mới của thư viện `mcp`.
- Plugin `castwork` dời sang P4, vì plugin tải binary theo bản release mà bản release hiện có chưa có `orvex cast`.

### Benchmark

Chạy `python3 scripts/castwork/bench.py --runs 3` (cần `claude`, `npx`, Go). Mỗi lần chạy có dữ liệu mới, tạo từ seed cố định, và gọi `claude -p` chỉ với tool MCP. Kết quả được kiểm tra bằng code: câu trả lời và các file để lại phải đúng. Hai cấu hình:

- `direct`: hai server fs và db gắn thẳng vào Claude Code.
- `castwork`: hai server đó đi qua `codemode`.

| Bài          | Việc                                                                                                    |
| ------------ | ------------------------------------------------------------------------------------------------------- |
| `deps`       | 120 file JSON service: tìm dependency trỏ tới service không có file, ghi báo cáo                        |
| `dupkeys`    | 80 file `.env`: tìm file đặt một key hai lần, ghi danh sách                                             |
| `sales`      | SQLite 200 khách, 4.000 đơn: doanh thu quý 3 theo vùng và khách mua nhiều nhất, ghi báo cáo qua fs      |
| `bulkedit`   | 60 file JSON: đổi `timeout` (giây) thành `timeoutMs`, giữ nguyên trường khác                            |
| `deps-again` | Bài `deps` trên 150 file khác: lặp lại một việc đã làm, chỗ snippet ở P3 sẽ giúp (hiện chưa có snippet) |

`--context` chỉ đo phần mỗi cấu hình thêm vào request đầu tiên.

### Số đo P1

Claude Code CLI 2.1.352, model mặc định. Để giới hạn chi phí, mỗi bài chạy một lần mỗi cấu hình; con số chỉ để định hướng, báo cáo P4 sẽ chạy 3 lần. Cả 10 lần chạy đều đúng. Tổng chi phí đo P1 khoảng $2,5.

Context ban đầu (`--context`, câu hỏi "trả lời OK"):

| Cấu hình               | Input token | Thêm so với không có MCP |
| ---------------------- | ----------- | ------------------------ |
| Không có MCP           | 2.716       |                          |
| fs + db gắn thẳng      | 6.326       | 3.610 (18 tool)          |
| fs + db qua `codemode` | 3.427       | 711                      |

Phần Castwork thêm vào không đổi theo số server, chỉ thêm tên namespace. Đạt mục tiêu ≤ 1,5K token.

Năm bài (trước khi sửa `cast.search`):

| Bài          | Cấu hình | Lượt | Input token | Output token | Chi phí | Thời gian | Lệnh gọi tool trong sandbox |
| ------------ | -------- | ---- | ----------- | ------------ | ------- | --------- | --------------------------- |
| `deps`       | direct   | 6    | 80.152      | 7.803        | $0,391  | 55,1 s    |                             |
| `deps`       | castwork | 5    | 23.746      | 1.550        | $0,067  | 15,7 s    | 243                         |
| `dupkeys`    | direct   | 7    | 71.681      | 5.651        | $0,270  | 41,1 s    |                             |
| `dupkeys`    | castwork | 6    | 37.367      | 1.673        | $0,094  | 18,3 s    | 165                         |
| `sales`      | direct   | 10   | 47.103      | 1.308        | $0,069  | 13,1 s    |                             |
| `sales`      | castwork | 6    | 30.955      | 1.330        | $0,068  | 14,6 s    | 12                          |
| `bulkedit`   | direct   | 51   | 82.831      | 12.185       | $0,585  | 81,3 s    |                             |
| `bulkedit`   | castwork | 6    | 58.412      | 1.598        | $0,162  | 17,2 s    | 218                         |
| `deps-again` | direct   | 7    | 103.746     | 10.116       | $0,498  | 68,6 s    |                             |
| `deps-again` | castwork | 6    | 31.495      | 2.094        | $0,089  | 20,7 s    | 304                         |
| **Tổng**     | direct   | 81   | 385.513     | 37.063       | $1,813  | 259 s     |                             |
| **Tổng**     | castwork | 29   | 181.975     | 8.245        | $0,481  | 87 s      | 942                         |

- Tổng cả 5 bài: input token giảm 53%, chi phí 74%, thời gian 67%, số lượt 64%. Đạt mục tiêu giảm ≥ 50% input token và số lượt. Riêng số lượt thì chủ yếu nhờ `bulkedit` (51 → 6); bỏ bài đó ra thì chỉ giảm 23% (30 → 23).
- `sales` gần như hòa về chi phí: dữ liệu đã được SQL gom gọn trong server, nên trả thẳng về context cũng không lớn.
- Castwork mất khoảng 2 lượt đầu để tìm tool và xem mẫu dữ liệu. Sau khi sửa `cast.search`, chạy lại `sales` và `dupkeys` (mỗi bài một lần): `sales` 6 → 4 lượt và 30.955 → 20.348 input token; `dupkeys` 6 → 5 lượt và 37.367 → 31.399 input token.
- `deps-again` chưa nhanh hơn `deps`: chưa có snippet, Claude làm lại từ đầu. P3 sẽ nhắm vào chỗ này.

## P2 đã làm

### Luật cho từng lệnh gọi

`~/.castwork/config.json` thêm `rules`. Luật đầu tiên khớp sẽ quyết định, giống action rules của Orvex:

```json
{
  "mcpServers": { "fs": { "command": "npx", "args": ["…"] } },
  "rules": [
    { "tool": "fs.read_*", "decision": "allow" },
    {
      "tool": "db.write_query",
      "when": "args.query.startsWith('DELETE')",
      "decision": "deny"
    },
    {
      "tool": "fs.write_file",
      "when": "args.path.startsWith('/tmp/')",
      "decision": "allow"
    },
    { "tool": "github.*", "decision": "approve" }
  ]
}
```

- `tool` là `connector.tool`, hoặc một tiền tố kết thúc bằng `*`.
- `when` là điều kiện CEL trên `args`: số nguyên là `int`, số khác là `double`. Điều kiện không tính được thì từ chối (fail closed).
- `decision`:
  - `allow`: chạy.
  - `deny`: lệnh gọi ném lỗi trong code, kèm luật đã chặn.
  - `approve`: dừng lần chạy, chờ người duyệt.
- Không có luật nào khớp:
  - Tool mà server đánh dấu `destructiveHint: true` phải chờ duyệt. Với `server-filesystem` đó là `write_file`, `edit_file`, `move_file`.
  - Tool khác chạy luôn. MCP coi tool không khai báo gì là có thể thay đổi dữ liệu, nhưng phần lớn server không khai báo hint, nên Castwork chỉ hỏi khi server nói rõ.
- Không có execution log thì lần chạy không dừng được, nên lệnh gọi cần duyệt bị từ chối.

### Dừng, duyệt, chạy tiếp

1. Code gọi một tool cần duyệt. Lần chạy dừng ngay; code không bắt được việc này. `codemode` trả về:
   - `status: "paused"`;
   - `pending`: lệnh gọi, tham số và lý do;
   - `next`: hướng dẫn cho agent (nói với người dùng lệnh đó làm gì, rồi hỏi).
2. Người dùng quyết định:
   - Agent gọi tool `approve` hoặc `reject` với `executionId`.
   - Hoặc người dùng tự chạy `orvex cast approve ID [ghi chú]` hoặc `orvex cast reject ID lý-do`.
3. Castwork chạy lại code từ đầu:
   - Các lệnh gọi trước đó trả kết quả đã lưu, không gọi tool lần nữa.
   - Lệnh gọi được duyệt chạy thật đúng một lần.
   - Lệnh gọi bị từ chối ném lỗi kèm lý do, đúng chỗ code gọi nó; code có thể bắt lỗi rồi đi tiếp.
   - Mỗi lần duyệt chỉ áp dụng cho một lệnh gọi. Lệnh gọi cần duyệt tiếp theo lại dừng lần chạy.
4. Nếu lần chạy lại gọi khác lần đầu (tool khác, tham số khác hay thứ tự khác), lần chạy dừng với lỗi `replay diverged`, thay vì làm theo một hướng khác với cái người dùng đã duyệt.

`cast.step(name, fn)` ghi lại giá trị `fn` trả về. Khi chạy lại, step trả giá trị đã ghi mà không chạy `fn`, kể cả các lệnh gọi tool bên trong nó. Dùng step cho giá trị đổi giữa các lần chạy: `Date.now()`, `Math.random()`, ID mới. Step lỗi thì khi chạy lại ném lại đúng lỗi đó. Đừng chạy nhiều step song song: thứ tự ghi sẽ lẫn.

Ai duyệt:

- `orvex cast init` thêm `mcp__castwork__approve` vào `permissions.ask` trong settings của Claude Code. Claude Code luôn hỏi người dùng trước khi agent gọi `approve`, kể cả khi `mcp__castwork__*` đã được allow; thứ tự là deny, rồi ask, rồi allow. Luật `ask` vẫn hỏi cả ở chế độ `bypassPermissions`. Trong `claude -p` không có ai trả lời nên lệnh `approve` bị từ chối; khi đó duyệt bằng `orvex cast approve` (xem tài liệu permissions của Claude Code).
- Mô tả tool `approve` dặn agent không tự duyệt. Lần thử với Claude Code (`claude -p`, chỉ allow `codemode`): Claude dừng lại, giải thích `fs.write_file` sẽ ghi gì và vì sao cần duyệt, rồi hỏi người dùng. Sau `orvex cast approve`, file được ghi một lần.
- Codex không có luật `ask` cho từng tool MCP. Ở Codex nên duyệt bằng `orvex cast approve`.

### Hỏi người dùng ngay trong lần chạy (MCP elicitation)

Nếu client khai báo `elicitation` khi `initialize`, Castwork không dừng lần chạy mà hỏi người dùng ngay qua `elicitation/create`:

- Câu hỏi nêu tool, lý do cần duyệt và tham số (cắt ở 2000 ký tự); form có ô `approve` (có/không) và ô ghi chú.
- Câu hỏi đi thẳng tới giao diện của client, không qua model, nên agent không tự trả lời thay được.
- Người dùng đồng ý: lệnh gọi chạy ngay, ghi `approved` kèm ghi chú. Không đồng ý hoặc bấm từ chối: lệnh gọi ném lỗi `rejected by a person` đúng chỗ code gọi nó, như `reject`.
- Người dùng hủy, client trả lỗi, hay quá 10 phút không trả lời: Castwork gửi `notifications/cancelled` rồi quay về cách cũ, trả `paused` để duyệt sau bằng `approve`, `reject` hoặc `orvex cast approve`.
- Thời gian chờ người dùng không tính vào giới hạn `seconds` của lần chạy.
- Để nhận được câu trả lời trong khi một tool đang chạy, `orvex cast mcp` đọc stdin liên tục; các request vẫn được trả lời lần lượt theo thứ tự.

Client không có `elicitation` (hoặc `orvex cast run` trên dòng lệnh) vẫn dùng luồng dừng, duyệt, chạy tiếp ở trên.

Lưu trữ: bảng `calls` có thêm `decision` (`pending`, `approved`, `rejected`, `denied`), `reason`, `note` (lời người duyệt), `span` (số lệnh gọi bên trong một step) và `done`. `orvex cast show ID` cho xem cả phần này.

Benchmark cho Castwork một luật `"*": allow`, vì cấu hình gọi trực tiếp cũng cho mọi tool chạy mà không hỏi.

### Ngân sách cho mỗi lần chạy

`limits` trong `~/.castwork/config.json` thay giới hạn mặc định của một lần chạy. Trường để trống hoặc bằng 0 giữ mặc định:

```json
{
  "limits": {
    "calls": 50,
    "seconds": 30,
    "memoryMB": 128,
    "tools": { "github.*": 10, "db.write_query": 1 }
  }
}
```

- `calls`: số lệnh gọi tool và `cast.step` tối đa (mặc định 200).
- `seconds`: thời gian chạy tối đa, từ 1 đến 3600 (mặc định 60).
- `memoryMB`: bộ nhớ wasm tối đa, đến 4096 (mặc định 64).
- `tools`: số lần gọi tối đa cho các tool khớp mẫu, viết như `tool` trong `rules`. Một lệnh gọi khớp nhiều mẫu thì phải nằm trong mọi giới hạn.
- Vượt ngân sách thì lần chạy dừng hẳn với lỗi `over budget: …`; code không bắt được lỗi này bằng `try`, nên một vòng lặp không thể gọi tiếp quá giới hạn.
- Lệnh gọi trả từ log khi chạy tiếp sau khi duyệt vẫn được tính, nên ngân sách áp cho cả lần chạy chứ không cho từng đoạn.
- Cấu hình sai (số âm, mẫu có `*` ở giữa) làm `LoadConfig` báo lỗi, giống `rules`.

### Trong một bước của Dev Kit

Khi agent đang làm một bước của flow Dev Kit có cổng kiểm soát, mỗi lệnh gọi tool mà code trong `codemode` tạo ra cũng phải qua luật `actions` và ngân sách của bước đó, giống các tool call của chính agent. Castwork vẫn chạy được một mình: không có bước nào thì chỉ dùng luật của Castwork.

- Luật của bước thấy lệnh gọi dưới tên Claude Code đặt cho tool đó khi gọi thẳng: `fs.write_file` thành `mcp__fs__write_file`. Một luật như `mcp__github__*` áp dụng cho cả lệnh gọi thẳng lẫn lệnh gọi qua `codemode`.
- Một lệnh gọi phải được cả luật của Castwork lẫn luật của bước cho phép. Cổng của bước được hỏi ngay trước khi tool chạy, kể cả lệnh gọi vừa được người dùng duyệt theo luật của Castwork.
- Mỗi lệnh gọi là một activity `tool` của bước, nên được tính vào `budget.toolCalls`. Vượt ngân sách thì engine dừng agent như mọi khi.
- Bước từ chối thì lệnh gọi ném lỗi `denied by the flow step: …` trong code và được ghi `denied` trong log của Castwork.
- Bước muốn người dùng duyệt (luật `approve` với nhóm `me`) thì Castwork hỏi bằng elicitation. Câu trả lời được báo lại cho bước, như Claude Code báo sau một lần hỏi. Không hỏi được thì lệnh gọi bị từ chối.
- Thời gian chờ cổng không tính vào giới hạn `seconds` của lần chạy.

Castwork tìm cổng của bước theo một trong hai cách:

1. **Trong phiên Claude Code** (cách dùng chính, xem [Claude plugin](claude-plugin.md)):
   - Phiên đang giữ một bước và hook phiên cho phép `codemode`, `approve` hoặc `reject` (server `castwork` hay plugin `castwork`). Khi đó hook để lại một vé dùng một lần ở `ORVEX_HOME/sessions/castwork-…`, theo `tool_use_id` của lệnh gọi.
   - `orvex cast mcp` lấy vé theo `tool_use_id` mà Claude Code gửi trong `_meta` của `tools/call`, rồi hỏi cổng của phiên cho từng lệnh gọi bên trong.
   - Vé hỏng, hoặc lệnh gọi không có `tool_use_id` trong khi còn vé chưa quá 5 phút, thì Castwork từ chối mọi lệnh gọi bên trong, thay vì chạy mà không qua cổng.
2. **Khi Dev Kit tự chạy Claude Code** (`agent: claude`, `gate: true`): Castwork đọc `ORVEX_GATE_URL` và `ORVEX_GATE_TOKEN` từ môi trường. Mỗi lệnh gọi bên trong được ghi thành activity con của lệnh `codemode`.

Giới hạn:

- Cách 1 cần Claude Code gửi `claudecode/toolUseId` trong `_meta`; Orvex plugin cũng đang thử cách này (`ORVEX_HOOK_META`).
- Cách 2 cần Claude Code truyền biến môi trường của nó cho MCP server. Chưa thử với Claude Code thật: test dùng agent giả gửi đúng request mà Castwork gửi.
- Server Castwork đặt tên khác `castwork` thì hook không nhận ra, và lệnh gọi bên trong chỉ qua luật của Castwork.

## P3 đã làm

Snippet miner chạy ngay trong Castwork, không cần dịch vụ riêng.

1. **Vân tay:** khi một lần chạy hoàn tất và có gọi tool, code của nó được đưa về dạng chuẩn:
   - esbuild bỏ kiểu và khoảng trắng;
   - chuỗi và số được thay bằng chỗ trống;
   - băm kết quả thành `shape`.
     Hai lần chạy chỉ khác giá trị thì có cùng `shape`. Regex và template có `${…}` được giữ nguyên.
2. **Gom cụm:** khi có từ 3 lần chạy hoàn tất cùng `shape` (`MinRuns`), Castwork tạo một ứng viên. Nó dùng tối đa 10 lần chạy mới nhất.
3. **Tham số hóa:**
   - Literal khác nhau giữa các lần chạy thành tham số `string` hoặc `number`; literal giống nhau giữ nguyên.
   - Tên tham số lấy theo key đứng trước literal: `{ path: "a.json" }` cho ra `path`. Không có key thì đặt `value`, `value2`, …
4. **Test replay:**
   - Mỗi lần chạy gốc được chạy lại bằng snippet, với giá trị của chính lần đó. Tool trả kết quả từ log, giống cách replay ở P2, và không gọi server nào.
   - Đạt khi số lệnh gọi giống nhau và kết quả trùng với `result.json` của lần chạy đó.
   - Có lần chạy không đạt thì ứng viên mang trạng thái `failed` và không duyệt được. Ví dụ: kết quả có `Math.random()` không đặt trong `cast.step`.
5. **Duyệt:** khi có ứng viên mới, `logs` của lần chạy báo `snippet candidate … awaits review`. Các lệnh:

   ```bash
   orvex cast snippets
   ```

   ```bash
   orvex cast snippets show ID
   ```

   ```bash
   orvex cast snippets approve ID package-info "Đọc một file package và đếm file"
   ```

   ```bash
   orvex cast snippets reject ID
   ```

   - `snippets` không có tham số liệt kê tất cả; `snippets mine` gom lại toàn bộ log.
   - Ứng viên bị từ chối giữ lại `shape`, nên cùng đoạn code sẽ không được đề xuất lại.

6. **Dùng:**
   - Snippet đã duyệt có trong `cast.search` dưới dạng `snippet.<tên>` và đứng trước tool khi cùng điểm.
   - `cast.describe("snippet.<tên>")` cho khai báo `cast.run("tên", input: { path: string })`.
   - Code gọi `await cast.run("tên", { … })`. Castwork kiểm tra input đúng tham số và kiểu. Lệnh gọi tool bên trong snippet vẫn đi qua luật, log và replay như mọi lệnh gọi khác.
   - `snippet` là tên dành riêng, không đặt làm tên connector được.

Snippet được lưu trong bảng `snippets` của `castwork.db`: code đã tham số hóa (bản gọn để chạy, bản dễ đọc để xem), tham số kèm ví dụ, các tool nó gọi, các lần chạy gốc và kết quả test.

Giới hạn:

- Miner chỉ nhận ra code **gửi lại gần như nguyên văn** với giá trị khác: lệnh lặp trong một phiên, công thức viết sẵn trong `CLAUDE.md`, script của người dùng. Agent viết lại code theo cách khác ở mỗi phiên thì `shape` khác nhau, nên không gom được. Chưa đo trên phiên làm việc thật.
- Chưa nâng snippet thành bước của flow Dev Kit.

### Đề xuất snippet từ một lần chạy

Để bù cho giới hạn trên, agent hoặc người dùng có thể đề xuất snippet từ một lần chạy đã hoàn tất, tự chỉ ra literal nào là tham số:

- Agent dùng tool `propose_snippet` với `{ executionId, name, description, params: { file: "b.json", limit: "7" } }`.
- Người dùng chạy `orvex cast snippets propose EXECUTION_ID tên file=b.json limit=7`.

Mọi literal có đúng giá trị đó, viết không kèm dấu nháy, đều thành tham số. Ứng viên vẫn phải qua test replay với lần chạy đó và chờ người duyệt bằng `orvex cast snippets approve`; agent không tự duyệt được.

## P4: benchmark 3 lần và phát hành

### Số đo P4

Cùng 5 bài với P1, mỗi bài chạy 3 lần cho mỗi cấu hình, dữ liệu theo seed 1, 2, 3; Claude Code CLI 2.1.352, model mặc định. Binary có P2 và P3; Castwork có luật `"*": allow` như cấu hình gọi trực tiếp. Cả 30 lần chạy đều đúng. Tổng chi phí khoảng $6,6.

Trung bình mỗi lần chạy:

| Bài          | Cấu hình | Lượt | Input token | Output token | Chi phí | Thời gian | Lệnh gọi tool trong sandbox |
| ------------ | -------- | ---- | ----------- | ------------ | ------- | --------- | --------------------------- |
| `deps`       | direct   | 7,0  | 87.467      | 7.941        | $0,397  | 54,8 s    |                             |
| `deps`       | castwork | 5,0  | 30.947      | 1.687        | $0,077  | 17,2 s    | 244                         |
| `dupkeys`    | direct   | 7,0  | 72.190      | 5.596        | $0,271  | 40,7 s    |                             |
| `dupkeys`    | castwork | 5,3  | 35.350      | 1.311        | $0,074  | 15,0 s    | 111                         |
| `sales`      | direct   | 10,0 | 52.651      | 1.440        | $0,073  | 14,6 s    |                             |
| `sales`      | castwork | 5,0  | 30.524      | 1.383        | $0,068  | 14,5 s    | 13                          |
| `bulkedit`   | direct   | 46,3 | 79.730      | 11.416       | $0,546  | 76,1 s    |                             |
| `bulkedit`   | castwork | 5,3  | 43.191      | 1.968        | $0,113  | 18,8 s    | 218                         |
| `deps-again` | direct   | 7,3  | 108.467     | 10.041       | $0,498  | 69,6 s    |                             |
| `deps-again` | castwork | 5,0  | 31.328      | 1.756        | $0,080  | 17,2 s    | 304                         |
| **Tổng**     | direct   | 77,7 | 400.505     | 36.434       | $1,784  | 256 s     |                             |
| **Tổng**     | castwork | 25,7 | 171.341     | 8.104        | $0,413  | 83 s      | 890                         |

- Tổng cả 5 bài: input token giảm 57%, chi phí 77%, thời gian 68%, số lượt 67%. Bỏ `bulkedit` ra thì số lượt giảm 35% (31,3 → 20,3).
- So với P1, `sales` và `dupkeys` bớt lượt nhờ `cast.search` xếp hạng: Castwork giờ cần 5 lượt ở mọi bài. Chênh lệch giữa ba lần chạy nhỏ: input token của Castwork lệch nhau tối đa 29% (`bulkedit`), các bài khác dưới 22%.
- `sales` vẫn gần hòa về chi phí ($0,073 so với $0,068) vì SQL đã gom dữ liệu trong server.
- Chưa đo cấu hình "Castwork có snippet": mỗi lần chạy benchmark dùng một `CASTWORK_HOME` mới, và Claude viết code khác nhau giữa các phiên nên miner không gom được (xem giới hạn của P3).

Context ban đầu với 5 tool (`codemode`, `approve`, `reject`, `snippets`, `approve_snippet`): Castwork thêm 1.294 token, gắn thẳng fs + db thêm 3.610 token. Benchmark trên chạy với mô tả tool trước khi rút gọn (thêm 1.548 token).

### Phát hành

Bản 1.2.0 không phát hành được. Tag `orvex-v1.2.0` trỏ vào commit trước commit cập nhật checksum, nên binary build từ tag không khớp `SHA256SUMS` và workflow dừng. Main lại đã đặt `BINARY_VERSION` 1.2.0, nên plugin tải binary bị lỗi 404. Castwork phát hành lần đầu ở bản 1.3.0, cùng mọi sản phẩm khác, theo [quy trình phát hành chung](products.md).

## Castwork cho Node.js

Ở nhiều công ty, máy dev chỉ cho chạy exe đã ký hoặc exe nằm trong `Program Files`. Nguyên nhân là AppLocker, WDAC, Smart App Control hoặc luật ASR của Defender. Binary `orvex` mà plugin tải về `~/.orvex/plugin` hay `${CLAUDE_PLUGIN_DATA}` vì vậy có thể bị chặn. Castwork cho Node.js là cùng mã Castwork, biên dịch sang WebAssembly. Node.js là chương trình đã ký và thường đã được phép trên máy dev, nên chạy được bản này. File `.wasm` không phải exe hay DLL nên các policy trên không kiểm.

Đây là cách chạy thứ hai, không thay binary. Nó cần Node.js 22.16 trở lên, mà người cài Claude Code bản native có thể chưa có. Cần nói rõ với đội IT là Castwork chạy mã WebAssembly trên Node.js, không giới thiệu nó như một cách lách policy.

### Cách chạy

| Phần          | Binary `orvex`       | Node.js (`castwork-node/`)                                                  |
| ------------- | -------------------- | --------------------------------------------------------------------------- |
| Mã Castwork   | Go                   | Cùng mã Go, `GOOS=js GOARCH=wasm` (`castwork.wasm`)                         |
| Sandbox       | QuickJS trong wazero | QuickJS (`quickjs-emscripten`) trong một worker thread của Node             |
| Execution log | `modernc.org/sqlite` | `node:sqlite`, qua driver `database/sql` nhỏ (`internal/cast/sqlite_js.go`) |
| MCP server    | `os/exec`            | `child_process`                                                             |
| MCP với agent | stdin, stdout        | `process.stdin`, `process.stdout`                                           |

- Go chạy wazero trong WebAssembly chỉ ở chế độ interpreter, chậm khoảng 400 lần (55 giây thay vì 0,14 giây cho cùng một đoạn JS). Vì vậy bản Node để Node chạy QuickJS.
- Lệnh gọi tool trong QuickJS vẫn đồng bộ như bản native. Worker gửi lệnh gọi sang luồng chính rồi chờ bằng `Atomics.wait`. Luồng chính chạy Go, gọi tool và trả lời qua `MessagePort`.
- Khi hết hạn hoặc bị dừng, luồng chính kết thúc worker. Code lặp vô hạn cũng dừng được. Giới hạn bộ nhớ dùng `setMemoryLimit` của QuickJS.
- Go chỉ nhận vài biến môi trường (`HOME`, `ORVEX_*`, `CASTWORK_*`, `CLAUDE_CONFIG_DIR`, `CODEX_HOME`), vì WebAssembly chỉ có vài KB cho môi trường. MCP server vẫn nhận toàn bộ môi trường. `$VAR` trong `env` của server được thay bằng biến của tiến trình Node.
- Mã riêng cho từng bản nằm trong các file có build tag `js` và `!js`: `executor_*.go`, `server_*.go`, `sqlite_*.go` trong `internal/cast`, `castexe.go` và `castnode_js.go` trong `cmd/orvex`. `castwork-node/build.mjs` build `castwork.wasm` từ đúng các file `cast*.go`, `mcpwire.go`, `hookfile.go` và `version.go` của `cmd/orvex`, nên bản Node không kéo theo engine hay Dev Kit.

### Dùng

- **Plugin `castwork`:** launcher chọn cách chạy như sau.
  - `CASTWORK_NODE` có giá trị: luôn chạy bằng Node đó, không tải và không chạy binary. Biến này là đường dẫn tới `node` hoặc `node.exe`, hoặc thư mục chứa nó, ví dụ `C:\Users\<bạn>\code\node-v26.15.1-win-x64`. Node đó không có, không chạy được hoặc cũ hơn 22.16 thì launcher báo lỗi rõ và dừng, không quay sang binary.
  - Trên Windows, nếu `node` trong `PATH` là bản 22.16 trở lên: chạy bằng Node luôn. Máy chặn exe thường ghi lại, có khi báo về IT, mỗi lần một exe bị chặn, nên launcher không tải và không chạy thử binary khi đã có Node dùng được.
  - Các trường hợp còn lại: launcher chạy thử `orvex version` trước khi phục vụ MCP. Nếu tải binary lỗi, hoặc binary bị chặn hay không chạy, launcher báo đúng lý do, tải `castwork-node-<version>.tgz` từ cùng release, kiểm tra SHA-256 từng file với `castwork-plugin/NODE_SHA256SUMS` rồi chạy `castwork.mjs` bằng Node.
  - `CASTWORK_RUNTIME=native` hoặc `node` buộc một cách chạy; `native` bỏ qua `CASTWORK_NODE`. Plugin `orvex` (Dev Kit) không dùng bản Node.
- **Gói zip không có exe:** `castwork-plugin-node-<version>.zip` có sẵn ba file của bản Node và luôn chạy bằng Node. Gói này dùng cho máy không được có file exe nào trong thư mục người dùng, hoặc không vào được GitHub.
- **Ngoài plugin:** `npm install -g ./castwork-node-<version>.tgz` rồi `castwork cast init`. Lệnh `init` ghi `node …/castwork.mjs cast mcp` vào cấu hình của Claude Code hoặc Codex.

### Số đo

Đo trên Linux, Node 22, cùng máy, cùng đoạn code (vòng lặp 1 triệu lần và `JSON.stringify` 20.000 object) gọi qua MCP:

|                        | Binary        | Node.js                                                     |
| ---------------------- | ------------- | ----------------------------------------------------------- |
| Trả lời `initialize`   | 7 ms          | 358 ms (nạp `castwork.wasm`)                                |
| `codemode` lần đầu     | 1.367 ms      | 558 ms                                                      |
| `codemode` các lần sau | khoảng 810 ms | khoảng 150 ms                                               |
| Kích thước             | binary 47 MB  | `castwork.wasm` 31 MB (gzip 6,7 MB) và `sandbox.mjs` 0,9 MB |

Bản Node khởi động chậm hơn nhưng chạy code nhanh hơn, vì V8 biên dịch QuickJS sang mã máy còn wazero thì không.

### Kiểm tra

- `cd castwork-node && npm ci && node build.mjs && npm test`: test đầu-cuối qua MCP với một MCP server giả. Test gồm: gọi tool, ghi log vào SQLite, giới hạn thời gian và bộ nhớ, sandbox không chạm được Node và file, hỏi người dùng qua elicitation, `init`.
- `GOOS=js GOARCH=wasm go test -exec "node $PWD/castwork-node/test/go-test-exec.mjs" ./internal/cast`: chạy chính các test Go của `internal/cast` trên Node. Server giả là file test wasm, chạy lại qua runner.
- CI (`claude-plugin.yml`) chạy test đầu-cuối trên Linux, macOS và Windows. Workflow phát hành chạy lại trước khi đăng.
