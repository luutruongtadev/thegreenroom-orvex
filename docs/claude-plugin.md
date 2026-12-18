# Orvex Dev Kit trong Claude Code

Plugin dùng MCP, hook và skill trong phiên hiện tại. Claude Code đọc và sửa mã, tạo subagent, chạy test. Orvex giữ phiên bản workflow, bước đang chờ, ngân sách, lịch sử và cổng duyệt. Các lệnh headless không cần chạy khi dùng plugin.

## Cài từ gói có sẵn binary

Dùng Git, Claude Code và tài khoản hệ điều hành thường. Chọn artifact **Orvex Claude plugin** trong GitHub Actions của commit tin cậy. Linux chọn linux, macOS chọn darwin, Windows chọn windows. x86-64 dùng amd64, Apple Silicon và Windows trên ARM dùng arm64. Giải nén ZIP của artifact, kiểm tra SHA-256 rồi giải nén gói bên trong (tar.gz trên Linux và macOS, zip trên Windows). Ví dụ trên Linux:

```sh
sha256sum -c orvex-claude-linux-amd64.tar.gz.sha256
tar -xzf orvex-claude-linux-amd64.tar.gz
```

Trên macOS dùng `shasum -a 256 -c`. Trên Windows, trong PowerShell:

```powershell
(Get-FileHash orvex-claude-windows-amd64.zip -Algorithm SHA256).Hash
Get-Content orvex-claude-windows-amd64.zip.sha256
Expand-Archive orvex-claude-windows-amd64.zip -DestinationPath .
```

