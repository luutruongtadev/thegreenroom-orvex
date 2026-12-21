# Orvex Dev Kit trong Claude Code

Plugin dùng MCP, hook và skill trong phiên hiện tại. Claude Code đọc và sửa mã, tạo subagent, chạy test. Orvex giữ phiên bản workflow, bước đang chờ, ngân sách, lịch sử và cổng duyệt. Các lệnh headless không cần chạy khi dùng plugin.

## Cài trực tiếp trong Claude Code

Trong phiên Claude Code, tại một dự án tin cậy, gõ hai lệnh sau vào ô chat:

```text
/plugin marketplace add luutruongtadev/thegreenroom-orvex
/plugin install orvex@orvex-dev-kit
```

Lệnh đầu thêm marketplace `orvex-dev-kit` từ repo GitHub. Chỉ cần `owner/repo`, không cần `https://github.com/`. Lệnh sau cài plugin `orvex` từ marketplace đó. Không cần tải zip, không cần quyền admin. Nếu máy không SSH được tới GitHub và lệnh đầu báo lỗi, dùng URL đầy đủ `https://github.com/luutruongtadev/thegreenroom-orvex.git`.

Trong terminal (PowerShell, cmd, Git Bash, shell của Linux và macOS), thêm `claude` ở đầu thay cho dấu `/`:

```sh
claude plugin marketplace add luutruongtadev/thegreenroom-orvex
claude plugin install orvex@orvex-dev-kit
```

Để cài đúng một bản phát hành thay vì nhánh main, thêm tag vào lệnh đầu, ví dụ `/plugin marketplace add luutruongtadev/thegreenroom-orvex#orvex-v1.3.0`. Khi có bản mới, chạy `/plugin marketplace update orvex-dev-kit`, cập nhật Orvex trong `/plugin`, rồi `/reload-plugins`. Nếu trước đó đã cài từ file zip, gỡ bằng `/plugin uninstall orvex@orvex-dev-kit` và `/plugin marketplace remove orvex-dev-kit` trước, vì hai cách dùng chung tên marketplace.

Nếu Claude Code báo chờ kích hoạt, dùng `/reload-plugins` hoặc mở phiên mới. Kiểm tra Orvex đã kết nối trong `/mcp`. Khi MCP được mở lần đầu, launcher chọn Linux, macOS hoặc Windows và CPU amd64 hoặc arm64. Dùng Claude Code CLI hiện hành và Git. Trên Windows, chỉ cần Git for Windows với `git.exe` trong PATH. MCP và hook dùng shell đi kèm Git qua một alias tạm thời, không sửa cấu hình Git và không gọi bash của WSL. Không cần thêm Git Bash vào PATH, cài Node.js hoặc tải ZIP. Trên Linux và macOS, launcher dùng /bin/sh, curl, gzip và sha256sum hoặc shasum. Với Linux tối giản, các tiện ích này có thể chưa có sẵn.

