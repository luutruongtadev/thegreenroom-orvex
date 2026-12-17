# Orvex Verify v2: prompt sản phẩm

> Prompt này mô tả yêu cầu cho Verify v2. Mọi yêu cầu đều đo được: mỗi mục có tiêu chí chấp nhận kiểm tra được bằng test tự động.

## Bối cảnh

Orvex Verify (`internal/verify`, `orvex verify BEFORE AFTER SUITE.json [DMN...]`, `POST /api/v1/verify`) hiện chạy hai phiên bản workflow trên đồng hồ ảo với mock, rồi so sánh path, output, DMN và mapping. Các case luôn đi từ start event đến end event.

Verify v2 phải trả lời được 3 câu hỏi cho người duyệt thay đổi:

1. Bộ test đã bao phủ bao nhiêu phần trăm workflow, và còn sót nhánh nào.
2. Thay đổi giữa BEFORE và AFTER đã được test chạm tới chưa.
3. Từng case có đúng kỳ vọng nghiệp vụ không, kiểm bằng assert rõ ràng chứ không chỉ "có khác hay không".

Suite cũ (không có các trường mới) phải chạy y như trước.

## 1. Đo độ bao phủ (coverage)

### Đơn vị đo

Coverage tính trên **AFTER**, và tính riêng cho BEFORE khi có yêu cầu.

| Loại | Tổng số (mẫu số) | Được tính là đã cover khi |
|---|---|---|
| Node | mọi activity, event, gateway (kể cả trong subprocess) | ít nhất một case thực thi node đó |
| Flow | mọi sequence flow | ít nhất một case đi qua flow đó |
| Branch | mọi flow ra của exclusive, inclusive hoặc event gateway, kể cả flow default | ít nhất một case chọn flow đó |
| Event | mọi boundary event và mọi trigger của event subprocess | ít nhất một case kích hoạt nó (timer hết giờ, message đến) |
| Rule | mọi rule trong mọi decision table được gọi | ít nhất một case khớp rule đó |

Quy ước: node bị **bỏ qua** (skipped) là node nằm trên một nhánh không được chọn trong case. Node bỏ qua không tính là cover.

### Báo cáo

- Mỗi loại có `covered`, `total`, `percent` (làm tròn 1 chữ số thập phân).
- `uncovered`: danh sách id kèm tên hiển thị, loại phần tử, gateway hoặc điều kiện dẫn tới, và đường dẫn subprocess.
- `coveredBy`: với mỗi phần tử, danh sách id các case đã đi qua.
- Text summary, ví dụ:
  ```
  Branch 7/9 (77.8%) · Node 18/20 (90.0%) · Flow 21/24 (87.5%) · Event 1/2 · Rule 5/6
  Chưa cover:
    branch Gateway_Amount → Flow_Reject   (amount <= 0)
    event  Timer_Escalate on Approve      (PT48H)
    rule   tiers.dmn#Rule_4               (tier = "VIP")
  ```
- Cờ CLI `--min-branch N`, `--min-node N`, `--min-flow N`. Dưới ngưỡng thì exit code 3.
- Modeler: tô màu node và flow đã cover hoặc chưa cover trên canvas. Bấm vào phần tử để xem các case đã đi qua nó.

### Tiêu chí chấp nhận

- Workflow có một gateway 3 nhánh, suite có 2 case đi 2 nhánh: báo `Branch 2/3 (66.7%)` và liệt kê đúng nhánh còn lại.
- Case bắt đầu giữa flow (mục 2) chỉ góp coverage cho phần nó thực sự chạy.
- Phần tử trong subprocess được đếm và mang đường dẫn `Sub/Task`.

## 2. Bắt đầu từ một node bất kỳ và chia nhỏ case

Mặc định một case đi từ start event (full flow). Case có thể khai báo thêm điểm bắt đầu và điểm dừng:

```json
{
  "id": "manager-reject",
  "start": "Approve_Manager",
  "stop": "Notify",
  "variables": {"amount": 60000000},
  "mocks": {"Approve_Manager": {"output": {"approved": false}}}
}
```

- `start` (tuỳ chọn): id node để đặt token vào. Token đứng **trước** node đó, nên node đó sẽ được thực thi. Nếu `start` là start event, hoặc bỏ trống, thì case chạy full flow như hiện nay.
- `start` có thể là một mảng node, dùng khi bắt đầu bên trong vùng song song: mỗi nhánh của vùng song song cần một token. Nếu chỉ khai báo một nhánh, join coi các nhánh còn lại đã hoàn tất. Báo cáo ghi rõ cảnh báo này.
- `start` nằm trong subprocess: scope subprocess được mở, các boundary và event subprocess của scope đó (và của scope cha) đều có hiệu lực.
- `stop` (tuỳ chọn): case kết thúc thành công khi token tới node này (node này không được thực thi). Có thể là một mảng.
- Node phía trước `start` không bị tính là executed, cũng không bị tính là skipped. Trạng thái của chúng là `notReached`.
- Đồng hồ ảo bắt đầu tại `now` của case (mặc định là 0).

