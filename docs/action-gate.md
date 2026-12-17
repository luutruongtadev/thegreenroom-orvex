# Cổng kiểm soát hành động của agent

Agent tự quyết định gọi tool nào. Cổng kiểm soát buộc agent hỏi Orvex trước mỗi tool có tác dụng phụ, như ghi sổ, chuyển tiền hay xóa dữ liệu. Orvex áp luật khai báo trong workflow và trả về một trong ba kết quả: cho phép, từ chối, hoặc chờ người duyệt trong Inbox. Mọi quyết định được ghi lại cùng người duyệt và lý do. Quyết định cũng hiện trong tab **Agent**, ngay dưới lời gọi tool.

Agent viết bằng Python dùng `ow.gate` hoặc `@ow.gated`: xem [Agent Python](python-agents.md).

Luật nằm trong định nghĩa workflow, nên đi qua cùng quy trình với phần còn lại: có phiên bản, được Verify kiểm tra, và đi qua cổng release lên production.

[Ảnh Inbox](screenshots/gate-inbox.png) · [Ảnh lời gọi bị từ chối](screenshots/gate-rejected.png)

## Chạy thử

```sh
ORVEX_DEV=1 DATABASE_URL=... ./orvex engine            # terminal 1
go run ./examples/agent-worker -tenant demo           # terminal 2
```

Deploy [examples/agent-invoice.yaml](../examples/agent-invoice.yaml), rồi start vài instance với biến `invoice`. Hóa đơn từ 20 triệu trở xuống được ghi sổ ngay. Hóa đơn lớn hơn chờ nhóm `accounting` duyệt ở mục **Agent approvals** trong Inbox. Duyệt thì workflow kết thúc ở `Done`. Từ chối thì agent không ghi sổ, `booked` là `false`, và workflow chuyển sang bước người `Review`.

## Khai báo luật

Thêm `actions` vào một bước `job`:

```yaml
Extract:
  type: job
  worker: invoice-agent
  actions:
    - {tool: "delete_*", decision: deny}
    - tool: post_journal_entry
      args: {amount: int}
      when: "args.amount > 20000000"
      decision: approve
      candidateGroups: [accounting]
    - {tool: post_journal_entry, args: {amount: int}, decision: allow}
```

- `tool` là tên tool, hoặc tiền tố kết thúc bằng `*`.
- `args` khai báo kiểu của các tham số mà luật dùng: `string`, `int`, `bool`, `array`, `object`.
- `when` là điều kiện CEL. Nó đọc được biến của instance và `args`. Không có `when` thì luật luôn khớp.
- `decision` là `allow`, `deny` hoặc `approve`. Chỉ `approve` nhận `candidateGroups` và `candidateUsers`, và phải có ít nhất một trong hai.
- Luật được xét theo thứ tự. Luật khớp đầu tiên quyết định.

Trong BPMN, đặt cùng mảng đó dưới dạng JSON vào zeebe property `orvex.actions` của service task, với `when` là chuỗi. Modeler chưa có ô nhập riêng cho thuộc tính này.

Khi deploy, Verify kiểm tra luật: tool hợp lệ, kiểu tham số hợp lệ, điều kiện biên dịch được và trả về bool, luật `approve` có người duyệt. Workflow không được có biến tên `args`.

## Mặc định là từ chối

Cổng đóng khi không chắc chắn. Các trường hợp sau đều bị từ chối:

- bước không khai báo `actions`,
- không luật nào khớp,
- thiếu tham số mà luật khai báo, hoặc tham số sai kiểu (số thập phân không phải `int`),
- điều kiện lỗi khi chạy,
- `worker.Gate` được gọi ngoài handler của `worker.Run`.

Quyết định từ chối ghi rõ luật nào và lý do, ví dụ `rule 0 (delete_*)` hoặc `no rule matches send_email`.

## Gọi từ worker Go

