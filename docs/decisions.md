# Decision table, DMN và subprocess · Phase 5.19–5.22

## Decision table · 5.19

Bước `decision` chọn kết quả theo bảng quy tắc, chạy ngay trong engine mà không cần worker:

```yaml
Tier:
  type: decision
  results: { tier: string, limit: int }
  rules:
    - { when: "vip", then: { tier: gold, limit: 50 } }
    - { when: "amount > 1000", then: { tier: silver, limit: 10 } }
    - { then: { tier: basic, limit: 1 } }
  next: Route
```

- Quy tắc đầu tiên có điều kiện đúng sẽ thắng (hit policy *first*). Quy tắc cuối phải bỏ `when` và đóng vai mặc định, các quy tắc khác đều cần `when`, nên luôn có một quy tắc khớp.
- Mỗi `then` phải gán đủ mọi trường trong `results`, đúng kiểu, chỉ dùng giá trị literal. Không có `inputs`: điều kiện đọc trực tiếp biến của process. `outputs` tùy chọn, mặc định ghi các kết quả cùng tên.
- BPMN dùng `businessRuleTask` với `zeebe:properties`: `orvex.results` khai báo kiểu, `orvex.rules` là JSON `[{"when": "...", "then": {...}}]`. Bảng nằm trong file DMN riêng thì xem phần [DMN](#dmn--521).
- Modeler: chọn Business Rule Task, khai báo Result types, rồi thêm Rules. Mỗi rule có ô Condition (Smart Expression Editor) và ô kết quả JSON.
- Verify và Engine dùng cùng chương trình đã biên dịch. Decisions ghi quy tắc đã thắng, ví dụ `Tier.rules[1]`. Quy tắc chưa có ca thử nào chạy hiện trong `Untested`.

## DMN · 5.21

Business Rule Task có thể gọi một bảng quyết định trong file `.dmn`, theo cách của Camunda 8:

```xml
<businessRuleTask id="Tier">
  <extensionElements>
    <zeebe:calledDecision decisionId="tier" resultVariable="offer"/>
  </extensionElements>
</businessRuleTask>
```

- File DMN đi cùng process: `Definition.Decisions` khi deploy, `Source.Decisions` khi Verify. Ở CLI, thêm file vào cuối lệnh: `orvex validate process.bpmn tiers.dmn`, hoặc `orvex verify before.bpmn after.bpmn suite.json tiers.dmn`. Trong Modeler, bấm **Open** và chọn file `.dmn`: file được thêm vào danh sách **Decisions** chứ không thay bản nháp. Mỗi version giữ bảng đã deploy cùng nó, nên Replay và version cũ không đổi khi file DMN thay đổi.
- Bảng được dịch sang cùng định dạng rule của bước `decision`. Verify và Engine chạy chung một chương trình, Decisions ghi rule thắng (`Tier.rules[0]`) và rule chưa được thử hiện trong `Untested`.
- Kết quả: bảng có một output thì giá trị được ghi thẳng vào `resultVariable`. Bảng có nhiều output thì ghi vào các trường của nó, ví dụ `offer.tier` và `offer.limit`. Biến chưa khai báo sẽ được tự khai báo theo `typeRef` của output.
- Hỗ trợ:
  - Hit policy `UNIQUE` (mặc định) và `FIRST`. Với UNIQUE, nếu hai rule cùng khớp thì báo lỗi. Bảng DMN không bắt buộc có rule mặc định: không rule nào khớp thì Start hoặc bước hoàn thành trước đó bị từ chối, và Verify báo lỗi ở ca thử đó.
  - Input là đường dẫn biến đã khai báo, ví dụ `amount` hoặc `customer.country`. Kiểu: string, integer (number, long) và boolean.
  - Ô input: `-`, literal (`"VN"`, `10`, `true`), so sánh (`< 10`, `>= 1000`, `!= "x"`), khoảng (`[1..10]`, `(1..10)`, `]1..10[`), danh sách (`"VN","SG"`) và `not(...)`. Literal phải đúng kiểu của biến.
  - Ô output: literal string, integer hoặc boolean.
- Chưa hỗ trợ: hit policy `COLLECT`, `ANY`, `PRIORITY` và `RULE ORDER`; DRG (`informationRequirement`); literal expression; hàm FEEL; kiểu số thực và ngày. Các trường hợp này bị Validate từ chối kèm lý do.

## Embedded subprocess · 5.20

BPMN `subProcess` được làm phẳng khi nạp:

- Start event bên trong nhận các luồng vào của subprocess, end event bên trong nối tới luồng ra. Cả hai trở thành task chuyển tiếp nên vẫn hiện trên Timeline.
- Subprocess phải có đúng một start và một end. Hỗ trợ lồng nhiều cấp.
- Native YAML không có bước subprocess. Xuất sang YAML chỉ được khi subprocess không có event; bước gọi DMN cũng chỉ sửa được ở BPMN.
- File chưa có bố cục (DI) được tự dàn trang, mỗi subprocess mở dạng thu gọn. Bấm biểu tượng ⊞ để xem và sửa bên trong.

## Event trên subprocess và event subprocess · 5.22

Mỗi subprocess, và cả process, là một **scope**. Event của scope gắn theo hai cách:

- **Boundary event trên subprocess**: `boundaryEvent attachedToRef="Review"` với timer (ISO 8601, ví dụ `PT1H`, hoặc `timeCycle`) hoặc message. Một subprocess có thể có nhiều boundary. Đường đi của event nằm ngoài subprocess.
- **Event subprocess**: `subProcess triggeredByEvent="true"` đặt trong process hoặc trong một subprocess, bắt đầu bằng start event có timer hoặc message.

Cả hai có thể interrupting (mặc định) hoặc non-interrupting (`cancelActivity="false"` hoặc `isInterrupting="false"`).

- Timer tính từ lúc vào scope. Message dùng khóa correlation đọc lúc vào scope. Khi scope kết thúc, các event của nó bị hủy. Hết việc thì instance hoàn tất, không phải chờ event.
- **Interrupting** hủy mọi việc đang chạy trong scope (task, job, join, event lồng bên trong), rồi đi theo đường của event.
  - Boundary event: đi tiếp ngoài subprocess.
  - Event subprocess cấp process: kết thúc process tại end của nó.
  - Event subprocess trong subprocess: hoàn tất subprocess đó, rồi đi tiếp theo luồng ra của subprocess. Trong lúc event subprocess chạy, boundary event của subprocess vẫn còn hiệu lực và có thể hủy cả event subprocess, như BPMN. Các event subprocess khác của cùng scope thì dừng.
  - Message interrupting ghi được payload theo Result types.
- **Non-interrupting** chạy một nhánh phụ bên cạnh, như timer non-interrupting trên task. Nhánh phụ phải tự kết thúc và không ghi biến. Message non-interrupting nổ lại với mỗi message cho tới khi scope kết thúc, như Camunda. Timer nổ một lần, hoặc theo `timeCycle`. Các lần nổ chạy song song, lần sau có hậu tố riêng như `Note#1` (xem [events.md](events.md#nhiều-boundary-trên-một-task--523)).
- Verify dùng đồng hồ ảo: một bước trong scope chưa xong khi event interrupting nổ thì bị cắt (không output, không đi tiếp), và event sớm nhất thắng. Boundary event của subprocess cắt được cả bước của event subprocess bên trong. Message nổ sau `seconds` của mock tính từ lúc vào scope; không có mock thì không bao giờ nổ. Hoàn thành đúng lúc event nổ vẫn tính là kịp. Verify hỗ trợ mock `RepeatAt` cho message non-interrupting và mô phỏng lần đầu của timer lặp. Xem giới hạn mô phỏng trong [events.md](events.md).
- Giới hạn:
  - Không gắn event vào event subprocess. Không có luồng nào đi vào event subprocess.
  - Conditional event chưa được hỗ trợ. Error: [flow.md](flow.md). Escalation và signal: [bpmn-events.md](bpmn-events.md).
