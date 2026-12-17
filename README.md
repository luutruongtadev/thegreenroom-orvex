# Orvex

Orvex kiểm tra cấu trúc workflow và mô phỏng thứ tự các bước từ BPMN, YAML hoặc JSON. CLI Go và API Gin dùng chung compiler. Studio chỉnh sửa BPMN trên máy cá nhân.

## Operations 5.2–5.5

[Dashboard](docs/screenshots/dashboard.png) · [Process overview](docs/screenshots/operations.png) · [Instance detail](docs/screenshots/instance.png) · [Inbox](docs/screenshots/inbox.png)

Chọn quy trình và phiên bản, nhấn vào node để lọc hồ sơ đang chờ, rồi mở hồ sơ để xem các bước đã đi qua và dữ liệu. Docker tự build giao diện. Khi build thủ công, chạy `npm ci --ignore-scripts` và `npm run build` trước `go build` để nhúng giao diện React vào binary.

## Tenant Management

[Hướng dẫn quản lý tenant và người dùng](docs/tenants.md) · Mở [Operations](http://localhost:8788/) để theo dõi token và [Inbox](http://localhost:8788/inbox) để duyệt hồ sơ. [Designer](http://localhost:8788/designer) và [quản lý tenant](http://localhost:8788/admin) có trang riêng. [Hướng dẫn xem sơ đồ](docs/operations.md#instance-monitor).

## Embedded Platform

[SDK, designer, inbox và cấu hình OIDC](docs/platform.md) · Engine yêu cầu ORVEX_ISSUER và ORVEX_AUDIENCE. Chỉ bật ORVEX_DEV=1 để thử cục bộ với toàn quyền.

## Orvex Engine

[Khắc phục lỗi PostgreSQL 28P01 mà vẫn giữ dữ liệu](docs/operations.md#postgresql-password-error-28p01)

[Operations Console, Docker Compose và khôi phục dữ liệu](docs/operations.md)

[Chạy Engine với PostgreSQL](docs/engine.md) · `./orvex engine` mở Gin API trên 127.0.0.1:8788. Cấu hình DATABASE_URL trước khi chạy. Chỉ dùng trong môi trường phát triển tin cậy.

## Orvex Verify

[Hướng dẫn Verify và CI](docs/verify.md) · [Kịch bản mẫu](examples/verify/suite.json)

```sh
go build -o orvex ./cmd/orvex
./orvex verify examples/verify/before.yaml examples/verify/after.yaml examples/verify/suite.json > report.json
```

Ví dụ cố ý trả mã 1. Bốn đơn đổi đường đi, hai đơn 25 và 50 triệu thiếu bước Manager. Dùng cùng file before.yaml cho cả hai phiên bản để thử trường hợp thành công.

## Chạy từ thư mục gốc

Dùng Go 1.24.6 và Node.js 24 với npm. CLI chỉ cần Go.

```sh
npm ci --ignore-scripts
npm run build
go build -o orvex ./cmd/orvex
./orvex validate examples/payment.bpmn
./orvex simulate examples/payment.bpmn
./orvex simulate examples/payment.orvex.yaml
./orvex simulate examples/payment.orvex.json
go test ./...
./orvex studio
```

Mở http://127.0.0.1:8787. Sơ đồ Invoice mẫu có 4 bước. Nhấp đúp để đổi tên bước, kéo thả để chỉnh sơ đồ, dùng **Export BPMN** để tải file rồi **Open BPMN** để mở lại. Studio dùng bpmn-js và cần dữ liệu bố cục BPMN DI để hiển thị. Giữ file gốc và kiểm tra diff nếu có extension riêng. Chỉnh sửa nằm trong bộ nhớ tab cho đến khi xuất file.

Gin phục vụ giao diện và API trên loopback. Mỗi lần chỉnh sửa, trình duyệt gửi XML tới API cục bộ. Để kiểm tra bằng HTTP (giới hạn 4 MiB):

```sh
curl -H 'Content-Type: application/xml' --data-binary @examples/payment.bpmn http://127.0.0.1:8787/api/v1/preview
```

HTTP 200 trả Process và Steps với ID, Kind, Name, Worker, Retries, Next. HTTP 400 trả trường error. CLI trả mã khác 0 khi gặp lỗi.

## Workflow native v1

So sánh [YAML](examples/payment.orvex.yaml) và [JSON](examples/payment.orvex.json) với [BPMN](examples/payment.bpmn). Cả ba cho cùng kết quả `Received → Check → Approve → Done`. Với HTTP, gửi nội dung file trực tiếp và chọn `application/yaml` hoặc `application/json`.

Gắn [JSON Schema v1](schemas/orvex-v1.schema.json) với file native trong editor để kiểm tra các trường. Dùng `orvex validate` để kiểm tra thêm liên kết, chu trình và phạm vi preview.

## Phạm vi preview

- Studio chỉnh sửa được nhiều dạng sơ đồ hơn bộ mô phỏng. CLI đọc cả file thiếu DI.
- Preview hỗ trợ một process không chu trình, một start thường, end thường, task, serviceTask, userTask, parallelGateway và sequenceFlow. Tách/nhập nhánh dùng gateway tường minh. Mỗi bước được coi là thành công tức thì. Thứ tự giữa các nhánh độc lập chỉ là một cách sắp xếp hợp lệ.
- Đọc metadata zeebe:taskDefinition (type, retries) và topic của external service task Camunda 7 / Flowable. Các thuộc tính khác có thể bị bỏ qua. Kiểm tra dùng sourceRef/targetRef làm chuẩn, không xác thực toàn bộ XSD hoặc khả năng chạy trên engine khác.
- Preview từ chối các phần tử điều kiện, vòng lặp, timer, message, subprocess và extension con chưa hỗ trợ. Dừng ở lỗi đầu tiên. Preview chưa có instance lưu bền, kết nối worker hoặc gọi dịch vụ ngoài.

## Tài liệu dự án

- [Lộ trình sản phẩm Orvex Verify, Engine và Embedded Platform](docs/roadmap.md)
- [Nghiên cứu Camunda, lựa chọn stack và hướng thiết kế](docs/architecture.md)
- [Kế hoạch benchmark chờ duyệt](docs/benchmark.md)
- [Khách hàng, giá thử và chiến lược](docs/business.md)

Mã Orvex theo [Apache-2.0](LICENSE). bpmn-js dùng [giấy phép riêng](LICENSE.bpmn-js), cần giữ watermark và thông báo giấy phép khi phân phối.
