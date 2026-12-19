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
- `cast.peek(handle, opts)`: đọc một phần kết quả lớn đã cất (P1).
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

Khai báo connector trong `~/.castwork/config.json` như ở trên, rồi thêm Castwork vào Claude Code:

```bash
claude mcp add castwork -- orvex cast mcp
```

Chạy thử một đoạn code mà không cần agent:

```bash
echo 'async () => (await cast.search("read")).map((t: any) => t.path)' | orvex cast run -
```

Mỗi lần chạy được ghi một dòng vào `~/.castwork/executions.jsonl` (chỉ người dùng đọc được): code, trạng thái, từng lệnh gọi tool với tham số, số byte và thời gian. Kết quả tool không được ghi vào đây.

## P0 đã làm

- `internal/cast`: executor QuickJS/wazero, prelude (namespace, `cast.search`, `cast.describe`, `console`), MCP client stdio, sinh khai báo TypeScript từ JSON Schema, runtime `Codemode`.
- `orvex cast mcp` (tool `codemode`) và `orvex cast run FILE|-`.
- Sandbox:
  - TypeScript được esbuild bỏ phần kiểu.
  - Không có `fetch`, `require` hay `process`; WASI của wazero không có mạng.
  - Thư mục gốc trong sandbox là một thư mục tạm rỗng, xóa sau mỗi lần chạy. Có test thử đọc `/etc/passwd` và liệt kê thư mục gốc.
  - Giới hạn thời gian dùng hủy context.
  - Giới hạn heap của chính QuickJS không có tác dụng trong WebAssembly (đã thử: tiến trình ăn bộ nhớ tới khi bị kernel giết), nên Castwork theo dõi kích thước bộ nhớ wasm và dừng lần chạy khi vượt giới hạn (mặc định 64 MB).
- Giới hạn khác: 200 lệnh gọi tool mỗi lần chạy; kết quả trả về agent tối đa 16 KB, dài hơn thì trả bản xem trước (P1 sẽ cất kết quả đầy đủ sau một handle).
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

### Việc tiếp theo (P1)

- Result store và `cast.peek(handle)` thay cho bản xem trước 16 KB.
- Execution log trong SQLite thay cho file JSONL.
- `orvex cast init` cho Claude Code và Codex; plugin `castwork` trong marketplace.
- Năm bài benchmark, mỗi bài chạy 3 lần.
