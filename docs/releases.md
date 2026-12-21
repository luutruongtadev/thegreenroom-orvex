# Từ kiểm thử đến phát hành · 5.15–5.17

Chạy `npm ci && npm run build && go build -o orvex ./cmd/orvex` rồi khởi động [engine](../README.md#orvex-engine). Khi mở PostgreSQL, engine tạo thêm bảng `orvex_releases` và index. Sao lưu trước khi nâng cấp. Ví dụ dưới đây dùng tenant demo.

## Verify Dashboard

Mở [/verify](http://localhost:8788/verify?tenant=demo), chọn hai định nghĩa và suite JSON rồi bấm **Compare versions**. [Ví dụ Order](screenshots/verify.png) có 6 ca, 4 thay đổi và 2 vi phạm. Lọc **Violations**, mở 25M và 50M để thấy bước Manager bị bỏ qua khi tăng ngưỡng duyệt. Kiểm tra cả mapping, biến, payload, nhánh chưa thử và cảnh báo tĩnh.

```sh
./orvex verify -html examples/verify/before.yaml examples/verify/after.yaml examples/verify/suite.json > verify.html
```

Lệnh mẫu trả mã 1 vì phát hiện vi phạm. Trong CI, lưu artifact cả khi bước Verify thất bại và giữ nguyên mã thoát. Bỏ `-html` để nhận JSON. Trên UI có thể tải cả hai định dạng. Báo cáo có thể chứa dữ liệu nghiệp vụ. Dùng fixture ẩn danh và giới hạn quyền tải artifact. Dashboard giữ kết quả trong phiên trang hiện tại.

## Camunda Migration Analyzer

Chọn [Camunda migration](screenshots/migration.png), tải BPMN, khai báo kiểu biến ngoài như `{"amount":"int"}`, chạy **Analyze BPMN**.

```sh
./orvex analyze -types amount=int -html examples/payment.bpmn > migration.html
```

Báo cáo JSON, HTML và Modeler có bảng theo node với ID, loại, tên, dòng XML, trạng thái và gợi ý xử lý. JSON giữ `Findings` và thêm `Nodes`. Ngay cả khi compiler dừng ở lỗi đầu tiên, phân tích tĩnh vẫn liệt kê các vấn đề nhận diện được ở các node còn lại.

| Trạng thái | Ý nghĩa |
| --- | --- |
| `supported` | Model biên dịch được và chưa phát hiện điểm cần xử lý ở node này. |
| `needs-review` | Cần xác minh tích hợp hoặc hành vi. Ví dụ external task dùng topic cố định cần worker tương ứng và test retry. |
| `needs-change` | Có vấn đề cần xử lý khi chuyển đổi. Ví dụ chuyển Java delegate thành worker, hoặc viết lại JUEL bằng CEL và kiểm tra default flow. |
| `unverified` | Chưa thấy vấn đề cụ thể ở node, nhưng model chưa compile thành công để xác nhận. |

CLI vẫn xuất báo cáo khi compile thất bại rồi trả mã 1. Cảnh báo đơn thuần với model compile được vẫn trả 0. XML hỏng có thể dừng trước khi tạo báo cáo. Công cụ phân tích tĩnh. Chạy cùng fixture trên hai engine để đối chiếu đường đi, dữ liệu và tác động bên ngoài. Công cụ không chạy Java delegate, chuyển đổi mã hay di chuyển instance.

Các ca hồi quy dùng [ba model Camunda 7 công khai](../internal/migration/testdata/camunda7/README.md), bao gồm duyệt khoản vay với Java delegate, duyệt hóa đơn với Camunda Forms và cấp khoản vay với external worker. Chạy `go test ./internal/migration` để kiểm tra lại.

## Phát hành theo kênh

1. Deploy định nghĩa trong Modeler. Mở [Deployments](http://localhost:8788/deployments?tenant=demo), nhập đúng Process ID rồi chọn **Load versions**.
2. Chọn phiên bản dev, ghi lý do và xác nhận Publish. Kiểm tra trên dev. Admin promote đúng bản đang ở dev lên staging, sau đó từ staging lên production. [Ảnh lịch sử](screenshots/release.png).
3. Ứng dụng dùng [SDK](../sdk/README.md) để khởi chạy qua kênh. Khi rollback, chọn phiên bản ngay trước đó và ghi lý do. Đây là một bản ghi phát hành mới. Instance đã khởi chạy giữ nguyên phiên bản, các tác động bên ngoài đã xảy ra vẫn cần xử lý riêng.

**Giới hạn cách ly**. Ba kênh dùng chung tenant, dữ liệu và worker. API cũ `POST /instances` vẫn cho khởi chạy theo phiên bản trực tiếp. Muốn bắt buộc đi qua kênh, giới hạn đường dẫn tại gateway và chặn truy cập thẳng engine. Muốn tách dữ liệu thật và thử nghiệm, dùng các deployment và database riêng. Verify chưa tự động chặn Publish. Đặt bước kiểm tra vào CI trước khi gọi API.

### API

Thêm tiền tố `/api/v1/tenants/{tenant}`. Dùng Bearer token. Admin có tất cả quyền trong tenant.

| Endpoint | Quyền | Dữ liệu |
| --- | --- | --- |
| POST /modeler/verify?html=1 | designer | Before, After, Suite. Trả Report và HTML |
| POST /modeler/analyze | designer | Source là XML và Types là object. Trả findings, trạng thái theo node và HTML |
| GET /releases?process=Order | designer hoặc operator | 50 bản ghi gần nhất mỗi kênh, revision giảm dần |
| POST /releases/{env} | designer cho dev, admin cho staging và production | Process, Version, ExpectedRevision, Reason, Rollback |
| POST /releases/{env}/start | starter | Process, BusinessKey, Variables |

`ExpectedRevision` lấy từ bản ghi mới nhất **của kênh đích** hoặc 0 nếu chưa phát hành. Revision khác Version. Nếu nhận 409, tải lại lịch sử và kiểm tra thay đổi trước khi quyết định. Rollback cần gửi cả `Rollback: true` và `Version` bằng `Previous` của bản ghi hiện tại.
