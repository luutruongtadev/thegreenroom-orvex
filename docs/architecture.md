# Ghi chú nghiên cứu và quyết định kiến trúc

Cơ sở đối chiếu là tài liệu Camunda 8.10 đã đọc trong giai đoạn khởi tạo. Các liên kết tài liệu có thể chuyển sang bản mới. Đánh dấu phiên bản khi tái kiểm tra.

## Camunda và các lựa chọn

- Camunda 7 CE đã EOL. Camunda 8 Self-Managed dùng miễn phí cho phát triển, production cần Enterprise theo chính sách công bố. Kiểm tra từng giấy phép trước khi phân phối thành phần Camunda. [C7](https://github.com/camunda/camunda-bpm-platform) · [Pricing](https://camunda.com/pricing/) · [Licenses](https://docs.camunda.io/docs/reference/licenses/)
- Zeebe định tuyến command tới partition, sao chép log bằng Raft, cập nhật state cục bộ và snapshot. Xử lý tuần tự trong partition giúp bảo toàn thứ tự. Tải lệch, độ trễ commit, IOPS và quorum có thể giới hạn thông lượng. Exporter tạo độ trễ giữa cập nhật runtime và truy vấn. Xác định nút thắt bằng profile trước khi đổi ngôn ngữ. [Sizing](https://docs.camunda.io/docs/components/best-practices/architecture/sizing-self-managed/)
- Từ 8.8 broker, gateway, Operate, Tasklist và Identity hợp nhất trong Orchestration Cluster. Từ 8.9 PostgreSQL dùng được làm secondary storage. Optimize vẫn cần Elasticsearch/OpenSearch. Hướng dẫn HA đề xuất ít nhất ba broker qua ba vùng khả dụng. [Production RDBMS](https://docs.camunda.io/docs/self-managed/deployment/manual/rdbms/rdbms-production-architecture/)
- Nếu ưu tiên chuyển C7 nhanh, so với [Operaton](https://github.com/operaton/operaton) và [CIB seven](https://github.com/cibseven/cibseven). Nếu cần BPMN/DMN/CMMN trưởng thành, thử [Flowable](https://www.flowable.com/open-source). Ba engine dùng Apache 2.0. Camunda cũng có [công cụ migration](https://docs.camunda.io/docs/guides/migrating-from-camunda-7/migration-tooling/). Nghiên cứu Temporal, Restate, River và DBOS về durable execution và job queue. Rà giấy phép theo commit trước khi lấy code.

## Đã chọn cho giai đoạn 1

Go cho CLI và compiler dùng chung. Gin phục vụ HTTP và Studio. bpmn-js chỉnh sửa file. Parse theo namespace, tách đồ thị khỏi DI. Kế hoạch preview sắp xếp topo trong O(V+E), giả định mọi nhánh parallel đều chạy. Preview dùng chung bộ kiểm tra với deploy, trừ chính sách tenant.

## Orvex Native Specification

Giai đoạn 1.1 dùng chung [schema v1](../schemas/orvex-v1.schema.json) cho `.orvex.yaml` và `.orvex.json`. XML riêng của Orvex là lựa chọn mở rộng sau này.

1. Parser native đọc `apiVersion: orvex/v1`, `kind: Workflow`, `metadata.id`, `spec.start` và `spec.steps`. Tách phiên bản schema khỏi phiên bản triển khai của workflow.
2. Adapter BPMN 2.0 đọc XML và chuyển phần tử được hỗ trợ sang Orvex IR (mô hình trung gian). Tách ánh xạ metadata Zeebe, Camunda 7 và Flowable khỏi lõi. Ví dụ, `zeebe:taskDefinition` cung cấp loại worker và số lần thử. Giữ bố cục DI ở Studio để xuất lại sơ đồ.
3. Validator kiểm tra IR dùng chung và gắn lỗi với ID hoặc đường dẫn trong file nguồn. Từ chối biên dịch khi gặp hành vi chưa hỗ trợ. Compiler tạo execution plan bất biến từ IR đã kiểm tra.
4. Runtime nhận execution plan. Gin phục vụ HTTP, Protobuf mô tả giao thức gRPC cho worker. Các lớp này độc lập với cú pháp file nguồn.

Mỗi khóa trong `spec.steps` là ID duy nhất. Trường `type` nhận `start`, `task`, `job`, `human`, `parallel` hoặc `end`. Nếu `spec.start` trỏ thẳng tới bước công việc, parser thêm sự kiện `__start`. Mỗi bước trừ `end` có `next` trỏ tới ID đích. Riêng `parallel` nhận cả danh sách ID theo thứ tự. Bước `job` cần `worker` và có thể thêm `retries` là số nguyên không âm.

Parser lưu `when` và BPMN `conditionExpression` trên cạnh trong IR. Adapter nhận diện FEEL qua namespace Zeebe trên definitions, ưu tiên khai báo ngôn ngữ tường minh. Preview chỉ kiểm tra cấu trúc. [Verify](verify.md) đánh giá điều kiện trên exclusive gateway và routes của choice bằng cel-go, với tập con FEEL giới hạn ở so sánh số nguyên.

Bổ sung timeout, retry policy, phê duyệt, ngân sách AI và giới hạn gọi công cụ theo từng giai đoạn runtime.

## Orvex Expression Engine

Thiết kế dự kiến cho giai đoạn 1.1–3. Orvex quản lý cách biên dịch, đánh giá và kiểm chứng biểu thức. Mỗi ngôn ngữ có một provider riêng.

- **CEL** qua [cel-go](https://github.com/google/cel-go) là mặc định của YAML/JSON native. Trường `spec.expressionLanguage` chọn ngôn ngữ cho workflow.
- **FEEL** dành cho [Camunda 8 BPMN](https://docs.camunda.io/docs/components/modeler/feel/what-is-feel/) và DMN khi bổ sung hỗ trợ. Adapter giữ nguyên biểu thức gốc và ngôn ngữ trong IR. Nếu thiếu provider hoặc gặp cú pháp chưa hỗ trợ, báo lỗi tại bước nguồn và chặn deploy. Chỉ chuyển đổi giữa FEEL và CEL khi đã xác minh tương đương.
- **OEL** là hướng nghiên cứu khi có giới hạn cụ thể của CEL và FEEL ảnh hưởng tới nghiệp vụ hoặc hiệu năng.

Khi validate hoặc deploy, provider nhận mã biểu thức và schema biến, kiểm tra kiểu rồi tạo chương trình dùng chung cho Verify, simulator và runtime. Điều kiện rẽ nhánh phải trả về boolean. Khóa cache gồm phiên bản workflow, nội dung biểu thức, schema biến, ngôn ngữ, phiên bản provider và tập hàm được phép. Giới hạn chi phí tính toán và thời gian chạy. Dùng hàm thuần và truyền thời điểm đánh giá qua context để có thể tái hiện kết quả.

Verify phân tích cây cú pháp trong phạm vi hỗ trợ để phát hiện biến chưa khai báo, sai kiểu, điều kiện mâu thuẫn, chồng lấn hoặc nhánh bị che. Báo cáo phân biệt kết luận đã chứng minh, kết quả từ ca thử và phần chưa phân tích được. Kiểm thử riêng cách từng provider xử lý số thập phân, tiền tệ, `null`, danh sách và ngày giờ.

## Đề xuất cho runtime

- Modular monolith Go, pgx, PostgreSQL, một binary kèm tài nguyên UI khi đóng gói. Rust chỉ cân nhắc cho điểm nóng CPU hoặc bộ nhớ đã đo. JVM, GC và network là các biến cần đo riêng.
- Definition bất biến theo version. Instance lưu business key, version, revision, token, variables có scope. Đưa instance sẵn sàng vào worker pool hữu hạn. Tuần tự hóa cập nhật một instance bằng revision hoặc row lock. Tránh giữ goroutine cho từng instance chờ.
- Một transaction ghi trạng thái, lịch sử nghiệp vụ, timer/job và outbox tại điểm chờ. Giữ I/O bên ngoài transaction. Đọc trạng thái ngay sau commit từ primary. Tách truy vấn thống kê khi tranh tài nguyên với runtime.
- Nhận job bằng SKIP LOCKED, lease có thời hạn và fencing token. ACK sau commit. Giao ít nhất một lần, chống lặp bằng khóa ổn định tại hệ thống đích. LISTEN/NOTIFY để đánh thức, quét bù khi mất tín hiệu. [Ngữ nghĩa job Zeebe](https://docs.camunda.io/docs/components/concepts/job-workers/)
- Gin cho REST, SSE cho màn hình vận hành. gRPC + Protobuf cho worker. Thử unary trước, đo stream hai chiều, credit theo capacity, reconnect và batch có giới hạn thời gian. Zeebe đã dùng gRPC. Kích thước JSON variables và số lần commit có thể quan trọng hơn giao thức.
- Camunda đã có AI Agent, MCP, Copilot và đánh giá agent. Đo giá trị của ngân sách trên từng hồ sơ, model local/BYOK, trace và phê duyệt. Tách replay khỏi dịch vụ thật, ẩn dữ liệu nhạy cảm, ghi lại phiên bản model và policy. [Agentic orchestration](https://docs.camunda.io/docs/components/agentic-orchestration/overview/)
