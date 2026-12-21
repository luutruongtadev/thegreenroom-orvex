# Error, lặp theo danh sách và gọi quy trình con

Ba phần tử BPMN này chạy giống nhau trong Engine và Verify, có Replay, và chỉnh được trong Modeler. Mẫu dùng cả ba: [ai-invoice.yaml](../examples/ai-invoice.yaml) gọi [pay-supplier.yaml](../examples/pay-supplier.yaml).

```sh
./orvex verify examples/ai-invoice.yaml examples/ai-invoice.yaml examples/ai-invoice-suite.json -summary
```

![Quy trình được gọi ném lỗi, instance gọi rẽ sang bước sửa tài khoản](screenshots/error-boundary.png)

## Lỗi nghiệp vụ (BPMN error)

Lỗi nghiệp vụ là kết quả mà mô hình đã dự tính, ví dụ thẻ bị từ chối. Nó khác lỗi kỹ thuật: lỗi kỹ thuật được thử lại rồi mở incident, còn lỗi nghiệp vụ rời bước ngay theo error event và không thử lại.

```yaml
Charge:
  type: job
  worker: card
  catch:
    - {
        error: CARD_REFUSED,
        next: AskOtherCard,
        outputs: { reason: errorMessage },
      }
    - { next: CallSupport, outputs: { code: errorCode } } # không có error: bắt mọi mã
  next: Done
```

Trong BPMN: error boundary event trên task, call activity hoặc subprocess; error start event của event subprocess; error end event. Mã nằm ở `errorCode` của `<error>`. `outputs` đọc `errorCode`, `errorMessage` và các biến worker gửi kèm nếu khai báo kiểu trong `results` (BPMN: `orvex.results`). Camunda 7 `errorCodeVariable` và `errorMessageVariable` cũng được đọc.

Worker ném lỗi bằng:

| Nơi    | Cách                                                                                                         |
| ------ | ------------------------------------------------------------------------------------------------------------ |
| Go     | `return nil, &worker.Error{Code: "CARD_REFUSED", Message: "…"}`                                              |
| Python | `raise ow.BpmnError("CARD_REFUSED", "…", {"tries": 2})`                                                      |
| Spring | `throw new OrvexError("CARD_REFUSED", "…")`, transaction của handler được rollback                           |
| gRPC   | `ThrowError`                                                                                                 |
| HTTP   | `POST …/instances/{id}/error` với `{Step, Revision, Lease, ErrorCode, ErrorMessage, Output}`, quyền `worker` |