```go
if _, err := worker.Gate(ctx, "post_journal_entry", map[string]any{"amount": amount}); err != nil {
	if errors.Is(err, worker.ErrDenied) {
		// Không làm hành động này. Báo lại cho workflow hoặc chọn cách khác.
	}
	return nil, err
}
post(ctx, amount)
```

- `Gate` chặn cho đến khi có quyết định. Khi chờ duyệt, nó hỏi lại engine mỗi 25 giây và dừng khi `ctx` kết thúc.
- Trả `nil` khi kết quả là `allowed` hoặc `approved`. Trả `ErrDenied` khi là `denied` hoặc `rejected`. `Decision` cho biết luật, người duyệt và ghi chú.
- Khóa của quyết định được tính từ tên tool và tham số. Job được thử lại mà hỏi đúng hành động đó thì nhận lại quyết định cũ, không bắt duyệt lần hai.
- Nếu `ctx` chứa một span từ `worker.Start`, quyết định hiện dưới span đó trong tab Agent, với loại **Gate**.

## Giao thức

gRPC:

- `RequestAction(JobKey, key, tool, args, activity)` trả về `ActionResult` với `status` là `allowed`, `denied` hoặc `pending`.
- `WaitAction(JobKey, key, wait_seconds)` chờ tối đa 30 giây, trả về trạng thái hiện tại: vẫn `pending`, hoặc `approved`, `rejected`.

HTTP, dưới `/api/v1/tenants/{tenant}`:

| Lệnh | Quyền | Việc |
|---|---|---|
| `POST /instances/{id}/actions` | worker | `{Step, Revision, Lease, Key, Tool, Args, Activity}` |
| `POST /instances/{id}/actions/wait` | worker | `{Step, Revision, Lease, Key, WaitSeconds}` |
| `GET /actions` | approver | Hành động đang chờ mà người gọi được duyệt |
| `POST /instances/{id}/actions/{step}/{key}` | approver | `{Approve: true/false, Reason}` |
| `GET /instances/{id}/actions` | operator | Mọi hành động của instance |

Quy tắc:

- Worker chỉ hỏi được khi còn giữ lease của job. Lease cũ trả `ABORTED` hoặc 409.
- Cùng `key` mà khác tool hoặc tham số thì trả lỗi xung đột.
- Chỉ người trong `candidateGroups` hoặc `candidateUsers`, hoặc supervisor, mới duyệt được. Phải ghi lý do, tối đa 4 KiB. Quyết định đã có thì không đổi được.
- Tham số tối đa 16 KiB.

## Kiểm tra luật bằng Verify

Luật quyết định agent được làm gì, nên đổi luật cũng phải được kiểm tra như đổi code. Verify có thêm **action case**: một lời gọi tool (bước, tool, tham số, biến của instance) và quyết định mà luật đưa ra.

```json
{
  "ActionCases": [
    {"ID": "small", "Step": "Extract", "Tool": "post_journal_entry", "Args": {"amount": 5000000}, "expect": "allow"},
    {"ID": "big",   "Step": "Extract", "Tool": "post_journal_entry", "Args": {"amount": 30000000}, "expect": "approve"},
    {"ID": "wipe",  "Step": "Extract", "Tool": "delete_invoice", "expect": "deny"}
  ]
}
```

Verify tính quyết định theo luật **Before** và luật **After**, rồi báo:

- case sai `expect` là một **violation** (chặn duyệt run),
- case đổi quyết định so với Before được tính vào **Changed**, kèm hướng: `tighter` (nay chặt hơn), `looser` (nay lỏng hơn: trước bị chặn hay phải duyệt, nay đi thẳng) hoặc `reassigned` (đổi nhóm duyệt). Số `looser` hiện riêng và tô đỏ ở trang Verify,
- `FailOnActionChange: true` biến mọi thay đổi thành violation,
- bước chỉ có ở một phía được báo `absent` ở phía kia.

