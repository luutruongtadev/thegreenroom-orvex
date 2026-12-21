# Vòng lặp, luồng đi lùi và inclusive gateway

Một bước bất kỳ, trừ start event, có thể nhận nhiều luồng vào. Bước nào tới trước thì kích hoạt bước đó, giống exclusive merge của BPMN. Vì vậy có thể vẽ một mũi tên từ bước sau quay về bước trước, ví dụ review không đạt thì quay về sửa code, mà không cần thêm gateway gộp. End event cũng có thể nhận nhiều luồng vào.

Biến của instance dùng chung cho mọi bước: một bước đọc được dữ liệu do bất kỳ bước nào trước đó ghi, kể cả từ vòng trước. Vòng sau ghi đè giá trị cũ. Trong nhánh song song, quy tắc dữ liệu của nhánh vẫn áp dụng như trong [mapping](mapping.md).

```xml
<userTask id="Code"/>
<userTask id="Review"/>
<exclusiveGateway id="Ok"/>
<sequenceFlow id="a" sourceRef="Start" targetRef="Code"/>
<sequenceFlow id="b" sourceRef="Code" targetRef="Review"/>
<sequenceFlow id="c" sourceRef="Review" targetRef="Ok"/>
<sequenceFlow id="d" sourceRef="Ok" targetRef="Done"><conditionExpression>= approved</conditionExpression></sequenceFlow>
<sequenceFlow id="e" sourceRef="Ok" targetRef="Code"/>
```

YAML tương đương: `next` của một bước trỏ về bước trước, như `Fix: {type: human, next: Code}` trong [engine/loop_test.go](../engine/loop_test.go).

## Trong vòng lặp có gì

Thân vòng lặp có thể chứa mọi phần tử engine hỗ trợ:

- **Parallel gateway**: rẽ nhánh và gộp nhánh lại mỗi vòng. Mẫu `parallelRework` trong [engine/loop_test.go](../engine/loop_test.go) chạy Lint và Test song song rồi Review, không đạt thì quay về Code.
- **Event-based gateway**: mỗi vòng đua lại từ đầu, ví dụ chờ thanh toán, hết giờ thì nhắc rồi quay về chờ tiếp.
- **Subprocess, boundary event, event subprocess**: vào lại subprocess thì đăng ký lại các event của nó; timer boundary tính lại từ lúc vào.
- **Inclusive gateway** (xem bên dưới).

## Mỗi lần ghé là một lần chạy mới

- Path, lịch sử và Diagram ghi lại mọi lần ghé.
- `IdempotencyKey` của job ở lần ghé đầu giữ dạng `tenant/instance/step`. Từ lần thứ hai thêm số lần ghé: `tenant/instance/step/2`. Worker dùng khóa này để tác động thật (trừ tiền, gửi mail) chạy lại ở vòng sau nhưng không chạy hai lần trong cùng một vòng.
- Khóa action của agent cũng tách theo lần ghé: `call-1` ở lần ghé thứ hai được lưu thành `call-1@2`. Một quyết định duyệt ở vòng trước không tự áp cho vòng sau.

## Quy tắc khi deploy

Engine tìm các luồng đi lùi và kiểm tra cấu trúc của từng vòng lặp. Lỗi nêu tên bước và cách sửa.

- **Một lối vào.** Luồng đi lùi phải trở về bước mà mọi đường tới nó đều đi qua, tức là điểm bắt đầu của vòng. Hai mũi tên đi vào giữa cùng một vòng từ hai chỗ khác nhau bị từ chối (`another way in`).
- **Không quay về parallel hay inclusive gateway.** Gateway này khi có hai luồng vào sẽ chờ cả hai, nên vòng lặp sẽ không bao giờ bắt đầu. Quay về task hoặc exclusive gateway đứng trước nó.
- **Nằm gọn trong một nhánh song song.** Vòng lặp có thể nằm trong một nhánh, hoặc bao trọn cả khối rẽ nhánh và gộp nhánh. Mũi tên đi lùi từ trong một nhánh ra trước điểm rẽ nhánh bị từ chối; gộp các nhánh lại trước rồi mới quay về.
- **Không cắt ngang subprocess.** Luồng đi lùi nằm trong cùng một subprocess, hoặc quay về chính subprocess từ bên ngoài nó.
- Các nhánh của parallel gateway chỉ gặp nhau qua parallel join; hai nhánh trỏ thẳng vào cùng một task bị từ chối.

Lúc chạy, một lần chuyển trạng thái đi quá 10.000 bước mà không gặp bước chờ (task, timer, message) sẽ dừng với lỗi `without waiting`, và không ghi gì. Muốn giới hạn số vòng, đếm bằng biến và rẽ nhánh theo nó, ví dụ `= rounds < 3`.

## Inclusive gateway

Inclusive gateway rẽ vào mọi nhánh có điều kiện đúng. Nhánh mặc định (không điều kiện) chỉ chạy khi không nhánh nào đúng; không có nhánh mặc định mà không nhánh nào đúng thì báo lỗi. Inclusive gateway có nhiều luồng vào là điểm gộp: nó chờ mọi nhánh đã được chọn, cụ thể là đi tiếp khi mọi luồng vào đã tới, hoặc khi không còn token nào khác có thể tới nó nữa, giống Camunda.

```yaml
Pick:
  type: inclusive
  routes:
    - { when: "mail", next: Mail }
    - { when: "sms", next: Sms }
    - { next: Log }
Sent: { type: inclusive, next: Done }
```

Trong YAML, route cuối không có `when` là nhánh mặc định. Trong BPMN dùng `inclusiveGateway` với thuộc tính `default`. Các nhánh của inclusive gateway dùng chung biến của instance, không có bản sao riêng như nhánh song song.

## Verify

[Verify](verify.md#rework-loops) mô phỏng cùng các flow này: khi gặp luồng đi lùi, nó chạy lại thân vòng lặp với mock theo từng lần ghé (`Visits`). Mỗi ca có tối đa 1.000 lần ghé.