- Error event trong scope gần nhất bắt lỗi. Trong cùng scope, mã khớp chính xác được chọn trước event bắt mọi mã.
- Error event luôn ngắt: mọi việc còn chạy trong scope dừng, giống boundary interrupting.
- `type: end` với `error: CODE` ném lỗi từ end event. Lỗi không ai bắt trong quy trình thì đi tiếp lên [quy trình gọi nó](#gọi-quy-trình-con).
- Không ai bắt cả: job thành incident `uncaught error …`. Operator sửa rồi **Retry**. Với error end event, chỉ có thể hủy instance.

Trong Verify, đặt `error` (và `errorMessage`) trong mock. Hàm `errorCaught('EventId')` dùng được trong `assert`.

## Lặp theo danh sách (multi-instance)

`forEach` chạy một bước `job`, `human` hoặc `call` cho từng phần tử.

```yaml
Approve:
  type: human
  assignee: "= approver"
  form: { approved: bool }
  forEach:
    in: approvers # mảng; hoặc count: 3
    as: approver
    sequential: true # mặc định false: tất cả cùng lúc
    until: "!approved" # dừng sớm
    collect: { into: votes, from: approved }
  timeout: { seconds: 172800, next: Expired }
  next: AllAgree
```

Trong BPMN: `multiInstanceLoopCharacteristics` với `zeebe:loopCharacteristics` (`inputCollection`, `inputElement`, `outputCollection`, `outputElement`) và `completionCondition`. Camunda 7 dùng `camunda:collection`, `camunda:elementVariable` hoặc `loopCardinality`.

- Kết quả và form thuộc về **từng lần chạy**. Chỉ mảng `collect.into` được ghi vào quy trình, theo thứ tự phần tử. Lần chạy bị bỏ khi dừng sớm để lại `null`.
- `until` được xét sau mỗi lần chạy xong. Nó đọc biến của quy trình, phần tử, kết quả của lần vừa xong và `numberOfInstances`, `numberOfCompletedInstances`, `numberOfActiveInstances` (tên Camunda 7: `nrOfInstances`, `nrOfCompletedInstances`, `nrOfActiveInstances`).
- Boundary event áp cho **cả bước**, không phải từng lần chạy: một hạn chung, một lần ngắt. Lỗi nghiệp vụ từ một lần chạy dừng mọi lần còn lại.
- `inputs` đọc được phần tử và `loopCounter` (đếm từ 1; Camunda 7 đếm từ 0).
- Mỗi lần chạy là một job hay task riêng, `Step` có dạng `Approve#i0`. Lease và số lần thử tính riêng.
- Danh sách rỗng: bước được bỏ qua, mảng kết quả là `[]`.
- Tối đa 1.000 phần tử. Mỗi lần chuyển trạng thái ghi lại mọi lần chạy đang chờ, nên với danh sách dài hãy khai báo `inputs` để job không mang theo toàn bộ biến, hoặc dùng `sequential`.

Chưa hỗ trợ multi-instance trên subprocess. Đưa phần lặp vào một quy trình riêng rồi lặp call activity: mỗi phần tử có instance, biến và lịch sử riêng.

Trong Verify, `visits` của mock cho từng phần tử một kết quả. `nodeExecCount('Approve')` đếm số lần chạy.

## Gọi quy trình con

```yaml
Pay:
  type: call
  process: PaySupplier
  inputs: { supplier: "= supplier", amount: "= amount" }
  outputs: { receipt: "= receipt" }
  next: Paid
```

Trong BPMN: `callActivity` với `zeebe:calledElement processId="…"`, hoặc `calledElement` và `camunda:in`/`camunda:out` của Camunda 7.

- Bản được gọi là bản đang phát hành ở kênh **production**. Quy trình chưa phát hành production thì dùng bản mới nhất. Instance đang chạy giữ bản của nó.
- Không có `inputs`: quy trình con nhận những biến mà nó khai báo cùng tên, cùng kiểu. Có `inputs`: chỉ nhận đúng các biến đó. Biến của hai bên tách biệt.
- Chỉ những gì `outputs` hoặc `results` nêu mới quay về. `propagateAllChildVariables="true"` chép mọi biến hai bên cùng khai báo.
- Lỗi nghiệp vụ mà quy trình con không bắt đi lên `catch` của bước gọi. Khi đó instance con kết thúc với trạng thái `cancelled` và ghi rõ mã lỗi.
- Hủy instance gọi, hết hạn hoặc bị ngắt thì instance con bị hủy theo. Hủy riêng instance con thì bước gọi thành incident. **Retry** gọi lại từ đầu.
- Quy trình con chưa deploy, hoặc biến sai kiểu: bước gọi thành incident với lý do. Sửa rồi **Retry**.
- Trang instance có nút **↓** tới instance con và **↑** tới instance gọi.
- ID của instance con cố định trước khi nó tồn tại. Engine dừng đột ngột giữa chừng thì `Tick` làm nốt mà không gọi hai lần.
- Gọi lồng nhau tối đa 16 cấp.

Trong Verify, mock theo ID quy trình được gọi, như mock worker: `"PaySupplier": {"output": {"receipt": "R-1"}}`. Verify không chạy quy trình con; kiểm tra nó bằng suite riêng.

## Giới hạn

Chưa hỗ trợ escalation, signal, compensation, terminate end event và multi-instance trên subprocess. Call activity chỉ nhận ID cố định và `bindingType="latest"`.
