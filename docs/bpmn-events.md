# Lịch chạy, signal, escalation, terminate và compensation

Các event BPMN này chạy giống nhau trong Engine và Verify, có Replay, và chỉnh được trong Modeler. Mẫu dùng gần hết: [trip.yaml](../examples/trip.yaml) đặt chuyến đi mỗi sáng ngày làm việc và hủy những gì đã đặt khi một bước hỏng.

```sh
./orvex verify examples/trip.yaml examples/trip.yaml examples/trip-suite.json -summary
```

![Quy trình đặt chuyến đi trong Modeler](screenshots/bpmn-events.png)

## Timer theo ngày giờ và theo biểu thức

```yaml
Remind: { type: timer, after: "= duration(wait)", next: Ask }
Close: { type: timer, until: "2026-12-31T17:00:00+07:00", next: Report }
Approve:
  type: human
  timeout: { until: "= dueDate", next: Escalate }
  next: Done
```

- Bước `timer` và `timeout` nhận đúng một trong ba: `seconds`, `after` (thời lượng ISO 8601 hoặc biểu thức FEEL) và `until` (ngày giờ hoặc biểu thức FEEL). BPMN dùng `timeDuration`, `timeDate` và `timeCycle`.
- Biểu thức được tính một lần, khi quy trình tới bước đó. Biến đổi sau đó không dời giờ.
- Ngày đã qua thì timer nổ ngay. Biểu thức cho ra `null` hoặc chuỗi không phải ngày thì lệnh vừa gọi bị từ chối kèm lý do.
- Ngày giờ không ghi múi giờ được hiểu theo `ORVEX_TIMEZONE`, ví dụ `Asia/Ho_Chi_Minh`. Mặc định là UTC. Mọi replica phải đặt giống nhau.

## Tự khởi động theo lịch

```yaml
Start: { type: start, schedule: "0 8 * * 1-5", next: Hotel }
```

BPMN dùng start event với `timerEventDefinition`. `schedule` nhận:

| Dạng    | Ví dụ                                                        |
| ------- | ------------------------------------------------------------ |
| Cron    | `0 8 * * 1-5` (5 trường), `0 0 8 * * *` (6 trường, giây đầu) |
| Tên     | `@hourly`, `@daily`, `@weekly`, `@monthly`, `@yearly`        |
| Chu kỳ  | `R/P1D`, `R5/2026-01-01T08:00:00+07:00/PT1H`                 |
| Một lần | `2026-12-31T08:00:00+07:00`                                  |

- Lịch bắt đầu khi deploy. Mỗi quy trình có một lịch, theo bản đang phát hành ở **production**; chưa phát hành production thì theo bản mới nhất. Bản mới có lịch y hệt thì giữ nguyên lần chạy kế tiếp và số lần còn lại.
- Instance được khởi động không có biến ban đầu, với BusinessKey `<quy trình>@<giờ hẹn>`. Hai engine cùng chạy, hoặc engine khởi động lại, không tạo trùng.
- Engine dừng qua nhiều giờ hẹn thì khi chạy lại chỉ khởi động **một** instance bù, rồi tiếp tục theo lịch.
- `GET /schedules` (quyền operator) trả lần chạy kế tiếp, lần gần nhất và lỗi gần nhất. Deploy một bản không có lịch để tắt lịch.
- Vẫn khởi động bằng tay được như thường.

## Signal

Message tới đúng một instance theo khóa. Signal tới **mọi** instance đang chờ tên đó trong tenant.

```yaml
Tell:
  { type: send, signal: PRICE_CHANGED, inputs: { price: newPrice }, next: Done }
Listen:
  {
    type: message,
    signal: PRICE_CHANGED,
    results: { price: number },
    next: Update,
  }
Done: { type: end, signal: ALL_DONE }
```

- Bắt signal ở catch event, sau event-based gateway, ở boundary event và ở event subprocess (interrupting hoặc không). Boundary và event subprocess viết bằng BPMN.
- Signal chỉ mang theo những gì `inputs` nêu. Không có `inputs` thì gửi rỗng, để dữ liệu không lan sang quy trình khác ngoài ý muốn.
- Bên nhận chỉ giữ các trường khai báo trong `results`. Trường khác bị bỏ.
- Signal không lưu đệm: ai chờ sau thời điểm gửi thì không nhận.
- Signal được ghi cùng transaction với bước gửi, nên engine dừng giữa chừng không làm mất. Nó tới từng bên nhận trong transaction riêng.
- Biến sai kiểu: bên nhận vẫn chờ, và `GET /signals` (quyền operator) liệt kê signal bị từ chối cùng lý do.
- Gửi từ ngoài bằng `POST /signals` với quyền `publisher`, trả số bên nhận. Trong Go, gọi `engine.Broadcast`.

```sh
curl -X POST http://127.0.0.1:8788/api/v1/tenants/demo/signals \
  -H 'Content-Type: application/json' \
  -d '{"Name":"PRICE_CHANGED","Variables":{"price":12.5}}'
```

Trong Verify, mock theo tên signal như message. Signal do chính quy trình gửi không tự tới event của nó trong Verify: hãy đặt mock.

## Escalation

Báo lên cấp trên mà không phải lỗi: việc vẫn làm xong được. Viết bằng BPMN: throw event hoặc end event có `escalationEventDefinition`, bắt bằng boundary event trên subprocess hoặc start event của event subprocess.

