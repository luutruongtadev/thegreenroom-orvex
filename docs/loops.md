# Vòng lặp và luồng đi lùi

Một bước bất kỳ, trừ start event, có thể nhận nhiều luồng vào. Bước nào tới trước thì kích hoạt bước đó, giống exclusive merge của BPMN. Vì vậy có thể vẽ một mũi tên từ bước sau quay về bước trước, ví dụ review không đạt thì quay về sửa code, mà không cần thêm gateway gộp. End event cũng có thể nhận nhiều luồng vào.

Biến của instance dùng chung cho mọi bước: một bước đọc được dữ liệu do bất kỳ bước nào trước đó ghi, kể cả từ lần ghé trước trong vòng lặp. Lần ghé sau ghi đè giá trị cũ.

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

## Mỗi lần ghé là một lần chạy mới

- Path, lịch sử và Diagram ghi lại mọi lần ghé.
- `IdempotencyKey` của job ở lần ghé đầu giữ dạng `tenant/instance/step`. Từ lần thứ hai thêm số lần ghé: `tenant/instance/step/2`. Worker dùng khóa này để tác động thật (trừ tiền, gửi mail) chạy lại ở vòng sau nhưng không chạy hai lần trong cùng một lần ghé.
- Khóa action của agent cũng tách theo lần ghé: `call-1` ở lần ghé thứ hai được lưu thành `call-1@2`. Một quyết định duyệt ở vòng trước không tự áp cho vòng sau.

## Giới hạn hiện tại

- Flow có vòng lặp chạy một token: chỉ gồm start, end, task, userTask, serviceTask, businessRuleTask, exclusive gateway, timer và message catch event. Parallel, inclusive, event-based gateway, subprocess và boundary event trong flow có vòng lặp bị từ chối khi deploy, với lỗi nêu tên bước. Flow không có vòng lặp vẫn dùng được mọi phần tử như trước.
- Trong flow không có vòng lặp, các nhánh của parallel gateway chỉ gặp nhau qua một parallel join; hai nhánh trỏ thẳng vào cùng một task bị từ chối khi deploy.
- Vòng lặp phải đi qua ít nhất một bước chờ (task, timer, message). Một vòng chỉ gồm gateway và businessRuleTask sẽ dừng sau 10.000 bước với lỗi `without waiting`, và giao dịch không được ghi.
- Muốn giới hạn số vòng, đếm bằng biến và rẽ nhánh theo nó, ví dụ `= rounds < 3`.
- [Verify](verify.md#rework-loops) mô phỏng cùng tập con này, giới hạn 1.000 lần ghé mỗi ca.
