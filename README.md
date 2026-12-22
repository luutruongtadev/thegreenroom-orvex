# Orvex

**v0.1.0 Public Alpha** · [Website & demo](https://orvex-alpha.t-l-u-5104.chatgpt.site) · [English quickstart](docs/public-alpha.md) · [Release notes](RELEASE_NOTES.md) · [Benchmark data](docs/results/alpha-load.json)

[Sản phẩm và bản phát hành](docs/products.md) · [Spring Boot 0.2.0 & ERP quickstart](docs/integration-guide.md) · [React SDK](sdk/react/README.md) · [Performance & Reliability Lab](docs/engine-lab.md)

**[Orvex Dev Kit cho Claude Code](docs/claude-plugin.md)** · Chạy flow BPMN, YAML hoặc JSON ngay trong phiên Claude Code. Claude làm việc trên từng nhánh, Orvex giữ trạng thái và kiểm tra điều kiện trước khi gộp. [Chế độ headless cho CI](docs/dev-kit.md).

```text
/plugin marketplace add luutruongtadev/thegreenroom-orvex
/plugin install orvex@orvex-dev-kit
/orvex:init parallel
```

MCP tự tải và kiểm tra binary phù hợp lần đầu. Xem [hướng dẫn cài đặt và các mẫu](docs/claude-plugin.md) trước khi chạy.

**Phase 6** · [AI Task, guardrail, evals và OpenTelemetry](docs/ai-task.md) · [Error boundary, multi-instance và call activity](docs/flow.md) · [Lịch chạy, signal và compensation](docs/bpmn-events.md) · [Mẫu xử lý hóa đơn](examples/ai-invoice.yaml)

**Phase 5.28** · [Debugger và sandbox](docs/alpha.md#debugger) · [CLI và Camunda Migration Toolkit](docs/alpha.md#cli-cho-developer) · [MCP](docs/alpha.md#mcp-cho-claude-code-và-codex) · [Monitoring và recovery](docs/alpha.md#monitoring-và-recovery)

Thử trên máy cục bộ có Docker Compose v2, curl và OpenSSL.

```sh
./scripts/playground.sh
```

Mở [demo Operations](http://127.0.0.1:8788/?tenant=demo). Playground dùng dữ liệu mẫu, bỏ xác thực và lưu output để debug. [Hướng dẫn và giới hạn](docs/alpha.md).

**Phase 5.19** · [Verify, Camunda Migration Analyzer và Deployments](docs/releases.md) · [Spring Boot Starter](docs/spring-boot.md) · [Spring 0.2.0 và JUnit](docs/spring-roadmap.md) · [SDK Java, TypeScript, Python](sdk/README.md) · [Benchmark và kiểm tra trước pilot](docs/benchmark.md)

[Verify Dashboard](docs/screenshots/verify.png) · [Migration Analyzer](docs/screenshots/migration.png) · [Deployment Management](docs/screenshots/release.png)

**Phase 5.14** · [Worker gRPC](docs/workers.md) · [Hoạt động của agent](docs/agents.md) · [Cổng kiểm soát agent](docs/action-gate.md) · [Agent Python](docs/python-agents.md) · [Message, bộ đệm, event gateway và boundary timer](docs/events.md) · [Claim và chuyển người duyệt](docs/tasks.md) · [Smart Expression Editor](docs/expression.md) · [Mapping, parallel gateway và form](docs/mapping.md) · [Workflow mẫu](examples/review.yaml) · [Kịch bản Verify](examples/review-suite.json)

Orvex kiểm tra cấu trúc workflow và mô phỏng thứ tự các bước từ BPMN, YAML hoặc JSON. CLI Go và API Gin dùng chung compiler. [Orvex Modeler 5.6](docs/modeler.md) hợp nhất Studio và Designer tại [localhost:8788/modeler](http://localhost:8788/modeler).

[Ảnh giao diện Modeler](docs/screenshots/modeler.png) · Vẽ BPMN, chỉnh XML, YAML và JSON, thử điều kiện, mô phỏng, Verify và deploy theo tenant.

## Operations 5.2–5.5

[Dashboard](docs/screenshots/dashboard.png) · [Process overview](docs/screenshots/operations.png) · [Instance detail](docs/screenshots/instance.png) · [Inbox](docs/screenshots/inbox.png)

Chọn quy trình và phiên bản, nhấn vào node để lọc hồ sơ đang chờ, rồi mở hồ sơ để xem các bước đã đi qua và dữ liệu. Docker tự build giao diện. Khi build thủ công, chạy `npm ci --ignore-scripts` và `npm run build` trước `go build` để nhúng giao diện React vào binary.

## Tenant Management

[Hướng dẫn quản lý tenant và người dùng](docs/tenants.md) · Mở [Operations](http://localhost:8788/) để theo dõi token và [Inbox](http://localhost:8788/inbox) để duyệt hồ sơ. [Modeler](http://localhost:8788/modeler) và [quản lý tenant](http://localhost:8788/admin) có trang riêng. [Hướng dẫn xem sơ đồ](docs/operations.md#instance-monitor).

## Embedded Platform

[SDK, Modeler, inbox và cấu hình OIDC](docs/platform.md) · Engine yêu cầu ORVEX_ISSUER và ORVEX_AUDIENCE. Chỉ bật ORVEX_DEV=1 để thử cục bộ với toàn quyền.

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
./orvex validate -types amount=int examples/verify/before.yaml
./orvex simulate examples/payment.bpmn
./orvex simulate examples/payment.orvex.yaml
./orvex simulate examples/payment.orvex.json
go test ./...
./orvex modeler
```

Mở http://127.0.0.1:8788/modeler. Thử Invoice hoặc Order sample theo [hướng dẫn Modeler](docs/modeler.md). Nếu engine đang chạy, mở trực tiếp URL trên và bỏ qua lệnh cuối.

Ở chế độ chạy riêng, có thể gửi file tối đa 4 MiB để xem cấu trúc qua HTTP.

```sh
curl -H 'Content-Type: application/xml' --data-binary @examples/payment.bpmn http://127.0.0.1:8788/api/v1/preview
```

Biến dùng trong điều kiện mà file chưa khai báo thì truyền qua query, ví dụ `?types=amount=int`. HTTP 200 trả Process và Steps với ID, Kind, Name, Worker, Retries, Next. HTTP 400 trả trường error. CLI trả mã khác 0 khi gặp lỗi.

## Workflow native v1

So sánh [YAML](examples/payment.orvex.yaml) và [JSON](examples/payment.orvex.json) với [BPMN](examples/payment.bpmn). Cả ba cho cùng kết quả `Received → Check → Approve → Done`. Với HTTP, gửi nội dung file trực tiếp và chọn `application/yaml` hoặc `application/json`.

Gắn [JSON Schema v1](schemas/orvex-v1.schema.json) với file native trong editor để kiểm tra các trường. Dùng `orvex validate` để kiểm tra thêm liên kết, chu trình, điều kiện và mapping theo đúng quy tắc engine áp dụng khi deploy.

## Phạm vi validate và preview

- `validate`, `simulate`, `/api/v1/preview` và tab Structure dùng cùng bộ kiểm tra với deploy, chỉ bỏ chính sách tenant. Một file qua `validate` thì engine deploy được nếu chính sách tenant cho phép.
- Hỗ trợ một process với start, end, task, serviceTask, userTask, exclusive, inclusive và parallel gateway, timer, message catch event, boundary timer, message và error, subprocess, event subprocess, multi-instance, call activity, lịch chạy, signal, escalation, compensation và terminate ([chi tiết](docs/bpmn-events.md)). Một bước có thể nhận nhiều luồng vào, kể cả luồng đi lùi tạo [vòng lặp](docs/loops.md). Xem [mapping](docs/mapping.md) và [events](docs/events.md).
- Điều kiện CEL và FEEL được kiểm tra kiểu. Biến dùng trong điều kiện phải khai báo trong `spec.variables` hoặc truyền bằng `-types`. Kiểu hợp lệ: string, int, number, bool, object, array.
- `simulate` in thứ tự topo của mọi bước có thể đi qua, không chọn nhánh. Dùng [Verify](docs/verify.md) để chạy điều kiện với dữ liệu.
- Đọc metadata zeebe:taskDefinition (type, retries) và topic của external service task Camunda 7 / Flowable. Các thuộc tính khác có thể bị bỏ qua. Kiểm tra dùng sourceRef/targetRef làm chuẩn, không xác thực toàn bộ XSD hoặc khả năng chạy trên engine khác.
- Hỗ trợ inclusive gateway và vòng lặp có cấu trúc ([vòng lặp](docs/loops.md)). Từ chối vòng lặp có nhiều lối vào và extension con chưa hỗ trợ. Dừng ở lỗi đầu tiên. Modeler chỉnh sửa được nhiều dạng sơ đồ hơn engine chạy được. CLI đọc cả file thiếu DI.

## Tài liệu dự án

- [Lộ trình sản phẩm Orvex Verify, Engine và Embedded Platform](docs/roadmap.md)
- [Nghiên cứu Camunda, lựa chọn stack và hướng thiết kế](docs/architecture.md)
- [Kế hoạch benchmark chờ duyệt](docs/benchmark.md)
- [Khách hàng, giá thử và chiến lược](docs/business.md)

Mã Orvex theo [Apache-2.0](LICENSE). bpmn-js dùng [giấy phép riêng](LICENSE.bpmn-js), cần giữ watermark và thông báo giấy phép khi phân phối.