### Tiêu chí chấp nhận

- Hai case: một case `start = Approve_Manager` và một case full flow với biến tương đương. Phần path từ Approve_Manager trở đi phải giống nhau.
- `start` không tồn tại trong BEFORE hoặc AFTER: báo lỗi validate rõ ràng (exit 2), hoặc bỏ qua phiên bản đó nếu `"startOnly": "after"`.
- `stop` không bao giờ tới được: case thất bại, kèm thông báo "stop not reached".

## 3. Biến có giá trị mặc định, case ghi đè được

Suite khai báo kiểu dữ liệu và giá trị mặc định ở cùng một chỗ:

```json
"variables": {
  "amount":   {"type": "int",    "default": 10000000},
  "customer": {"type": "object", "default": {"id": "C001", "tier": "STANDARD"}},
  "paid":     {"type": "bool",   "default": false}
}
```

- Mỗi case nhận toàn bộ giá trị mặc định, rồi `case.variables` ghi đè lên. Với `object`, ghi đè **deep merge**: case chỉ đặt `customer.tier` thì `customer.id` vẫn giữ giá trị mặc định. Đặt giá trị `null` sẽ xoá biến.
- Suite cũ dùng `types` vẫn hợp lệ. Biến không có default mà case không cung cấp thì báo lỗi, liệt kê tên biến và node đọc biến đó.
- Mock dùng cùng quy tắc: `suite.mocks` là mặc định, `case.mocks` ghi đè theo từng node.
- Báo cáo in ra giá trị **thực sự dùng** của từng case: default, override, hoặc do mock sinh ra.

### Tiêu chí chấp nhận

- Default `amount = 10M`, case đặt `20M`: trace dùng 20M. Case không đặt: trace dùng 10M.
- Deep merge object đúng như mô tả ở trên.
- Default sai kiểu so với `type`: báo lỗi validate.

## 4. Assert cho từng case

Mỗi case có `assert`, là một mảng biểu thức CEL. Biểu thức được đánh giá sau khi case kết thúc, trên trace của AFTER. Muốn kiểm trên BEFORE thì đặt trong `assertBefore`.

```json
"assert": [
  "isNodeExecuted('Approve_Manager')",
  "isNodeSkipped('Auto_Approve')",
  "global.id == 'INV-001'",
  "tokenLiveTime('Approve_Manager') <= duration('PT48H')",
  "endedAt('End_Rejected')"
]
```

### Bộ hàm có sẵn

| Hàm | Ý nghĩa |
|---|---|
| `isNodeExecuted(node)` | node đã thực thi ít nhất một lần |
| `isNodeSkipped(node)` | node nằm trên nhánh không được chọn (khác `notReached`) |
| `isNodeNotReached(node)` | node nằm trước điểm `start`, hoặc sau `stop` |
| `nodeExecCount(node)` | số lần node được thực thi (dùng cho vòng lặp và event không ngắt) |
| `isFlowTaken(flow)` | sequence flow đã được đi qua |
| `pathContains([a, b, c])` | các node xuất hiện theo đúng thứ tự (không cần liền nhau) |
| `executedBefore(a, b)` | a hoàn tất trước khi b bắt đầu |
| `endedAt(endEvent)` | case kết thúc tại end event này |
| `isCompleted()` | instance kết thúc, không còn token nào |
| `isWaitingAt(node)` | khi dừng, còn token đang chờ ở node này |
| `global.<var>` | giá trị biến của instance khi case kết thúc, ví dụ `global.id == 'X'` |
| `varAt(node, var)` | giá trị biến ngay sau khi node hoàn tất |
| `input(node).<field>` / `output(node).<field>` | dữ liệu vào và ra của node (sau mapping) |
| `decisionResult(decision)` | output của decision table |
| `decisionRule(decision)` | id rule đã khớp |
| `tokenLiveTime(node)` | thời gian token nằm ở node, từ lúc vào đến lúc ra (theo đồng hồ ảo) |
| `elapsed(a, b)` | thời gian từ lúc vào node a đến lúc rời node b |
| `totalDuration()` | tổng thời gian từ start đến khi case kết thúc |
| `timerFired(boundary)` / `messageCorrelated(event)` | event đã kích hoạt |
| `duration('PT2H')` | hằng thời gian theo ISO 8601 |

### Kết quả