- Boundary non-interrupting (`cancelActivity="false"`) chạy một nhánh bên cạnh, phần bên trong đi tiếp. Interrupting dừng phần bên trong.
- Event gần nhất bắt được sẽ nhận. Trong cùng scope, mã khớp chính xác được chọn trước event bắt mọi mã.
- Không ai bắt thì quy trình đi tiếp, không báo lỗi.
- Mã nằm ở `escalationCode`. Khai báo kiểu `escalationCode: string` trong Payload types để ghi lại mã.

## Terminate

```yaml
Stop: { type: end, terminate: true }
```

Dừng mọi việc còn chạy. Ở cấp quy trình, instance hoàn thành ngay. Trong subprocess, chỉ subprocess đó kết thúc và quy trình đi tiếp sau nó. Job đang chạy bị thu hồi lease; user task biến mất khỏi Inbox; quy trình con được gọi bị hủy.

## Compensation

Hoàn tác những bước đã xong, ví dụ hủy phòng khi không đặt được vé.

```yaml
Hotel: { type: job, worker: hotel, undo: CancelHotel, next: Flight }
Flight: { type: job, worker: flight, undo: CancelFlight, next: Check }
Undo: { type: compensate, next: Tell } # thêm of: Hotel để chỉ hoàn tác một bước
CancelHotel: { type: job, worker: cancel-hotel, inputs: { id: hotel } }
CancelFlight: { type: job, worker: cancel-flight }
```

BPMN dùng boundary event `compensateEventDefinition` nối bằng association tới một task có `isForCompensation="true"`, và throw hoặc end event `compensateEventDefinition` (có thể kèm `activityRef`).

- Các bước hoàn tác chạy lần lượt, bước xong **sau cùng** được hoàn tác **trước**. Xong hết thì quy trình đi tiếp từ chỗ yêu cầu.
- Chỉ hoàn tác bước đã hoàn thành. Bước chưa tới, bị ngắt hoặc ném lỗi thì không. Mỗi lần hoàn thành chỉ được hoàn tác một lần. Trong vòng lặp, mỗi vòng là một lần hoàn thành.
- Phạm vi là scope chứa event yêu cầu, gồm cả các subprocess bên trong. Trong event subprocess, phạm vi là scope mà nó thuộc về.
- Bước hoàn tác đọc biến **hiện tại**, không phải biến lúc bước gốc xong. Nó có thể là `job`, `human` hoặc `call`, có lease, số lần thử và Inbox như bước thường.
- Bước lặp (`forEach`) được hoàn tác một lần cho cả danh sách.
- Lỗi nghiệp vụ từ bước hoàn tác được bắt tại chỗ yêu cầu.

## Subprocess lặp theo danh sách

Đặt multi-instance trên `subProcess` để chạy cả nhóm bước cho từng phần tử, tuần tự hoặc cùng lúc. Cấu hình giống [lặp một bước](flow.md#lặp-theo-danh-sách-multi-instance).

- Mỗi phần tử chạy như một instance riêng của cùng phiên bản, có biến, lịch sử và Replay riêng. Trang instance có nút **↓** và **↑** để đi lại giữa chúng.
- Bên trong đọc được mọi biến có tại lúc bắt đầu. Biến phần tử và biến dùng để thu kết quả phải được khai báo trong quy trình.
- Biến ghi bên trong không quay về. Chỉ `outputCollection` được ghi, theo thứ tự phần tử.
- Boundary timer, message, signal và error áp cho cả nhóm. Một phần tử ném lỗi thì các phần tử còn lại bị hủy.
- Lồng nhau được.
- Trong Verify, mock theo worker hoặc ID bước bên trong như thường. `visits` cho từng phần tử một kết quả, theo thứ tự.

## Biểu thức và số thập phân

- FEEL có số thập phân, ngày giờ, thời lượng, danh sách, context, `if`, `for`, `some`, `every`, `between`, `in`, lọc danh sách và các hàm thông dụng cho chuỗi, số, danh sách và ngày.
- `inputs`, `outputs` và `assignee` nhận biểu thức FEEL bắt đầu bằng `=`, ví dụ `total: "= sum(lines.price) * 1.1"`.
- Kiểu `number` nhận số thập phân, kiểu `int` chỉ nhận số nguyên. FEEL tính chính xác, nên `0.1 + 0.2 = 0.3`.
- CEL vẫn là mặc định cho điều kiện trong YAML.

## Giới hạn

- Chưa hỗ trợ: start event bằng signal hoặc message; conditional và link event; compensation gắn vào subprocess.
- Escalation không vượt ra ngoài call activity hay một phần tử của subprocess lặp.
- Subprocess nhúng thu bước đã xong vào danh sách hoàn tác ngay khi bước xong, kể cả khi subprocess chưa kết thúc.
- Các nhánh song song trong một subprocess phải gộp lại trước khi kết thúc; nhánh loại trừ thì được kết thúc ở nhiều end event.
- Escalation, boundary signal và subprocess lặp không có cú pháp YAML; dùng BPMN.

## Nâng cấp

Engine tự tạo bảng `orvex_signals` và `orvex_schedules`. Sao lưu PostgreSQL và dừng replica cũ trước khi nâng cấp. Bản cũ không hiểu instance đang chờ signal hoặc đang hoàn tác.
