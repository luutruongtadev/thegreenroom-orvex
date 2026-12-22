# Smart Expression Editor · Phase 5.10

Modeler dùng chung `OrvexExpressionEditor` (CodeMirror 6) cho Condition, Input và Output Mapping, Assignee và Expression Playground. Editor thay cho textarea và datalist trước đây. Mọi gợi ý được tính từ Orvex IR và Go Expression Engine, không gọi model AI.

![Gợi ý biến theo vị trí trong workflow](screenshots/expression.png)

## Thử nhanh

1. Mở [Modeler](http://localhost:8788/modeler), chọn **Mapping sample → Visual**.
2. Chọn task Risk, nhấn **+** cạnh Inputs, gõ `= ` hoặc nhấn `Ctrl + Space`. Gõ `customer.` để xem thuộc tính của object. `level` hiện mờ vì Loyalty chạy ở nhánh song song khác.
3. Nhấn **Simulate**, chọn task Review rồi mở tab **Condition** bên dưới. Nhập `score > 50 && customer.level == "Gold"`. Sau khoảng 300 ms, kết quả hiện ra cùng giá trị và nguồn của từng biến.
4. Với Order sample, chọn flow ra khỏi gateway Review. Tích **Default flow** thì ô Condition bị khóa, vì điều kiện của default flow bị bỏ qua khi Apply.

![Đánh giá trực tiếp trong Expression Playground](screenshots/expression-eval.png)

## Gợi ý

- **Biến**: tên, kiểu và nguồn (Process, tên task hoặc Process Input). Biến dùng được tại bước hiện tại xếp trước.
- **Thuộc tính object**: sau dấu chấm, editor liệt kê trường đã khai báo, trường được task trước ghi và trường có trong Input variables.
- **Toán tử theo kiểu**: gõ khoảng trắng sau một biến. `int` có `> >= < <= == !=`. `string` có `== !=`, `startsWith`, `endsWith`, `contains` và `in`. `bool` có `== != && ||`. `array` có `size` và `exists`. `number` giống `int`. FEEL gợi ý `> >= < <= = !=` cho `int`, `number` và `= !=` cho `string` và `bool`. Có thể nối điều kiện FEEL bằng `and`, `or` và ngoặc đơn.
- **Output source** gợi ý Result types hoặc Form fields của chính task. **Output target** gợi ý biến process đã khai báo. **Assignee** chỉ gợi ý khi bắt đầu bằng `=` và yêu cầu kiểu `string`.

## Phạm vi theo vị trí

`POST /modeler/scope` nhận draft, Types và Step, rồi trả trạng thái của từng biến tại bước đó. Condition dùng gateway nguồn của flow. Mapping và Assignee dùng chính task.

| Trạng thái | Ý nghĩa | Trong editor |
|---|---|---|
| available | Khai báo cho process hoặc được ghi trên mọi đường tới bước | Dùng được |
| partial | Chỉ được ghi trên một số nhánh exclusive | Gạch vàng, `⚠ some paths` |
| later | Chỉ bước hiện tại hoặc bước sau mới ghi | Gạch đỏ, `✕ not run yet` |
| elsewhere | Chỉ nhánh không đi tới bước này ghi, ví dụ nhánh song song anh em | Gạch đỏ, `✕ other branch` |

Biến chưa khai báo bị gạch đỏ. Trường con chưa khai báo của một object chỉ bị cảnh báo vàng, vì CEL vẫn đọc được nhưng không kiểm tra kiểu. Biến chỉ có trong Input variables cũng bị cảnh báo, vì Deploy và Validate cần khai báo.

Parallel join đảm bảo đã có kết quả của mọi nhánh. Exclusive merge chỉ giữ biến được ghi ở mọi nhánh. Cách tính dùng quy tắc ghi output giống Verify và Engine: có `outputs` thì ghi đích, không có thì ghi các result cùng tên. Phân tích cần đồ thị không chu trình. Khi không tính được, editor chỉ dùng các khai báo và ghi rõ lý do.

## Đánh giá trực tiếp

`POST /modeler/evaluate` trả `{"Result": true}` hoặc `{"Stage": "compile" | "input" | "evaluate", "Error": "..."}` với HTTP 200, để editor phân biệt lỗi cú pháp với thiếu dữ liệu mẫu. Lỗi biên dịch CEL được gạch đúng vị trí. Endpoint cũ `/modeler/expression` vẫn giữ để tương thích.

Giá trị lấy từ Input variables. Với biến do task trước ghi, nếu Input variables không có giá trị thì editor dùng biến cuối của ca Simulate đang chọn và ghi `Simulated · <task>`. Biến cuối có thể đã bị bước sau ghi đè, nên hãy coi đây là giá trị tham khảo. Chạy Verify để kiểm tra từng ca.

Phạm vi được tính theo sơ đồ hiện tại. Gợi ý tự cập nhật sau 300 ms khi sơ đồ thay đổi (Apply task khác, nối flow, undo hoặc redo) và khi sửa **Variable types**. Thay đổi chưa Apply của chính task đang mở chưa được tính.