Suite có thể chỉ gồm action case, không cần case chạy workflow.

### Chạy lại những gì agent đã làm thật

`GET /api/v1/tenants/{tenant}/replay/actions?process=Invoice` (quyền operator, thêm `version`, `since` RFC 3339, `limit` tới 2000) dựng sẵn một suite từ các hành động agent đã hỏi cổng. Mỗi case mang tham số và biến lúc đó, cùng quyết định production đã đưa ra (`was`). Các lời gọi giống hệt nhau gộp thành một case có `count`. Đặt luật đang chạy ở Before, luật mới ở After rồi chạy Verify, báo cáo cho biết ví dụ như: *"đổi ngưỡng từ 20 triệu xuống 10 triệu thì 132 lần ghi sổ đã chạy sẽ phải chờ duyệt, 3 lần bị chặn nay lọt qua"*. Trong trang Verify, nhập tên process cạnh ô **Suite JSON** và bấm **Replay agent actions**.

[Ảnh báo cáo](screenshots/verify-agent-actions.png)

Replay chỉ dùng được cho các hành động ghi sau khi có tính năng này (engine bắt đầu lưu biến của instance cùng mỗi hành động). Hành động cũ hơn được liệt kê trong `Skipped`. Giống `Fixture`, kết quả lộ tham số và biến thật nên chỉ operator gọi được; các biến này vốn đã nằm trong lịch sử instance.

### Cổng release

Với `ORVEX_REQUIRE_VERIFY=1`, khi luật của bản đưa lên production khác luật production đang chạy (hoặc đây là bản đầu tiên và có luật), run Verify được duyệt phải có ít nhất một action case. Một run chỉ chạy workflow sẽ không đủ. Như mọi run, nó phải do người khác duyệt và không có violation.

## Chờ duyệt mà không giữ worker

Mặc định, khi `Gate` đang chờ người duyệt, SDK **trả lại slot concurrency** của worker, nên các job đang chờ không chiếm chỗ của job khác.

Với việc chờ lâu (hàng giờ, hàng ngày), dùng `park`:

```go
d, err := worker.Gate(ctx, "transfer_money", args, worker.Park())
if errors.Is(err, worker.ErrParked) { return nil, err } // handler dừng, job được nhả
```

```python
ow.gate("transfer_money", args, park=True)  # ném Parked, SDK tự thoát handler
```

- Worker gọi `ParkJob`: lease kết thúc, job chuyển sang trạng thái `retry` với `Parked=<key>`, **không tính là lỗi** và không tốn lần thử.
- Khi người duyệt quyết định, `DecideAction` mở job lại; `Tick` quét bù nếu lỡ. Hạn chờ tối đa 30 ngày.
- Job được chạy lại từ đầu handler; `Gate` với cùng tool và args trả ngay quyết định đã lưu. Vì vậy agent phải chạy lại được đến điểm đó.
- Ngân sách tính theo từng lần chạy, nên lần chạy lại có ngân sách mới.
- Nếu quyết định đến đúng lúc đang park, engine trả ABORTED và SDK quay về chờ bình thường.

## Giới hạn

- Trong lúc chờ duyệt, job vẫn giữ lease và một slot của worker. SDK vẫn gửi heartbeat. Nếu thời gian duyệt có thể kéo dài nhiều giờ, hãy tách hành động ra một bước `human` riêng của workflow.
- Tham số của hành động luôn được lưu và hiện cho người duyệt, kể cả khi tắt `ORVEX_CAPTURE_AGENT_CONTENT`. Đừng đưa bí mật vào tham số.
- Cổng chỉ có hiệu lực khi agent gọi nó. Orvex không chặn được một tool mà agent gọi thẳng mà không qua `Gate`. Hãy để credential của tool có tác dụng phụ nằm ở nơi chỉ code đã qua `Gate` dùng được.
- Inbox hỏi lại danh sách theo chu kỳ làm mới, không nhận thông báo đẩy.