Hai giá trị băm phải giống nhau (không phân biệt hoa thường). Gói Windows đặt `orvex.exe` trong `plugin/scripts`; hook và MCP gọi nó qua cùng tên `scripts/orvex`. Lệnh `run` và `until` của flow chạy bằng bash của Git for Windows, xem [Dev Kit trên Windows](dev-kit.md#windows).

Giữ thư mục vừa giải nén. Trong Claude Code, dùng đường dẫn tuyệt đối tới thư mục có `.claude-plugin/marketplace.json`:

```text
/plugin marketplace add /path/to/orvex-claude-linux-amd64
# Windows: /plugin marketplace add C:/Users/you/orvex-claude-windows-amd64
/plugin install orvex@orvex-dev-kit
/reload-plugins
```

Kiểm tra `/mcp` và `/hooks`. Chỉ bật plugin trong dự án tin cậy. PostgreSQL mở khi MCP khởi động, trước cả flow đầu tiên. **Không để DATABASE_URL trỏ tới database ứng dụng hay production**. Dev Kit sẽ tạo schema, chạy migration và xử lý timer trên database đã chọn. Dùng database dành riêng cho Orvex hoặc bỏ biến này để dùng PostgreSQL cục bộ. Lần đầu có thể phải tải PostgreSQL. Một cluster nhúng phục vụ một tiến trình MCP tại một thời điểm. Với nhiều phiên đồng thời, dùng PostgreSQL riêng qua DATABASE_URL.

## Cài từ source hoặc giao cho coding agent

Có thể đưa đoạn sau cho coding agent:

> Checkout nhánh claude/jolly-hawking-sxd8qx của luutruongtadev/thegreenroom-orvex vào thư mục mới. Xem CLAUDE.md và docs/claude-plugin.md. Kiểm tra Git, Go 1.24.6 và Claude Code. Kiểm tra biến DATABASE_URL có được đặt hay không, không in giá trị. Chạy scripts/package-claude-plugin.sh, kiểm tra checksum, giải nén vào một thư mục mới. Dùng claude plugin validate trên plugin và marketplace. Cài marketplace cục bộ bằng đường dẫn tuyệt đối và cài orvex@orvex-dev-kit. Không ghi đè cài đặt hiện có. Chép plugin/examples/parallel.bpmn vào flows/ của repo thử nghiệm nếu chưa có. Để developer tự duyệt mọi thao tác gộp hoặc phát hành.

Nếu đã có binary `orvex` của đúng phiên bản trong PATH, thêm trực tiếp thư mục gốc checkout bằng `/plugin marketplace add /path/to/thegreenroom-orvex`. Bản GitHub trên nhánh thử nghiệm có thể tải bằng `git clone --branch claude/jolly-hawking-sxd8qx --single-branch https://github.com/luutruongtadev/thegreenroom-orvex.git`. Cài plugin như trên. Plugin ưu tiên binary đóng gói. Bản nguồn cần binary riêng. Trên Windows, launcher của bản nguồn là script POSIX mà Claude Code không chạy được làm MCP server, nên dùng gói Windows. Không cần Node.js để build phần CLI.

## Chạy thử trong repo Git sạch

Dùng một repo thử nghiệm có commit và danh tính Git. Chép `plugin/examples/parallel.bpmn` của gói vào `flows/parallel.bpmn` và commit file mẫu trước khi bắt đầu. Mở Claude Code tại gốc repo.

```text
/orvex:run flows/parallel.bpmn feature="search" fix="empty input" tests="coverage"
/orvex:status
/orvex:approve
```

Có thể nói “Chạy flow flows/parallel.bpmn với feature=search, fix=empty, tests=coverage”. Mẫu yêu cầu ba subagent ghi mục tiêu vào ba file nhỏ. Mỗi subagent nhận một job, commit trong worktree được giao và báo kết quả. Parent gọi merge_gate khi đến bước Integrate. Kiểm tra SHA, diff và kết quả test trước khi trả lời. Từ chối đi đến Rejected. Duyệt cho phép nhận bước Promote. Lệnh promote chỉ fast-forward tại máy, không push lên GitHub.

Claude Code tạo worktree native cho subagent khi hỗ trợ. Orvex lưu ref trỏ tới commit của từng nhánh để dùng sau khi subagent thoát. Khi không nhận được worktree riêng, Dev Kit dùng worktree của run để tránh sửa chung một checkout. Bước tích hợp cần thư mục ổn định qua nhiều lượt test và duyệt nên dùng worktree riêng của Dev Kit. Cổng kiểm tra lại HEAD, nhánh gốc, trạng thái sạch và SHA đã duyệt. Khi kiểm tra checkout gốc, các file chưa được Git theo dõi dưới .claude/worktrees/ được bỏ qua để các worktree native có thể tồn tại đến cuối phiên. Nếu nhánh đổi, dừng và chạy lại trên base mới.

## Giao thức MCP

Plugin dùng `orvex mcp --dev --claude`. Các tool có tiền tố `orvex_`. Cấu hình MCP thường `orvex mcp` vẫn giữ bộ tool cũ. Codex có thể dùng `orvex mcp --dev` cho một worker qua stdio. Tích hợp Codex này chưa có hook trước tool call, không thực thi action gate hay xác nhận bằng hộp thoại Claude. Chỉ kết nối client tin cậy.

| Tool                                                        | Mục đích                                                                                                |
| ----------------------------------------------------------- | ------------------------------------------------------------------------------------------------------- |
| flow_start(file, vars)                                      | Đường dẫn tương đối trong dự án. Dùng lại phiên bản mới nhất nếu nội dung giống nhau.                   |
| step_next(run)                                              | Claim job cho đúng phiên và agent. Trả input, mô tả, kiểu kết quả, until, worktree và tool để kết thúc. |
| step_done(run, step, results), step_fail(run, step, reason) | Hoàn tất hoặc báo lỗi job đang giữ.                                                                     |
| run_status(run), approvals(run)                             | Xem bước, ngân sách, yêu cầu duyệt và SHA đã kiểm tra.                                                  |
| decide(run, key, approve, reason)                           | Dùng key do approvals trả về. Hỗ trợ human task không form khi duyệt và form accept kiểu bool.          |
| merge_gate(run), promote(run)                               | Gộp và chạy until, sau đó chỉ cập nhật nhánh gốc khi có phê duyệt đúng commit.                          |

Khai báo worker `claude-session` hoặc `agent-cmd`. Đặt mô tả vào name của job. Cấu hình `orvex.dev` trong BPMN hoặc `<tên>.dev.yaml` cạnh model, có thể dùng thêm `orvex.dev.yaml`. Plugin bỏ qua run và agent của headless. Mẫu đặt run thành false để tránh chạy nhầm ở chế độ headless. Claude chạy until của từng nhánh. Cổng merge tự thực thi until tích hợp bằng shell với quyền người dùng. Kiểm tra kỹ lệnh trong model trước khi cho phép. Worktree không phải sandbox.

## Quyền và giới hạn

- Hook PreToolUse liên kết `session_id` và `agent_id` bằng biên nhận dùng một lần trong updatedInput. Không tự truyền `_orvex`. Metadata của bước ở `.orvex/sessions`, thông tin kết nối riêng ở `ORVEX_HOME/sessions` (mặc định dưới ~/.orvex). Không có job thì công cụ thông thường đi qua. Mất kết nối khi có binding thì từ chối. Khi gặp incident, gọi status để đồng bộ lại.
- Có actions thì luật đầu tiên khớp quyết định. Không khớp thì từ chối. Khi không có actions và không bật gate, Claude Code áp dụng quyền gốc. Luật chuỗi trong mẫu chỉ minh họa, không phân tích mọi cú pháp shell. Đừng tắt hook hoặc dùng chế độ bỏ qua quyền.
- `candidateGroups: [me]` yêu cầu Claude hỏi ngay. PostToolUse và PostToolUseFailure là bằng chứng lệnh được thực thi dù có thể trả mã lỗi. PermissionDenied hoặc kết thúc batch mà chưa có bằng chứng thực thi thì ghi từ chối. Nếu mất sự kiện, kiểm tra approvals trước khi tiếp tục. Nhóm khác phải duyệt bằng Engine có danh tính phù hợp trên cùng database và tenant. Hook đợi tối đa 30 giây, sau đó chặn và cho phép thử lại cùng đối số sau khi được duyệt. Đây là chế độ phát triển cục bộ, không thay thế phân quyền doanh nghiệp.
- Ngân sách plugin đo tool call và thời gian ở các điểm kiểm tra. Không có số token hay chi phí model từ hook. Lease được gia hạn khi MCP còn sống. Hết lease có thể dẫn đến retry hoặc incident. Flow và quyết định lưu trong PostgreSQL. Binding đang chạy không tự phục hồi sau khi tiến trình bị kill.
- Không đặt secret trong lệnh, tên bước, cấu hình, biến, lý do hay kết quả. Activity plugin chỉ ghi metadata của lần gọi. Engine lưu đối số mà luật cần trong bảng actions. Các giá trị đó có thể chứa nội dung command. Dùng biến môi trường và kho secret của bạn.

## Kiểm chứng giao thức

Đã thử Claude Code 2.1.352 bằng API mô hình giả lập trên loopback. CLI thực thi hook thật. Với Bash, PreToolUse có `session_id`, `cwd`, `tool_name`, `tool_input` và `tool_use_id`. Khi gọi Agent, hook trong subagent có thêm `agent_id` và `agent_type`, dùng chung phiên và có thể trùng thư mục với phiên chính. Vì vậy mỗi bước cần gắn với cặp phiên và agent. Mỗi lượt gọi tool dùng ID riêng để đối chiếu kết quả.

Tham khảo [manifest](https://code.claude.com/docs/en/plugins-reference), [marketplace](https://code.claude.com/docs/en/plugin-marketplaces) và [hook](https://code.claude.com/docs/en/hooks). Chỉ manifest nằm trong thư mục metadata của plugin. Claude Code tự tìm cấu hình MCP, hook, skill và lệnh ở thư mục gốc plugin.

Với gói Linux amd64 cài từ marketplace cục bộ, đã thử hai lượt trên PostgreSQL thật bằng Claude Code 2.1.352, API mô hình giả lập và phản hồi quyền tự động qua stdio. Hook chặn lệnh rm thử nghiệm và hỏi trước git push --dry-run. Cả lượt duyệt và từ chối đều kết thúc, không có push từ bài thử. Test Go riêng kiểm tra flow BPMN song song, worktree Git có sẵn, merge, đổi SHA sau duyệt và promote. Đã chạy thêm parallel.bpmn qua Claude Code với mô hình giả lập, ba subagent native tạo ba worktree, commit, gộp, duyệt và promote. SHA sau promote trùng SHA đã test. Chưa kiểm chứng khả năng tự lập kế hoạch của model Anthropic thật.

Đã kiểm tra hai phiên Claude Code liên tiếp trên Linux với PG_BIN trỏ tới PostgreSQL 19 và không đặt DATABASE_URL. MCP tự khởi động cluster riêng, chạy flow rồi dừng cluster khi Claude đóng kết nối. Phiên sau dùng lại cùng thư mục dữ liệu và cổng.
