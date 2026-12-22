# Message và boundary timer · Phase 5.12–5.13

Mục [Các mức tương thích](roadmap.md#các-mức-tương-thích) ưu tiên ghép message với instance và boundary timer sau parallel gateway. Cả hai chạy giống nhau trong Verify và Engine, có Replay và hiển thị trong Modeler.

![Boundary timer trên task Approve order](screenshots/events.png)

Mẫu [order-events.yaml](../examples/order-events.yaml) chờ thanh toán song song với bước duyệt. Nếu sau 24 giờ chưa duyệt, task bị ngắt và chuyển sang Manager decision.

```sh
./orvex verify examples/order-events.yaml examples/order-events.yaml examples/order-events-suite.json
```

Ca `late-approval` đi qua `Approve.timeout → Escalate` và kết thúc ở giây 87000. Message đến sau 3600 giây và ghi `paid = 120`.

## Message catch event · 5.12

```yaml
Payment:
  type: message
  message: payment-received
  correlation: "= orderId"
  results: { amount: int }
  outputs: { paid: amount }
  next: Join
```

- `correlation` là đường dẫn tới biến `string` hoặc `int` đã khai báo. Khi tới bước này, Engine lưu giá trị của biến làm khóa. Số nguyên được so theo dạng thập phân. Thiếu giá trị thì lệnh start hoặc complete trước đó bị từ chối.
- Payload phải khai báo trong `results`, ghi về process qua `outputs` như với task. Message không khai báo results thì chỉ nhận payload rỗng.
- BPMN dùng `intermediateCatchEvent` với `messageEventDefinition messageRef`. Phần tử `message` ở cấp definitions mang `name` và `zeebe:subscription correlationKey`, giống Camunda 8. Trong Modeler, chọn event để sửa **Message name**, **Correlation key** và **Payload types**.
- Verify cần mock theo tên message: `{"payment-received": {"seconds": 3600, "output": {"amount": 120}}}`. `seconds` là thời gian chờ tính từ lúc tới bước này. `seconds: 0` mô tả message đã đến trước và nằm trong bộ đệm.

Gửi message bằng quyền `publisher`:

```sh
curl -X POST http://127.0.0.1:8788/api/v1/tenants/demo/messages \
  -H 'Content-Type: application/json' \
  -d '{"Name":"payment-received","CorrelationKey":"O-7","Variables":{"amount":120}}'
```

HTTP 200 trả ID, BusinessKey, Revision và Status của instance, không kèm dữ liệu process. HTTP 404 nghĩa là không có instance nào đang chờ và message không có `TimeToLive`. Mỗi message chỉ ghép với một wait, ưu tiên instance cũ nhất. Host nhúng Go gọi `engine.Publish`, hoặc `engine.Correlate` nếu không muốn lưu đệm.

### Lưu đệm message · 5.15

Message có thể đến trước khi instance tới bước chờ, ví dụ khách thanh toán trước khi đơn được tạo xong. Thêm `TimeToLive` (giây, tối đa 30 ngày) để Orvex giữ message lại:

```sh
curl -X POST http://127.0.0.1:8788/api/v1/tenants/demo/messages \
  -H 'Content-Type: application/json' \
  -d '{"Name":"payment-received","CorrelationKey":"O-8","Variables":{"amount":120},"TimeToLive":3600,"MessageID":"pay-8"}'
```

- Nếu đã có wait khớp, message được ghép ngay và trả 200 như trên. Nếu chưa, trả **202** với `Buffered: true` và `Expires`.
- Khi một instance tới bước message có cùng tên và khóa, nó nhận message cũ nhất còn hạn trong cùng transaction tạo ra bước đó. Start hoặc complete trả về trạng thái sau khi đã nhận message. `Tick` kiểm tra lại mỗi giây cho trường hợp message và wait được ghi cùng lúc.
- `MessageID` chống gửi trùng: gửi lại khi message cùng ID còn trong bộ đệm trả **409**. Sau khi message được dùng hoặc hết hạn, ID được dùng lại.
- Payload chỉ được kiểm tra kiểu khi ghép. Payload sai kiểu bị gác lại kèm lỗi và không ghép lại nữa. Wait vẫn mở để chờ message đúng.
- `GET /messages` với quyền operator liệt kê tối đa 100 message còn hạn: tên, khóa, ID, lỗi và thời hạn, không kèm payload.
- Mỗi tenant giữ tối đa 10000 message còn hạn. Vượt giới hạn trả 429. `Tick` xóa message hết hạn.

## Event-based gateway · 5.16

Chờ nhiều sự kiện cùng lúc và đi theo sự kiện đến trước, ví dụ chờ thanh toán tối đa 1 giờ rồi hủy đơn:

```yaml
Wait: { type: event, next: [Paid, Expired] }
Paid:
  type: message
  message: payment-received
  correlation: "= orderId"
  results: { amount: int }
  outputs: { paid: amount }
  next: Merge
Expired: { type: timer, seconds: 3600, next: Cancel }
Cancel: { type: human, next: Merge }
Merge: { type: choice, next: Done }
```

- Mỗi nhánh sau gateway phải là bước `message` hoặc `timer`, và không có luồng nào khác đi vào bước đó. Cần ít nhất hai nhánh. BPMN dùng `eventBasedGateway` nối tới các `intermediateCatchEvent`.
- Engine tạo tất cả wait cùng lúc. Sự kiện đầu tiên xảy ra sẽ thắng, các wait còn lại bị xóa trong cùng transaction. Message đến sau khi timer đã thắng nhận 404, hoặc vào bộ đệm nếu có `TimeToLive`. Message đã nằm trong bộ đệm thắng ngay khi instance tới gateway.
- Verify chọn sự kiện sớm nhất: timer sau `seconds`, message sau `seconds` của mock. Message không có mock thì không bao giờ đến. Hai sự kiện cùng lúc thì nhánh khai báo trước thắng. Nhánh chưa được ca nào chạy hiện trong `Untested` giống route của `choice`.
- Timeline và Decisions ghi lại flow đã thắng, ví dụ `Wait.next[0]`. Các nhánh phải gộp lại bằng `choice` trước parallel join.

## Boundary timer · 5.13

```yaml
Approve:
  type: human
  form: { approved: bool }
  timeout: { seconds: 86400, next: Escalate }
  next: Approved
```

- `timeout` chỉ dùng cho `job` và `human`. Native YAML có tối đa một timer mỗi task; BPMN gắn được nhiều boundary, xem [Nhiều boundary trên một task](#nhiều-boundary-trên-một-task--523). Mặc định là interrupting. BPMN dùng `boundaryEvent attachedToRef` với `timerEventDefinition`. Thời lượng theo ISO 8601 như Camunda: `PT30S`, `PT15M`, `PT1H30M`, `P1D`, `P2W`. `timeDate` và biểu thức FEEL: xem [Timer theo ngày giờ](bpmn-events.md#timer-theo-ngày-giờ-và-theo-biểu-thức). Thời lượng cố định chưa nhận tháng và năm. Native đặt tên node là `<task>.timeout`.
- Khi hết hạn, task bị hủy và không ghi output. Lease của job bị thu hồi, nên worker gửi kết quả muộn nhận 409. Nhánh timer chỉ thấy các biến có trước khi task bắt đầu.
- Verify chọn nhánh timer khi thời gian mock **lớn hơn** timeout. Hoàn thành đúng bằng timeout vẫn tính là kịp.
- Engine lưu deadline tuyệt đối trong `orvex_waits.deadline`. `Tick` xử lý timer quá hạn, kể cả timer bị lỡ trong lúc dịch vụ dừng. Timeline ghi thao tác `timeout`.
- Nhánh bình thường và nhánh timer phải gộp lại bằng `choice` trước parallel join. Nếu nhánh timer đi thẳng vào join, Validate báo `unmatched join`.

### Timer non-interrupting · 5.17

Nhắc việc mà không hủy task:

```yaml
Approve:
  type: human
  form: { approved: bool }
  timeout: { seconds: 86400, next: Remind, interrupting: false }
  next: Approved
Remind:
  { type: job, worker: notify, inputs: { orderId: orderId }, next: Reminded }
Reminded: { type: end }
```

- Hết giờ, task vẫn chờ như cũ. Job giữ nguyên lease và revision, nên worker đang chạy không bị ảnh hưởng. Đồng thời, nhánh timer chạy bên cạnh. Muốn nhắc lặp lại, dùng `timeCycle` trong BPMN (xem bên dưới).
- Nhánh timer phải kết thúc bằng end event riêng và không được gộp vào nhánh chính, kể cả trong parallel branch. Các bước trên nhánh này chỉ đọc biến, không có `outputs`, `results` hay `form`. Nhờ vậy kết quả không phụ thuộc vào việc task hay nhánh timer xong trước. Validate báo lỗi nếu vi phạm.
- Instance chỉ hoàn thành khi cả nhánh chính và nhánh timer đều tới end event.
- BPMN dùng `cancelActivity="false"`. Trong Modeler, chọn boundary timer rồi bỏ chọn **Interrupting**.
- Verify chạy nhánh timer khi thời gian mock của task lớn hơn `seconds`. Nhánh timer thấy biến tại lúc task bắt đầu, còn task vẫn ghi output như bình thường.

### Nhiều boundary trên một task · 5.23

BPMN gắn được nhiều boundary event vào một `userTask` hoặc `serviceTask`, giống Camunda:

```xml
<boundaryEvent id="Late" attachedToRef="Approve"><timerEventDefinition><timeDuration>PT1H</timeDuration></timerEventDefinition></boundaryEvent>
<boundaryEvent id="Cancel" attachedToRef="Approve"><messageEventDefinition messageRef="Msg_cancel"/></boundaryEvent>
<boundaryEvent id="Remind" attachedToRef="Approve" cancelActivity="false"><timerEventDefinition><timeCycle>R3/PT1D</timeCycle></timerEventDefinition></boundaryEvent>
```

- **Message boundary**: interrupting hủy task và đi theo nhánh message, có thể ghi payload theo Result types. Non-interrupting thì mỗi message chạy nhánh phụ một lần nữa.
- **Timer lặp** `timeCycle`: `R3/PT1D` nổ ba lần, `R/PT1H` nổ cho tới khi task hoặc scope kết thúc. Mỗi lần nổ chạy nhánh phụ một lần. Timer lặp chỉ có nghĩa khi non-interrupting; timer interrupting nổ một lần. Timer catch event giữa luồng không lặp.
- Các nhánh phụ chạy song song được, kể cả trên cùng một bước. Lần đầu giữ tên bước, ví dụ `Nudge`; các lần sau có hậu tố riêng như `Nudge#1`. Inbox, worker và API dùng nguyên tên này trong `Step`. Operations gom chúng vào cùng node trên sơ đồ.
- Khi task hoàn thành hoặc bị hủy, mọi subscription của nó kết thúc. Các nhánh phụ đã bắt đầu vẫn chạy tiếp tới end event của chúng.
- Verify dùng đồng hồ ảo:
  - Event sớm nhất trước khi task xong sẽ thắng.
  - Nhánh phụ non-interrupting chỉ chạy nếu nổ trước khi task kết thúc hoặc bị cắt.
  - Với message non-interrupting, mock `{"Seconds":1,"RepeatAt":[3,12]}` gửi ở giây 1, 3 và 12 kể từ lúc mở subscription. Verify mô phỏng riêng từng lần gửi trên cùng luồng chính và nối các nhánh phụ vào Path. Kết quả không mô tả chính xác thứ tự xen kẽ, trường hợp nhánh trước kéo dài thời gian nhận message hoặc nhiều sự kiện trong cùng một giây. Timer lặp chỉ mô phỏng lần đầu.
  - Engine giữ subprocess mở khi event subprocess vẫn còn việc đang chờ, kể cả sau khi luồng chính bên trong đã kết thúc. Dùng test tích hợp PostgreSQL để kiểm tra các trường hợp chồng lấn. Trong Go, gọi `Engine.PublishMessage` để gửi message. `Engine.Publish` dành cho phát hành phiên bản.
- YAML có `timeout` cho một timer. Task có message boundary hoặc nhiều boundary chỉ sửa được ở BPMN.

Error boundary, error end event và error event subprocess: xem [Error, lặp và gọi quy trình con](flow.md). Signal, escalation, compensation và lịch chạy: xem [bpmn-events.md](bpmn-events.md). Chưa hỗ trợ: conditional event và receive task.

## Nâng cấp

Engine tự thêm cột `correlation` và `deadline` vào `orvex_waits` và bảng `orvex_messages` cho bộ đệm. Định nghĩa cũ không bị ảnh hưởng. Sao lưu PostgreSQL và dừng replica cũ trước khi nâng cấp, như hướng dẫn trong [mapping.md](mapping.md#chạy-thật-và-nâng-cấp).
