# Orvex

Bộ công cụ BPMN mã nguồn mở cho developer. Giai đoạn 1 có Studio chạy cục bộ và CLI Go để kiểm tra cấu trúc, xem trước thứ tự các bước trước khi tích hợp worker.

## Chạy từ thư mục gốc

Dùng Go 1.24.6 và Node.js 22+ với npm. CLI chỉ cần Go.

```sh
go build -o orvex ./cmd/orvex
./orvex validate examples/payment.bpmn
./orvex simulate examples/payment.bpmn
go test ./...
npm ci
./orvex studio
```

Mở http://127.0.0.1:8787. Sơ đồ Invoice mẫu có 4 bước. Nhấp đúp để đổi tên bước, kéo thả để chỉnh sơ đồ, dùng **Export BPMN** để tải file rồi **Open BPMN** để mở lại. Studio dùng bpmn-js và cần dữ liệu bố cục BPMN DI để hiển thị. Giữ file gốc và kiểm tra diff nếu có extension riêng. Chỉnh sửa nằm trong bộ nhớ tab cho đến khi xuất file.

Gin phục vụ giao diện và API trên loopback. Mỗi lần chỉnh sửa, trình duyệt gửi XML tới API cục bộ. Để kiểm tra bằng HTTP (giới hạn 4 MiB):

```sh
curl -H 'Content-Type: application/xml' --data-binary @examples/payment.bpmn http://127.0.0.1:8787/api/v1/preview
```

HTTP 200 trả Process và Steps với ID, Kind, Name, Worker, Retries, Next. HTTP 400 trả trường error. CLI trả mã khác 0 khi gặp lỗi.

## Phạm vi 0.1

- Studio chỉnh sửa được nhiều dạng sơ đồ hơn bộ mô phỏng. CLI đọc cả file thiếu DI.
- Preview hỗ trợ một process không chu trình, một start thường, end thường, task, serviceTask, userTask, parallelGateway và sequenceFlow. Tách/nhập nhánh dùng gateway tường minh. Mỗi bước được coi là thành công tức thì. Thứ tự giữa các nhánh độc lập chỉ là một cách sắp xếp hợp lệ.
- Đọc metadata zeebe:taskDefinition (type, retries) và topic của external service task Camunda 7 / Flowable. Các thuộc tính khác có thể bị bỏ qua. Kiểm tra dùng sourceRef/targetRef làm chuẩn, không xác thực toàn bộ XSD hoặc khả năng chạy trên engine khác.
- Preview từ chối các phần tử điều kiện, vòng lặp, timer, message, subprocess và extension con chưa hỗ trợ. Dừng ở lỗi đầu tiên. CLI và API chỉ phân tích XML, chưa có instance lưu bền, kết nối worker hoặc gọi dịch vụ ngoài.

## Tài liệu dự án

- [Lộ trình sản phẩm Orvex Verify, Engine và Embedded Platform](docs/roadmap.md)
- [Nghiên cứu Camunda, lựa chọn stack và hướng thiết kế](docs/architecture.md)
- [Kế hoạch benchmark chờ duyệt](docs/benchmark.md)
- [Khách hàng, giá thử và chiến lược](docs/business.md)

Mã Orvex theo [Apache-2.0](LICENSE). bpmn-js dùng [giấy phép riêng](LICENSE.bpmn-js), cần giữ watermark và thông báo giấy phép khi phân phối.