- Mỗi assert là pass hoặc fail. Assert fail in ra biểu thức, giá trị thực tế, và node hoặc biến liên quan.
- Có ít nhất một assert fail thì exit 1, kể cả khi BEFORE và AFTER giống nhau.
- Gọi hàm với id node không tồn tại: báo lỗi validate (exit 2), không coi là fail.

## 5. Tự sinh test case, ưu tiên phần thay đổi

Lệnh `orvex verify BEFORE AFTER SUITE.json --generate out.json` ghi các case đề xuất ra file. Không bao giờ tự gộp vào suite; người dùng duyệt rồi copy vào.

### Xác định phần thay đổi

So BEFORE với AFTER theo id. Các loại thay đổi:

- Node được thêm, xoá, hoặc đổi loại.
- Điều kiện trên flow bị đổi.
- Flow được nối lại (đổi nguồn hoặc đích).
- Mapping input/output bị đổi.
- Timer bị đổi.
- Rule DMN được thêm, sửa, hoặc xoá.
- Worker topic hoặc job type bị đổi.

### Thứ tự ưu tiên khi sinh case

1. Phần tử thay đổi mà chưa có case nào chạm tới.
2. Nhánh chưa cover nằm sát phần thay đổi (cùng gateway, hoặc ngay phía sau).
3. Giá trị biên quanh các ngưỡng trong điều kiện thay đổi: ví dụ `amount > 20M` sinh ra `20M`, `20M+1` (và `20M-1` nếu cần).
4. Các nhánh chưa cover còn lại.

### Cách sinh

- Ưu tiên case **ngắn**: `start` là gateway (hoặc node) gần nhất phía trước phần thay đổi, `stop` là node đầu tiên sau đó mà hai phiên bản đi giống nhau. Chỉ đặt những biến cần cho đoạn đó; các biến khác lấy default.
- Với mỗi phần thay đổi, sinh thêm **một case full flow** (bắt đầu từ start event) để kiểm tra end-to-end.
- Mỗi case sinh ra có `"generated": true`, kèm `"reason"`, ví dụ `"covers changed flow Flow_7 (amount > 50M → amount > 20M)"`, và assert gợi ý: `isNodeExecuted` cho node đích, `endedAt` nếu là full flow.
- Không tìm được giá trị biến (ví dụ điều kiện ngoài phần FEEL/CEL hỗ trợ): ghi vào `"unreachable"` kèm lý do, không bỏ qua im lặng.

### Tiêu chí chấp nhận

- Workflow với điều kiện gateway đổi từ `amount > 50M` thành `amount > 20M`: case đầu tiên sinh ra đi qua flow đó, với các giá trị 20M và 20M+1.
- Sau khi gộp các case sinh ra vào suite, coverage của phần thay đổi đạt 100%. Đây là chỉ số `changedCoverage` trong báo cáo.
- Không có thay đổi nào: chỉ sinh case cho các nhánh chưa cover.

## 6. Báo cáo và exit code

Báo cáo JSON (giữ nguyên các trường hiện có) thêm:

```json
{
  "coverage": {
    "node":   {"covered": 18, "total": 20, "percent": 90.0, "uncovered": [...]},
    "flow":   {...}, "branch": {...}, "event": {...}, "rule": {...},
    "changed": {"covered": 3, "total": 4, "percent": 75.0, "uncovered": [...]}
  },
  "cases": [{"id": "...", "start": "...", "stop": "...", "variablesUsed": {...},
             "asserts": [{"expr": "...", "pass": false, "actual": "..."}]}],
  "generated": 0
}
```

| Exit code | Ý nghĩa |
|---|---|
| 0 | không có vi phạm, mọi assert pass, đạt ngưỡng coverage |
| 1 | vi phạm policy, assert fail, hoặc có thay đổi khi bật `failOnChange` |
| 2 | đầu vào không hợp lệ (model, suite, id node sai) |
| 3 | dưới ngưỡng coverage |

## 7. Ngoài phạm vi của v2

- Sinh giá trị biến cho điều kiện phức tạp ngoài phần CEL/FEEL đang hỗ trợ.
- Coverage theo lịch sử production.
- Mutation testing.

## 8. Định nghĩa hoàn thành

- Mỗi tiêu chí chấp nhận ở các mục 1–5 có ít nhất một test Go trong `internal/verify`.
- Ví dụ trong `examples/verify/` được cập nhật để dùng đủ: default, `start`/`stop`, `assert`, và `--generate`.
- `docs/verify.md` mô tả định dạng suite mới. Suite cũ vẫn chạy và cho kết quả không đổi (có test hồi quy).
- Modeler hiển thị coverage trên canvas và danh sách assert pass/fail của từng case.