Plugin 1.3.0 tự tải [Orvex 1.3.0](https://github.com/luutruongtadev/thegreenroom-orvex/releases/tag/orvex-v1.3.0). `/orvex:init autonomous` chọn lệnh test của bước Check theo stack của dự án (Maven, Gradle, npm, Go, pytest).

Launcher tải đúng phiên bản từ [GitHub Releases](https://github.com/luutruongtadev/thegreenroom-orvex/releases), đối chiếu SHA-256 của binary giải nén với plugin/SHA256SUMS rồi mới đưa vào `${CLAUDE_PLUGIN_DATA}/bin/<version>`. MCP và hook dùng cùng cache. Chỉ MCP tải file. Nếu có lỗi checksum, kiểm tra mạng, phiên bản marketplace và kết nối lại MCP. Không bỏ qua kiểm tra. Gói cài trực tiếp không cần Go, GitHub CLI hay Docker.

## Castwork, plugin thứ hai

Từ bản 1.3.0, cùng marketplace có plugin `castwork` ([docs/castwork.md](castwork.md)). Plugin này không cần Orvex Dev Kit:

```text
/plugin install castwork@orvex-dev-kit
```

- Plugin chạy `orvex cast mcp` qua cùng launcher, cùng phiên bản binary và cùng `SHA256SUMS` với plugin `orvex`. CI và workflow phát hành kiểm tra hai bản luôn giống nhau.
- `/castwork:setup` giúp chọn MCP server cho codemode, ghi vào `~/.castwork/config.json`.
- `/castwork:snippets` dùng để xem và duyệt snippet.
- Skill `castwork` dặn Claude khi nào dùng `codemode`, cách lấy phần kết quả lớn và cách xử lý lần chạy bị dừng.
- Hook `PreToolUse` của plugin buộc Claude Code hỏi người dùng trước `approve` và `approve_snippet`, kể cả khi các tool Castwork đã được allow.
- Nếu binary không chạy được trên máy, ví dụ bị AppLocker, WDAC hay Smart App Control chặn, launcher chuyển sang [Castwork cho Node.js](castwork.md#castwork-cho-nodejs) (cần Node.js 22.16 trở lên). `CASTWORK_RUNTIME=native` hoặc `node` buộc một cách chạy, và `CASTWORK_NODE` chọn đúng `node` để chạy. Trên Windows, khi có Node 22.16 trở lên, plugin dùng Node luôn mà không tải binary.
- Mỗi bản phát hành có `castwork-plugin-<os>-<arch>-<version>.zip` (có binary và bản Node) và `castwork-plugin-node-<version>.zip` (không có file exe). Xem [sản phẩm và phát hành](products.md).

Launcher bỏ qua DATABASE_URL của ứng dụng. Mặc định PostgreSQL được tạo riêng dưới ~/.orvex/pg. Nếu máy không có PostgreSQL, lần đầu sẽ tải thêm bản nhúng từ Maven Central. Maven Central không có bản nhúng cho Windows trên ARM, nên trên máy này cần cài PostgreSQL (hoặc đặt PG_BIN tới thư mục bin của nó) hay dùng ORVEX_PLUGIN_DATABASE_URL. Chạy bằng tài khoản thường. Nếu muốn tự quản lý database, đặt ORVEX_PLUGIN_DATABASE_URL cho database riêng của Orvex trước khi mở Claude Code. Không trỏ tới production. Engine chạy migration và xử lý timer. Một cluster nhúng chỉ dành cho một tiến trình MCP tại một thời điểm. Khi nâng cấp từ cấu hình dùng DATABASE_URL, chuyển kết nối riêng của Dev Kit sang ORVEX_PLUGIN_DATABASE_URL để giữ lịch sử cũ.

## Các lệnh

| Lệnh                              | Dùng khi                                                                                   |
| --------------------------------- | ------------------------------------------------------------------------------------------ |
| `/orvex:guide [việc cần làm]`     | Chưa biết bắt đầu từ đâu. Claude chỉ lệnh phù hợp, không tự chạy.                          |
| `/orvex:fix <KEY \| mô tả>`       | Sửa một lỗi từ ticket Jira hoặc mô tả, qua flows/fix.bpmn.                                 |
| `/orvex:init [mẫu]`               | Tạo flow mẫu trong `flows/`.                                                               |
| `/orvex:run FILE [key=value ...]` | Chạy một flow trong phiên.                                                                 |
| `/orvex:status [RUN]`             | Xem bước, ngân sách, yêu cầu duyệt và việc tiếp theo.                                      |
| `/orvex:approve [RUN]`            | Duyệt hoặc từ chối một yêu cầu, kèm lý do.                                                 |
| `/orvex:report [RUN]`             | Tóm tắt bằng chứng (SHA đã test, lệnh test, số lượt, người duyệt) để dán vào PR hoặc Jira. |

## Dev Kit 1.1.0 — từ yêu cầu đến commit đã duyệt

Claude Code làm việc trong phiên của bạn. Dùng BPMN để quyết định nhánh nào phải làm lại và khi nào cần duyệt. Plugin thu kết quả, chạy các lệnh đã khai báo và giữ SHA được kiểm tra. Không cần thêm API key cho phần kiểm tra bằng lệnh.

### Thử nhanh trong repo Git có commit

```text
/orvex:init team-review
/orvex:validate flows/team-review.bpmn
/orvex:dry-run flows/team-review.bpmn
```

Đọc file, kiểm tra quyền và commit trước khi chạy `/orvex:review Kiểm tra quyền truy cập API`. Mẫu này dùng hai reviewer. Để soạn quy trình mới trong Claude Code, thử lệnh sau.

```text
/orvex:create Backend Go và frontend npm làm song song. QA sở hữu tests/. Cho phép sửa mỗi nhánh tối đa ba lượt. Chạy bộ test chung trước khi tôi duyệt.
```

Claude soạn file từ mẫu và chạy kiểm tra cấu hình. Chất lượng file sinh ra phụ thuộc model. Đọc lại mọi lệnh trước khi chạy. Mẫu `delivery` giả định có Go module ở gốc và dự án npm ở frontend/. Chỉnh lệnh và phạm vi theo repo. QA chỉ kiểm tra biên dịch trước khi gộp vì hai nhánh còn lại có thể đang thay đổi API. Test nghiệp vụ chạy sau khi gộp.

| Phiên bản roadmap | Cách sử dụng                                                                        |
| ----------------- | ----------------------------------------------------------------------------------- |
| P5.9–5.10         | Khai báo worker, biến, quyền và hợp đồng bàn giao trong BPMN.                       |
| P5.11–5.12        | Chạy checks, nhận lỗi, số lượt và kết quả qua mapping. Gateway quyết định việc sửa. |
| P5.13             | Gộp theo danh sách SHA đã xác minh vào worktree riêng, kiểm tra kết quả chung.      |
| P5.14–5.15        | `/orvex:create`, `/orvex:validate FILE`, `/orvex:dry-run FILE [SUITE.json]`.        |
| P5.16–5.17        | `/orvex:resume RUN`, `/orvex:status RUN`, `/orvex:report RUN`.                      |
| P5.18             | Bài thử lặp lại được trong TestDeliveryBenchmark.                                   |
| P5.19             | `/orvex:init delivery`, `hotfix` cho repo có src/, `consensus` cho biểu quyết.      |
| P5.20             | Thu kết quả theo all, any, quorum, first-success hoặc competitive.                  |

### Hợp đồng bàn giao trong BPMN

Ví dụ giá trị JSON của thuộc tính Zeebe `orvex.dev` trên serviceTask dùng worker `claude-session`. Dùng dấu nháy đơn bao quanh giá trị XML và escape các ký tự đặc biệt. Các mẫu có sẵn diagram để mở bằng BPMN Modeler.

```json
{
  "worktree": "backend",
  "run": "false",
  "contract": {
    "allow": ["backend/**"],
    "deny": ["backend/testdata/**"],
    "checks": [
      { "id": "build", "command": "go build ./backend/...", "seconds": 40 },
      { "id": "unit", "command": "go test ./backend/...", "seconds": 60 }
    ]
  },
  "ok": "passed",
  "attempt": "attempt"
}
```

- Khai báo `orvex.results` với `{"passed":"bool","attempt":"int"}`. Dùng zeebe:output ánh xạ vào biến riêng của từng nhánh, ví dụ backendPassed và backendAttempt. Gateway quay lại khi `!backendPassed && backendAttempt < 3`. Mỗi lần quay lại tính một lượt. Plugin tính hai trường này. Worker chỉ nộp trường được giao.
- `run` dành cho headless. Trong phiên Claude Code, kiểm tra bằng `contract.checks` theo thứ tự rồi đến `until` nếu có. Checks dùng checkout tạm từ commit thật, không có file untracked, node_modules hay thay đổi chưa commit. Chuẩn bị dependency phù hợp. Mỗi lệnh có thể đặt 1–100 giây. Toàn bộ một MCP call có giới hạn hai phút. Lệnh lỗi dừng chuỗi. Khi thiếu `ok`, lỗi chặn bàn giao. Lỗi hạ tầng và checkout thay đổi luôn chặn.
- Đặt `contract.requireChanges: true` để chặn bàn giao khi cây Git không đổi so với base của run. Mẫu delivery bật điều kiện này cho cả ba nhánh. Điều kiện này không xác minh ý nghĩa của thay đổi.
- Scope dùng đường dẫn từ gốc với dấu /, glob từng thành phần và hậu tố /**. Danh sách deny ưu tiên. Hook kiểm tra các tool sửa file được nhận diện. Khi bàn giao, plugin so sánh cây Git đã commit với base, bao gồm hai phía của rename. Không phát hiện mọi thay đổi tạm thời, file bị ignore hoặc tác động ngoài Git. Đặt `readonly: true` trong contract để giới hạn tool ở Read, Glob, Grep. Không coi máy chạy check là sandbox. Không chạy model, mã hay lệnh chưa tin cậy trên máy chứa dữ liệu nhạy cảm.
- Với nhiều role đặt contract riêng trong từng agent. Dùng worktree riêng cho các nhánh ghi. Đặt `orvex.budget` cho giới hạn theo task, ví dụ `{"toolCalls":60,"seconds":900}`. Không suy ra token hoặc chi phí từ số lệnh. Khi Claude không báo usage, plugin không thể đảm bảo quota token hay chi phí.
- Integration dùng `merge` là danh sách tên theo thứ tự, `worktree` riêng và `until`. Có thể thêm `outcome` trỏ đến trường kết quả string cho passed, conflict, build_failed (check tên build), integration_failed hoặc stale_base. Khai báo `ok` để định tuyến lỗi. Bản tích hợp thất bại không có SHA được duyệt. Xem queue, revision, commit, files, mã thoát và ms trong evidence của run_status. Đoạn lỗi giới hạn 1 KiB, lọc bí mật theo từ khóa chỉ là biện pháp hỗ trợ. Tránh in bí mật vào log. Dữ liệu cục bộ không có chữ ký chống giả mạo.
- Nếu agent bị bỏ dở khi MCP còn sống, xác nhận đã dừng toàn bộ worker của task trước khi dùng `orvex_release_step(run,step,key)` qua resume. Chờ hết lease, đọc lại trạng thái rồi khôi phục. Có thể gắn lại worktree đã tháo sạch nếu branch còn nguyên. Khi Git còn đăng ký thư mục bị mất, dừng để kiểm tra. Không tự xóa branch hay file người dùng.

### Mô phỏng và đánh giá

`orvex_flow_plan(file)` đọc model và cấu hình. Nó kiểm tra kiểu kết quả, trường được giao, nhánh gộp, tên check và cảnh báo khi trùng mẫu allow, chia sẻ worktree hoặc có vòng lặp. Đây không phải chứng minh mọi đường đi đều hữu hạn. `orvex_dry_run(file,suite)` dùng Verify hiện có với mock ở mức task, không chạy shell, judge, agent hay kiểm tra quyền thực tế. Ví dụ suite cho team-review.

```json
{
  "Cases": [{ "ID": "risk", "Variables": { "task": "kiểm tra API" } }],
  "Mocks": {
    "claude-session": {
      "Output": {
        "correct": true,
        "safe": false,
        "findings": "",
        "risks": "thiếu kiểm tra quyền"
      }
    }
  }
}
```

Với `execution: parallel`, các chế độ khác all chỉ dùng cho vai trò chỉ đọc, mỗi role trả toàn bộ schema giống nhau. any nhận kết quả hợp lệ đầu tiên. quorum yêu cầu số phiếu giống hệt nhau lớn hơn một nửa, kể cả nội dung chuỗi. Dùng trường bool hoặc mã ngắn khi bỏ phiếu. first-success nhận kết quả đầu tiên được `judge` chấp nhận. competitive chờ mọi role rồi chọn điểm cao nhất, hòa điểm theo thứ tự khai báo. Judge là lệnh shell tin cậy nhận JSON qua biến môi trường ORVEX_RESULT, tối đa 30 giây. Exit 0 là chấp nhận, competitive yêu cầu stdout là số nguyên 0–100. Không dùng eval với kết quả. Không có kết quả hợp lệ thì báo lỗi task. Claude chịu trách nhiệm dừng các subagent còn chạy khi hoàn tất sớm, plugin từ chối kết quả đến muộn.

Bài thử có thể chạy với Go, Git, Node/npm và PostgreSQL dành riêng cho test.

```sh
ORVEX_TEST_DB="$TEST_DATABASE_URL" go test ./cmd/orvex -run '^TestDeliveryBenchmark$' -count=3 -v
```

Bài thử tạo repo Go và npm, giao ba task trước khi nhận kết quả, cố ý sửa ngoài phạm vi và làm build lỗi, sửa một nhánh, chạy test chung rồi kiểm tra SHA sau duyệt. Worker và quyết định duyệt được lập trình sẵn. Các lệnh, Git và DB là thật. Thời gian này chỉ đo kịch bản trên máy chạy test, không đo năng lực hay chi phí model.

### Workflow của dự án quyết định thứ tự và điều kiện

| Lệnh                    | File mặc định          | Hành vi của **mẫu**                                                                |
| ----------------------- | ---------------------- | ---------------------------------------------------------------------------------- |
| `/orvex:feature <task>` | flows/feature.bpmn     | Hai vai trò lập kế hoạch tuần tự, duyệt kế hoạch, phát triển và kiểm tra.          |
| `/orvex:fix <task>`     | flows/fix.bpmn         | Điều tra lỗi, lập kế hoạch kiểm thử, duyệt và sửa. Có thể đọc ticket qua Jira MCP. |
| `/orvex:review <task>`  | flows/team-review.bpmn | Hai người đánh giá song song trong một task.                                       |
| `/orvex:release <task>` | flows/release.bpmn     | Đánh giá song song và xin ký duyệt khi đạt. Không phát hành hay deploy.            |
| `/orvex:resume RUN`     | Run hiện tại           | Đọc lại trạng thái và tiếp tục phần còn thiếu.                                     |

Lần đầu dùng shortcut khi chưa có file, Claude tạo mẫu và dừng để bạn đọc, sửa và commit. Lần sau dùng file đã có. Với tên file hoặc biến khác, dùng `/orvex:run`. Mỗi lần chạy mới lấy cấu hình lúc bắt đầu. Claude Code thực hiện công việc. Plugin giao task đang sẵn sàng và thu kết quả. Engine dùng gateway trong BPMN để chọn nhánh.

Ví dụ, chạy `/orvex:init team-review`, đọc và commit file rồi chạy `/orvex:review Kiểm tra phân quyền API đặt hàng`. Task Inspect có hai vai trò. Dù ai xong trước, plugin chờ cả hai. Gateway Verdict kiểm tra `correct && safe`. Nếu một kết quả là false, mẫu đi đến NeedsWork. Bạn có thể sửa đích của nhánh trong BPMN và chạy lại với run mới.

Cấu hình nằm trong thuộc tính `orvex.dev` của Inspect. Muốn tách riêng, xóa đúng thuộc tính này, giữ nguyên khai báo kết quả và mapping, rồi tạo `flows/team-review.dev.yaml` như sau.

```yaml
steps:
  Inspect:
    execution: parallel
    completion: all
    agents:
      - role: correctness
        prompt: Kiểm tra yêu cầu và dẫn chứng bằng file và dòng.
        results: [correct, findings]
      - role: risk
        prompt: Đánh giá nguy cơ lộ dữ liệu và lỗi hồi quy.
        results: [safe, risks]
```

- Mỗi task có thể dùng một agent thường hoặc danh sách `agents`. Mỗi role cần một subagent riêng. Mặc định `sequential`, vai trò tiếp theo nhận `previous`. Chế độ `parallel` cho phép nhận việc đồng thời. Mặc định `completion: all`. Tách các task có vòng đời độc lập bằng parallel gateway trong BPMN.
- Có thể thay `prompt` bằng `instruction: agents/review.md` (từ gốc repo, tối đa 64 KiB, nội dung lưu lúc bắt đầu) và thêm `skill` để Claude tìm skill tương ứng. Plugin không tự cài hay chứng minh agent đã sử dụng skill.
- Các role phải chia đủ trường kết quả của task, không trùng nhau. Để lấy `safe` từ lệnh kiểm tra, bỏ nó khỏi `results` của risk, thêm `until: "make security-test"` và `ok: safe` vào role đó. Exit 0 cho true, 1–125 cho false. Nếu không có `ok`, lệnh phải thành công mới nhận kết quả. Lỗi thực thi khác với kết quả nghiệp vụ âm. Báo lỗi bằng `step_fail` ảnh hưởng cả task.
- Lệnh chạy trên máy với quyền của bạn. Đọc kỹ trước khi cho phép. Dùng `worktree` có tên riêng cho từng role ghi code song song. Role không khai báo tên có thể dùng chung thư mục của run. Worktree không cô lập quyền truy cập.
- Dùng một MCP server cho mỗi run đang hoạt động. `/orvex:status RUN` hiển thị các vai trò và kết quả gần nhất theo task. Tiến độ từng vai trò nằm trong trạng thái cục bộ của plugin, cần giữ cả dữ liệu này và DB. Khi mất phiên, mở phiên mới trên cùng máy, dùng `/orvex:resume RUN`. Chờ lease hết hạn và xác nhận thao tác khôi phục nếu được đề nghị. Kết quả đã lưu của lần vào task đó được giữ lại. Vòng BPMN quay lại task sẽ thu kết quả mới. Không tự duyệt thay người hoặc bỏ qua lỗi ngân sách.

## Khởi tạo dự án

```text
/orvex:init parallel
```

Chọn một mẫu hoặc gọi `/orvex:init` để Claude hỏi. Lệnh chỉ tạo file trong flows/, không commit và không chạy workflow. Nếu file khác nội dung, Orvex giữ nguyên và báo xung đột. Nếu file giống hệt, lần chạy sau báo created=false.

| Mẫu         | File             | Đầu vào             |
| ----------- | ---------------- | ------------------- |
| feature     | feature.bpmn     | task                |
| fix         | fix.bpmn         | task                |
| team-review | team-review.bpmn | task                |
| release     | release.bpmn     | task                |
| autonomous  | autonomous.bpmn  | task                |
| parallel    | parallel.bpmn    | feature, fix, tests |
| solo        | solo.yaml        | task                |
| bugfix      | bugfix.yaml      | task                |
| review      | review.yaml      | task                |
| custom      | custom.yaml      | task                |

Mẫu YAML là điểm khởi đầu. Hãy đọc và điều chỉnh quyền, mô tả bước và tiêu chí nghiệm thu trước khi chạy. Các mẫu yêu cầu xác nhận Bash. Mẫu review yêu cầu Claude chỉ đọc trong mô tả, chưa áp dụng sandbox chỉ đọc. Hai mẫu parallel và autonomous có cổng merge và promote.

## Sửa code theo phản hồi với autonomous

Mở Claude Code ở gốc repo Git sạch, bật chế độ duyệt tương tác và chạy `/orvex:init autonomous`. Đọc và commit file `flows/autonomous.bpmn` trước khi chạy. `orvex_init` chọn `until` của bước Check theo file build ở gốc repo: `./mvnw -q test` (có `mvnw`), `mvn -q test` (có `pom.xml`), `./gradlew test`, `gradle test`, `npm test` (khi `package.json` có script test), `go test ./...` hoặc `pytest -q`. Không nhận ra stack thì giữ `go test ./...`. Kiểm tra lại và sửa thành lệnh test thật của dự án nếu cần, lệnh phải chạy được offline trên checkout sạch. Chỉ dùng lệnh tin cậy vì test chạy trên máy của bạn.

```text
/orvex:run flows/autonomous.bpmn task="Sửa lỗi trả về 500 khi tìm kiếm với chuỗi rỗng và thêm regression test"
```

1. Claude sửa và commit trên worktree `dev`. Mỗi lần quay lại, Claude nhận lý do từ chối hoặc mã lỗi trong `feedback`. Khi test lỗi, chạy lại lệnh trong worktree dev để xem log. Orvex không chép stdout của test vào biến quy trình.
2. Orvex gộp vào worktree `candidate` và chạy test. Chỉ khi test thành công mới hỏi người duyệt. Từ chối nghĩa là yêu cầu sửa tiếp. Mỗi lần duyệt dùng một khóa mới và chỉ cho phép fast-forward đúng SHA đã test trên nhánh gốc chưa thay đổi.
3. Test thất bại hoặc người duyệt từ chối đều dùng một lượt. Sau 5 lượt chưa đạt, `Handoff` chờ developer tiếp quản. Xác nhận bàn giao sẽ kết thúc mà không merge. Đổi số lượt tại điều kiện `attempt < 5` của nhánh Revise. MCP tính `attempt` từ lịch sử bước Check, không nhận số lượt do Claude khai báo.
4. Mỗi lần Develop có ngân sách 60 tool calls và 900 giây, kiểm tra khi ghi activity. Vượt ngân sách mở incident. Lỗi Git, timeout, lệnh không tồn tại hoặc test làm thay đổi checkout sẽ dừng ở cổng kiểm tra để xử lý. Các mã thoát 1–125 khi checkout sạch được coi là test không đạt, kể cả khi nguyên nhân là cấu hình dự án.

## Cài từ file zip

Mỗi máy dùng một file `orvex-plugin-<os>-<arch>-<version>.zip`: Linux chọn linux, macOS chọn darwin, Windows chọn windows; x86-64 dùng amd64, Apple Silicon và Windows trên ARM dùng arm64. File zip là một marketplace có sẵn plugin và binary, nên cài không cần mạng. Tải file từ trang [GitHub Releases](https://github.com/luutruongtadev/thegreenroom-orvex/releases), mục Assets của bản orvex-vX.Y.Z. Chạy `$env:PROCESSOR_ARCHITECTURE` trong PowerShell để biết máy Windows là AMD64 hay ARM64. Chọn sai loại thì Git báo "Permission denied" khi chạy binary.

Kiểm tra SHA-256 với file `.sha256` đi kèm (`sha256sum -c`, trên macOS `shasum -a 256 -c`, trên Windows so `(Get-FileHash <file>).Hash` với nội dung file `.sha256`). Giải nén vào một thư mục cố định và giữ thư mục đó. Trên Windows chạy thêm `Get-ChildItem -Recurse <thư mục> | Unblock-File`.

Nếu đã cài từ GitHub, gỡ trước vì cùng tên marketplace: `/plugin uninstall orvex@orvex-dev-kit` rồi `/plugin marketplace remove orvex-dev-kit`. Sau đó:

```text
/plugin marketplace add C:/Users/you/orvex-plugin-windows-amd64
/plugin install orvex@orvex-dev-kit
/reload-plugins
```

Đường dẫn là thư mục có `.claude-plugin/marketplace.json`, dùng `/` kể cả trên Windows. Để cập nhật, giải nén bản mới đè lên cùng thư mục rồi chạy `/plugin marketplace update orvex-dev-kit`. Trong gói có `INSTALL.md` với cùng hướng dẫn. Lệnh `run` và `until` của flow chạy bằng bash của Git for Windows, xem [Dev Kit trên Windows](dev-kit.md#windows).

Người phát hành tạo gói bằng `scripts/package-claude-plugin.sh [thư mục]` với `GOOS` và `GOARCH`. Gói build binary từ commit hiện tại và lấy version từ `plugin/.claude-plugin/plugin.json`, hoặc từ `ORVEX_VERSION` nếu có. Workflow Orvex Claude plugin cũng tạo các gói này làm artifact cho mỗi commit để thử.

## Dành cho người phát hành

Đặt version của plugin và plugin/BINARY_VERSION thành X.Y.Z. Chạy workflow Orvex Claude plugin trên nhánh chuẩn bị phát hành. Chép sáu dòng SHA-256 từ log các job bundle vào plugin/SHA256SUMS theo thứ tự tên file. Đẩy tag orvex-vX.Y.Z cho commit đã kiểm thử chứa đủ checksum. Workflow devkit-release.yml kiểm tra từng binary trước khi xuất bản sáu gói ZIP và sáu binary nén cùng SHA256SUMS và PLUGIN-SHA256SUMS. Nếu release của tag đã có (tạo tay trên GitHub hoặc từ lần chạy trước), workflow giữ ghi chú và tải đè các file lên release đó. Kiểm tra cài đặt từ tag trước khi cập nhật main.

## Chạy thử trong repo Git sạch

Dùng một repo thử nghiệm có commit và danh tính Git. Chạy `/orvex:init parallel`, kiểm tra và commit riêng `flows/parallel.bpmn` trước khi bắt đầu. Mở Claude Code tại gốc repo.

```text
/orvex:run flows/parallel.bpmn feature="search" fix="empty input" tests="coverage"
/orvex:status
/orvex:approve
```

Có thể nói “Chạy flow flows/parallel.bpmn với feature=search, fix=empty, tests=coverage”. Mẫu yêu cầu ba subagent ghi mục tiêu vào ba file nhỏ. Mỗi subagent nhận một job, commit trong worktree được giao và báo kết quả. Parent gọi merge_gate khi đến bước Integrate. Kiểm tra SHA, diff và kết quả test trước khi trả lời. Từ chối đi đến Rejected. Duyệt cho phép nhận bước Promote. Lệnh promote chỉ fast-forward tại máy, không push lên GitHub.

Với task có worktree được đặt tên, dùng Agent không truyền isolation và làm việc trong thư mục Orvex trả về. Cấp thêm worktree native cho cùng một task có thể khiến Claude chặn lệnh Git. Orvex lưu ref trỏ tới commit của từng nhánh để dùng sau khi subagent thoát. Khi không nhận được worktree riêng, Dev Kit dùng worktree của run để tránh sửa chung một checkout. Bước tích hợp cần thư mục ổn định qua nhiều lượt test và duyệt nên dùng worktree riêng của Dev Kit. Cổng kiểm tra lại HEAD, nhánh gốc, trạng thái sạch và SHA đã duyệt. Khi kiểm tra checkout gốc, các file chưa được Git theo dõi dưới .claude/worktrees/ được bỏ qua để các worktree native có thể tồn tại đến cuối phiên. Nếu nhánh đổi, dừng và chạy lại trên base mới.

## Giao thức MCP

Plugin dùng `orvex mcp --dev --claude`. Các tool có tiền tố `orvex_`. Cấu hình MCP thường `orvex mcp` vẫn giữ bộ tool cũ. Codex có thể dùng `orvex mcp --dev` cho một worker qua stdio. Tích hợp Codex này chưa có hook trước tool call, không thực thi action gate hay xác nhận bằng hộp thoại Claude. Chỉ kết nối client tin cậy.

| Tool                                                        | Mục đích                                                                                                      |
| ----------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------- |
| init(template)                                              | Tạo một mẫu đã validate trong flows/.                                                                         |
| flow_start(file, vars)                                      | Đường dẫn tương đối trong dự án. Dùng lại phiên bản mới nhất nếu nội dung giống nhau.                         |
| step_next(run)                                              | Claim job cho đúng phiên và agent. Trả input, mô tả, kiểu kết quả, until, worktree và tool để kết thúc.       |
| agent_done(run, step, assignment, results)                  | Gửi kết quả của vai trò đang giữ.                                                                             |
| recover(run, step, key)                                     | Thử lại khi lease hết hạn sau xác nhận.                                                                       |
| step_done(run, step, results), step_fail(run, step, reason) | Hoàn tất hoặc báo lỗi job đang giữ.                                                                           |
| run_status(run), approvals(run)                             | Xem bước, ngân sách, yêu cầu đang chờ, quyết định đã có kèm lý do, số tool call theo bước và SHA đã kiểm tra. |
| decide(run, key, approve, reason)                           | Dùng key do approvals trả về. Hỗ trợ human task không form khi duyệt và form accept kiểu bool.                |
| merge_gate(run), promote(run)                               | Gộp và chạy until, sau đó chỉ cập nhật nhánh gốc khi có phê duyệt đúng commit.                                |

Khai báo worker `claude-session` hoặc `agent-cmd`. Đặt mô tả vào name của job. Cấu hình `orvex.dev` trong BPMN hoặc `<tên>.dev.yaml` cạnh model, có thể dùng thêm `orvex.dev.yaml`. Plugin bỏ qua run và agent của headless. Mẫu đặt run thành false để tránh chạy nhầm ở chế độ headless. Plugin thực thi until khi nhận kết quả. Cổng merge tự thực thi until tích hợp bằng shell với quyền người dùng. Kiểm tra kỹ lệnh trong model trước khi cho phép. Worktree không phải sandbox.

## Quyền và giới hạn

- Hook PreToolUse liên kết `session_id` và `agent_id` bằng biên nhận dùng một lần trong updatedInput. Không tự truyền `_orvex`. Thử nghiệm: đặt `ORVEX_HOOK_META=1` trước khi mở Claude Code để hook không sửa input mà MCP tìm biên nhận theo `tool_use_id` Claude Code gửi trong `_meta`. Cách này tránh việc auto mode từ chối lần gọi đầu. Nếu tool Orvex báo thiếu hook, bỏ biến này. Metadata của bước ở `.orvex/sessions`, thông tin kết nối riêng ở `ORVEX_HOME/sessions` (mặc định dưới ~/.orvex). Không có job thì công cụ thông thường đi qua. Mất kết nối khi có binding thì từ chối. Khi gặp incident, gọi status để đồng bộ lại.
- Có actions thì luật đầu tiên khớp quyết định. Không khớp thì từ chối. Khi không có actions và không bật gate, Claude Code áp dụng quyền gốc. Luật chuỗi trong mẫu chỉ minh họa, không phân tích mọi cú pháp shell. Đừng tắt hook hoặc dùng chế độ bỏ qua quyền.
- `candidateGroups: [me]` yêu cầu Claude hỏi ngay. Ở chế độ quyền auto, dontAsk hoặc bypassPermissions, Claude Code không hiện hộp thoại mà tự quyết, nên Orvex từ chối lệnh và ghi lý do vào bước. Dùng chế độ quyền mặc định (hoặc plan, acceptEdits) cho các bước cần bạn duyệt. PostToolUse và PostToolUseFailure là bằng chứng lệnh được thực thi dù có thể trả mã lỗi. PermissionDenied hoặc kết thúc batch mà chưa có bằng chứng thực thi thì ghi từ chối. Nếu mất sự kiện, kiểm tra approvals trước khi tiếp tục. Nhóm khác phải duyệt bằng Engine có danh tính phù hợp trên cùng database và tenant. Hook đợi tối đa 30 giây, sau đó chặn và cho phép thử lại cùng đối số sau khi được duyệt. Đây là chế độ phát triển cục bộ, không thay thế phân quyền doanh nghiệp.
- Ngân sách plugin đo tool call và thời gian ở các điểm kiểm tra. Không có số token hay chi phí model từ hook. Lease được gia hạn khi MCP còn sống. Hết lease có thể dẫn đến retry hoặc incident. Flow và quyết định lưu trong PostgreSQL. Binding đang chạy không tự phục hồi sau khi tiến trình bị kill.
- Không đặt secret trong lệnh, tên bước, cấu hình, biến, lý do hay kết quả. Activity plugin chỉ ghi metadata của lần gọi. Engine lưu đối số mà luật cần trong bảng actions. Các giá trị đó có thể chứa nội dung command. Dùng biến môi trường và kho secret của bạn.

## Kiểm chứng giao thức

Đã thử Claude Code 2.1.352 bằng API mô hình giả lập trên loopback. CLI thực thi hook thật. Với Bash, PreToolUse có `session_id`, `cwd`, `tool_name`, `tool_input` và `tool_use_id`. Khi gọi Agent, hook trong subagent có thêm `agent_id` và `agent_type`, dùng chung phiên và có thể trùng thư mục với phiên chính. Vì vậy mỗi bước cần gắn với cặp phiên và agent. Mỗi lượt gọi tool dùng ID riêng để đối chiếu kết quả.

Tham khảo [manifest](https://code.claude.com/docs/en/plugins-reference), [marketplace](https://code.claude.com/docs/en/plugin-marketplaces) và [hook](https://code.claude.com/docs/en/hooks). Chỉ manifest nằm trong thư mục metadata của plugin. Claude Code tự tìm cấu hình MCP, hook, skill và lệnh ở thư mục gốc plugin.

Với gói Linux amd64 cài từ marketplace cục bộ, đã thử hai lượt trên PostgreSQL thật bằng Claude Code 2.1.352, API mô hình giả lập và phản hồi quyền tự động qua stdio. Hook chặn lệnh rm thử nghiệm và hỏi trước git push --dry-run. Cả lượt duyệt và từ chối đều kết thúc, không có push từ bài thử. Test Go riêng kiểm tra flow BPMN song song, worktree Git có sẵn, merge, đổi SHA sau duyệt và promote. Đã chạy thêm parallel.bpmn qua Claude Code với mô hình giả lập, ba subagent native tạo ba worktree, commit, gộp, duyệt và promote. SHA sau promote trùng SHA đã test. Chưa kiểm chứng khả năng tự lập kế hoạch của model Anthropic thật.

Đã kiểm tra hai phiên Claude Code liên tiếp trên Linux với PG_BIN trỏ tới PostgreSQL 19 và không đặt DATABASE_URL. MCP tự khởi động cluster riêng, chạy flow rồi dừng cluster khi Claude đóng kết nối. Phiên sau dùng lại cùng thư mục dữ liệu và cổng.
