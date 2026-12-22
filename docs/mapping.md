# Mapping, parallel gateway và form · Phase 5.7–5.9

## Thử trong Modeler

Mở [Modeler](http://localhost:8788/modeler), chọn **Mapping sample → Visual → Simulate**. Chọn bước Review trên sơ đồ. Trong Properties, mở **Simulated input** để xem risk bằng 92 và level bằng Gold. Trong Results, nhấn từng bước rồi mở **Task mapping and final variables**. Mẫu [ReviewOrder](../examples/review.yaml) dùng [dữ liệu giả lập](../examples/review-suite.json).

![Modeler với hai nhánh và bước Review](screenshots/mapping.png)

- Chọn nền sơ đồ để khai báo **Process variables**. Chọn task để sửa **Inputs**, **Result types** hoặc **Form fields**, **Outputs** và **Assignee**. Nhấn **Apply properties** trước khi đổi lựa chọn.
- Gõ tên biến vào Source hoặc nhấn Ctrl + Space để xem gợi ý theo vị trí của task. Xem [Smart Expression Editor](expression.md) để biết ý nghĩa từng trạng thái. **Input preview** dùng dữ liệu mẫu đang nhập. **Simulated input** phản ánh ca đã chạy, bao gồm output của các bước trước.
- **Validate** trong Modeler kiểm tra cấu trúc, khai báo, kiểu mapping và chính sách tenant. Các lệnh CLI validate và simulate cũ chỉ kiểm tra cấu trúc. Dùng Verify để kiểm tra dữ liệu thực tế của từng ca.

## Hợp đồng dữ liệu

Khai báo trong spec.variables hoặc Types bên ngoài khi deploy. Hai khai báo trùng tên phải cùng kiểu. Hỗ trợ string, bool, int 64-bit, number (số thập phân), object và array. Dùng customer kiểu object và customer.id kiểu string để kiểm tra từng trường. Các trường con khác được giữ nguyên. Array được chuyển cả mảng, chưa kiểm tra kiểu từng phần tử. Trình duyệt chỉ đảm bảo số nguyên an toàn của JavaScript.

Trong YAML và JSON, mỗi mục mapping viết theo thứ tự đích rồi nguồn.

```yaml
inputs: {customerId: "= customer.id"}
results: {tier: string}
outputs: {customer.level: tier}
```

1. Tại thời điểm kích hoạt, Orvex tạo input riêng của task. Worker nhận customerId trong Variables. Nếu bỏ inputs, task nhận toàn bộ biến trong phạm vi hiện tại. Với dữ liệu nhạy cảm, luôn khai báo inputs cụ thể.
2. Nguồn là đường dẫn có thể có dấu bằng ở đầu. Muốn tính toán, viết biểu thức FEEL bắt đầu bằng dấu bằng, ví dụ `= sum(lines.price)` hoặc `= lines[1].sku`. Xem [Biểu thức và số thập phân](bpmn-events.md#biểu-thức-và-số-thập-phân).
3. Khi có outputs, khai báo kiểu nguồn trong results hoặc form. Chỉ trường được map ghi về process. Trường khác trong kết quả worker bị loại. Thiếu nguồn, sai kiểu hoặc đích chồng lấn sẽ bị từ chối. Việc khai báo biến không đảm bảo ca chạy nào cũng có giá trị, nên cần Simulate trước khi deploy.
4. Nếu bỏ outputs, hành vi mặc định ghi các biến được khai báo cùng tên. Trong nhánh song song, mọi output khác rỗng phải có results, form hoặc mapping rõ ràng. Hai nhánh không được ghi cùng đường dẫn hoặc một cặp cha và con.
5. BPMN dùng zeebe:ioMapping, zeebe:input, zeebe:output và zeebe:assignmentDefinition. Schema lưu trong zeebe:properties với tên orvex.variables, orvex.results và orvex.form, giá trị JSON. File ngoài cần bổ sung schema tương ứng để Validate.

## Verify và CI

```sh
./orvex verify examples/review.yaml examples/review.yaml examples/review-suite.json
```

Trong suite, khóa mock cho Service Task là tên worker. User Task dùng ID bước. Đặt `"failOnMappingChange": true` ở cấp ngoài của suite để CI trả mã 1 khi input, output đã map hoặc biến cuối thay đổi. Nếu tắt, MappingChanges chỉ báo số ca khác. So sánh cùng ID bước giữa hai phiên bản. Ví dụ đổi customerId thành clientId trong inputs của Risk, giữ nguyên đường đi. Full report sẽ cho thấy khóa bị đổi ở Before.Inputs.Risk và After.Inputs.Risk. Mô phỏng dùng đồng hồ ảo. Hai worker chạy 4 và 3 giây khiến Join chờ đến giây thứ 4.

## Chạy thật và nâng cấp

Sao lưu PostgreSQL và dừng các replica cũ trước khi nâng cấp. Engine tự tạo orvex_waits và chuyển các bước đang chờ, gồm lease và deadline cũ. Không chạy lẫn hai phiên bản vì cách lưu lease thay đổi. Giữ nguyên mật khẩu và volume PostgreSQL. Nếu cần quay lại binary cũ sau khi đã ghi dữ liệu mới, khôi phục bản sao lưu tương ứng.

- **Deploy → Start** tạo hai job. Phải có worker thật hoặc gọi API để hoàn thành cả hai. Mock chỉ dùng khi mô phỏng. Với mẫu trên, claim risk và loyalty. Gửi Output tương ứng là `{"rating":92}` và `{"tier":"Gold"}`.
- Worker và Inbox phải gửi đúng Step, Revision của task cho complete, fail và heartbeat. Worker gửi thêm Lease. Các client cũ chỉ có thể bỏ Step khi instance có đúng một bước chờ. Dùng Revision của instance để cancel toàn bộ. Mỗi bước có lease và retry riêng. Các thay đổi trên cùng instance được tuần tự hóa bằng khóa hàng PostgreSQL.
- Fork và join phải có cặp, kể cả lồng nhau. Flow có thể có [vòng lặp và luồng đi lùi](loops.md), kể cả quanh một khối rẽ nhánh và gộp nhánh. Nhánh nhìn thấy dữ liệu tại fork và cập nhật của chính nó. Join chờ đủ nhánh rồi cho bước tiếp theo đọc kết quả chung. Waits chứa các bước có thể xử lý, Arrivals lưu số nhánh đã tới join. Step và Status ở cấp instance tóm tắt một bước, ưu tiên incident.
- Form hỗ trợ các trường bắt buộc string, int, number và bool. Assignee nhận subject cố định hoặc tham chiếu biến string như `= reviewer`. Nếu để trống, mọi approver của tenant đều có thể duyệt. Nếu đã gán, subject phải khớp khi liệt kê, xem và hoàn thành. Operator vẫn có thể giám sát instance. Môi trường ORVEX_DEV dùng subject dev. Khi dùng OIDC, thay reviewer trong dữ liệu mẫu bằng sub thật. Xem [Claim và chuyển người duyệt](tasks.md) để giao task cho nhóm ứng viên.
- Mở **Operations → Instance → Lineage** để lọc theo đường dẫn biến, so sánh giá trị trước và sau, xem task, thời điểm, actor và revision. Lineage tính từ snapshot đã lưu. Array hiển thị theo toàn mảng. Không đưa bí mật vào biến, lịch sử hoặc bản nháp.

![Lịch sử thay đổi biến sau khi duyệt](screenshots/lineage.png)
