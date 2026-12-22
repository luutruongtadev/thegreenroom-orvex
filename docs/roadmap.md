# Lộ trình Orvex

**Hiện tại** · [Unified Orvex Modeler 5.6](modeler.md) dùng chung frontend với [Operations](operations.md#instance-monitor). Tạm hoãn giai đoạn 6. [Phase 5.7–5.9](mapping.md) đã hỗ trợ mapping, nhánh song song có cấu trúc và form theo người phụ trách. [Phase 5.10](expression.md) thêm Smart Expression Editor. [Phase 5.11](tasks.md) thêm nhóm ứng viên, claim và chuyển người duyệt. [Phase 5.12–5.13](events.md) thêm message correlation và boundary timer. [Phase 5.14](workers.md) cho worker chạy ngoài tiến trình qua gRPC. [Phase 5.15–5.17](releases.md) thêm Verify, Migration Analyzer và quản lý phát hành. [Phase 5.18](../sdk/README.md) cung cấp client ứng dụng. [Phase 5.19](benchmark.md) có công cụ đo thử và kiểm tra trước pilot. [Giai đoạn 5.20–5.28](alpha.md) bổ sung kiểm tra độ bền, Debugger, công cụ cho developer và kết nối AI. Đã loại 5.22 khỏi phạm vi.

## Verify 2.1–2.3

| Mốc | Phạm vi đã triển khai | Giới hạn |
|---|---|---|
| 2.1 | [Đối chứng Camunda 7 và Zeebe](verify-compatibility.md), bốn trạng thái kết quả, chạy lại case tự sinh | Thử deploy 154 file, đối chứng thực thi 24 file công khai và một quy trình DMN mẫu |
| 2.2 | [Soạn case trên Modeler](verify.md#visual-cases-and-regression), chọn điểm đầu và cuối, mock, assertion, nhập và xuất suite | Case phức tạp vẫn dùng JSON |
| 2.3 | Tô màu thay đổi trên BPMN, liệt kê case liên quan, giải thích khoảng giá trị đổi nhánh | Giải thích tự động cho ngưỡng số nguyên đơn giản |

Đã [phân loại 145 file bị chặn](verify-compatibility.md#compatibility-follow-up-on-the-145-blocked-files). 11 file chạy ngay, 18 file cần mock, 70 file còn thiếu tính năng và 46 file bị engine đối chứng từ chối trong cấu hình thử nghiệm.

Trong 70 trường hợp thiếu tính năng, compensation (17 file) và multi-instance (7 file) nay đã có trong cả Engine và Verify; chưa đếm lại bộ 154 file. Phần còn lại tiếp tục báo `UNSUPPORTED` kèm phần tử gây chặn và chỉ được xem xét khi quy trình thật của khách cần đến nó. Không tự động bỏ qua hành vi chưa hỗ trợ để tăng tỷ lệ PASS. Phase 6 vẫn tạm hoãn.

### Backlog tương thích Camunda

Đây là danh sách tham khảo, không phải kế hoạch triển khai. Số file dựa trên chẩn đoán đầu tiên trước khi thêm Multi-instance cho task. Mọi hạng mục chỉ làm khi model của khách cần.

| Hạng mục | Số file | Trạng thái |
|---|---:|---|
| Multi-instance | 7 | Đã hỗ trợ cho task, call activity và subprocess. |
| Compensation Event | 17 | Đã hỗ trợ trên task và call activity. |
| Camunda Properties | 6 | Báo `UNSUPPORTED`. |
| Intermediate Throw Event | 4 | Đã hỗ trợ signal, escalation và compensation. |
| Expression, Async và extension khác | | Báo `UNSUPPORTED`. |

### Verify 2.4

Đã có [Production Replay](verify.md#production-replay) từ lịch sử Orvex Engine và [cổng Verify khi phát hành production](verify.md#production-gate). Chưa nhập ca từ Camunda và chưa ẩn danh dữ liệu tự động.

## Ba sản phẩm dùng chung một lõi

| Sản phẩm dự kiến | Ai dùng và để làm gì | Cách thử kinh doanh |
|---|---|---|
| **Orvex Verify** | Developer và QA chạy kiểm thử cục bộ hoặc trong CI để biết thay đổi nào làm hồ sơ đi sang nhánh khác. Có thể tiếp tục dùng engine hiện tại. | CLI mã nguồn mở. Thử bán báo cáo đánh giá thay đổi và tương thích, sau đó khảo sát nhu cầu lưu lịch sử kiểm thử cho nhóm. |
| **Orvex Engine** | Đội backend chạy quy trình dài hạn, chờ người duyệt và tiếp tục sau khi dịch vụ khởi động lại. | Lõi Apache 2.0 cho phép tự triển khai. Thử bán hỗ trợ tích hợp, nâng cấp và khôi phục. |
| **Orvex Embedded Platform** | Nhà cung cấp ERP và SaaS nhúng trình thiết kế và hộp việc vào phần mềm. Mỗi khách hàng tự cấu hình trong giới hạn nhà cung cấp cho phép. | Thử bán quản trị nhiều môi trường, hỗ trợ dài hạn và dịch vụ vận hành. |

YAML và JSON là hai định dạng native. BPMN 2.0 đi qua adapter. Tất cả chuyển về [Orvex IR](architecture.md#orvex-native-specification), mô hình trung gian dùng chung để kiểm tra và biên dịch. Verify và Engine dùng chung quy tắc chuyển bước. Studio, CLI, Console và Inbox là các giao diện cho ba sản phẩm.

## Trình tự phát triển

Các tháng tính từ khi bắt đầu giai đoạn 1.1, là ước tính cho một người. Mỗi mốc cần một demo có thể lặp lại trước khi mở rộng.

| Giai đoạn | Phạm vi | Điều kiện chuyển tiếp |
|---|---|---|
| 1 · Đọc và chỉnh sửa, đã triển khai | Go CLI, Gin, bpmn-js, mô phỏng cấu trúc | Đổi tên task, xuất và nhập lại Invoice giữ worker và retry. Từ chối reference hỏng. Parallel join xuất hiện đúng một lần |
| 1.1 · Nền tảng, đã triển khai | Schema v1, parser YAML/JSON, adapter BPMN và compiler cho CLI và Gin | Ba bản [Invoice](../examples/payment.bpmn) tạo cùng đồ thị IR, worker, retry và thứ tự mô phỏng. Báo lỗi khi gặp phiên bản lạ, ID trùng hoặc bước đích thiếu |
| 2 · Verify, tháng 2–3 | Điều kiện rẽ nhánh, FEEL giới hạn, worker giả lập, đồng hồ ảo, kịch bản kiểm thử, so sánh hành vi, báo cáo JSON cho CI | Với cùng dữ liệu, chỉ ra hồ sơ đổi nhánh và vi phạm quy tắc. Ghi rõ biểu thức chưa hỗ trợ và phạm vi chưa kiểm tra |
| 3 · Engine, tháng 3–5 | PostgreSQL, phiên bản bất biến, phân tách tenant, instance, biến, token, lịch sử, user task, hủy, timer và worker Go. Thêm gRPC khi worker chạy ngoài tiến trình | Instance chờ duyệt vẫn tiếp tục đúng phiên bản sau restart. Hai yêu cầu hoàn thành đồng thời chỉ tạo một chuyển trạng thái. Kết quả khớp Verify trên cùng kịch bản |
| 4 · Phục hồi và vận hành, tháng 5–7 | Lease, heartbeat, retry, incident, outbox, replay, Console, audit, OpenTelemetry, Docker Compose và backup/restore | Dừng worker trước và sau commit. Giao lại job khi cần, từ chối kết quả từ lease cũ. Đối soát tác dụng phụ qua mock có khóa idempotency. Khôi phục sang DB sạch và đối chiếu instance, job, timer |
| 5 · Embedded Platform, tháng 7–9 | SDK, Modeler và Inbox nhúng, OIDC, phân quyền, quy tắc bắt buộc theo tenant và quản lý phiên bản | Developer bên ngoài tích hợp phê duyệt mẫu trong một ngày. Hai tenant dùng quy trình khác nhau, kiểm thử quyền truy cập chéo và chặn cấu hình bỏ qua bước duyệt bắt buộc |
| 5.1 · Tenant Management | Tenant, thành viên, hạn mức, demo | Kiểm tra cô lập và hạn mức khi khởi tạo đồng thời |
| 5.2 · Nền tảng giao diện | React, TypeScript, Vite, Carbon, điều hướng Operations và Inbox | Build cùng Go và Docker, lọc theo tenant và quyền |
| 5.3 · Viewer | bpmn-js, tọa độ DI, tự bố trí, zoom, overlay token | Kiểm tra BPMN, YAML, JSON và dữ liệu giả lập nhiều token |
| 5.4 · Process Overview | Dashboard, thống kê theo phiên bản và node, phân trang, lọc hồ sơ | Chọn node để xem đúng instance đang dừng ở đó |
| 5.5 · Instance Detail | Flow nodes, variables, path, timeline, jobs, incidents, replay | Xem đúng phiên bản đã ghim và trạng thái kết thúc không còn token |
| 5.6 · Unified Orvex Modeler | React, TypeScript và bpmn-js tại /modeler, chỉnh trực quan và mã nguồn, kiểm thử và deploy | Mở và xuất file, mô phỏng đường đi, so sánh phiên bản, nhúng SDK và mở instance từ cùng giao diện |
| 5.7.1 · Variables | Schema, object, array, phạm vi task và nhánh | Giữ kiểu sau restart, cô lập đầu vào |
| 5.7.2 · Mapping | Chọn dữ liệu gửi và nhận qua đường dẫn | Kiểm tra khai báo và kiểu, loại trường ngoài mapping |
| 5.7.3 · Adapter | BPMN, YAML, JSON | Chuyển qua Visual và xác nhận quy tắc còn nguyên |
| 5.7.4 · Editor | Gợi ý biến, preview, sửa mapping | Hiển thị nguồn từ các bước trước |
| 5.7.5 · Verify | So sánh input, output và biến cuối | CI chặn thay đổi khi bật failOnMappingChange |
| 5.7.6 · Operations | Lineage và diff | Tra task, actor, revision, giá trị cũ và mới |
| 5.8 · Multi-token | Fork và join trên DAG, lease riêng | Restart, hoàn tất đồng thời, chặn ghi trùng |
| 5.9 · User Task | Form có kiểu, assignee theo subject hoặc biến | Giới hạn Inbox, xem và duyệt đúng người |
| 5.10 · Smart Expression Editor | CodeMirror 6 cho Condition, Mapping, Assignee và Playground. Gợi ý biến, thuộc tính và toán tử theo kiểu, phạm vi theo vị trí từ IR, đánh giá trực tiếp | Biến của bước chưa chạy hoặc nhánh khác bị đánh dấu. Default flow khóa Condition. Lỗi CEL được gạch đúng vị trí |
| 5.11 · Claim và chuyển người duyệt | candidateGroups, candidateUsers, claim, release, reassign, nhóm từ OIDC hoặc thành viên | Chỉ ứng viên thấy task. Claim đồng thời chỉ một người thắng. Operator chuyển được mọi task. Timeline ghi người thực hiện |
| 5.12 · Message | Message catch event, khóa correlation, payload có kiểu, POST /messages | Ghép đúng instance, không tiêu thụ hai lần, Verify dùng mock theo tên message |
| 5.13 · Boundary timer | Timer interrupting trên job và human, deadline bền, Tick sau restart | Thu hồi lease job, từ chối kết quả muộn, Replay khớp lịch sử |
| 5.14 · Worker gRPC | Service gRPC ActivateJobs, Heartbeat, CompleteJob, FailJob, HTTP long-polling, client Go và worker mẫu | Job retry giữ idempotency key, lease mất thì hủy handler, token sai tenant bị từ chối |
| BPMN · Lưu đệm message | TimeToLive, MessageID, giao khi wait xuất hiện, Tick dự phòng | Message đến trước start vẫn được ghép đúng một lần, payload sai kiểu không chặn wait |
| BPMN · Event-based gateway | Chờ message hoặc timer, sự kiện đầu tiên thắng | Wait thua bị xóa cùng transaction, Verify và Engine chọn cùng nhánh |
| BPMN · Timer non-interrupting | Nhắc việc không hủy task, nhánh phụ tự kết thúc | Lease và revision của task giữ nguyên, timer chỉ nổ một lần, nhánh phụ không ghi biến |
| BPMN · Worker cho pilot | API key theo tenant, lease tùy chỉnh, client Node.js | Key thu hồi bị từ chối ngay, key không vượt quyền máy, heartbeat gia hạn đúng lease |
| BPMN · Decision table | Bước `decision` và `businessRuleTask`, quy tắc đúng đầu tiên, kết quả có kiểu | Mỗi rule gán đủ kết quả, Verify và Engine chọn cùng rule, rule chưa thử hiện trong Untested |
| BPMN · Embedded subprocess | Làm phẳng `subProcess` khi nạp BPMN, hỗ trợ lồng, Modeler mở dạng drill-down | Một start và một end, luồng vào và ra nối đúng vào bên trong |
| BPMN · DMN | `zeebe:calledDecision`, file `.dmn` đi cùng deployment, hit policy UNIQUE và FIRST | Bảng gắn với version, literal đúng kiểu biến, rule chồng nhau bị báo với UNIQUE |
| BPMN · Event của scope | Boundary timer và message trên subprocess, event subprocess cấp process và lồng, interrupting và non-interrupting | Interrupting hủy đúng phần trong scope, subscription hết khi scope kết thúc, Verify và Engine cắt cùng bước |
| BPMN · Tương thích Camunda cho boundary | Nhiều boundary và message boundary trên task, `timeCycle`, thời lượng ISO 8601, message non-interrupting lặp, event subprocess giữ boundary của subprocess | Mỗi lần nổ chạy nhánh phụ riêng, subscription hết cùng task, Verify và Engine cắt cùng bước |
| 5.15 · Verify Dashboard | So sánh, lọc ca, xuất HTML và JSON | CLI báo lỗi khi vi phạm và vẫn giữ báo cáo |
| 5.16 · Camunda Migration Analyzer | Phân tích BPMN Camunda 7 và Zeebe | Phân biệt lỗi compile và hành vi cần thử |
| 5.17 · Deployment Management | Phát hành theo kênh, lịch sử và rollback | Revision chống ghi đè, instance cũ giữ phiên bản |
| 5.18 · Developer SDK | Client HTTP Java, TypeScript và Python dạng source | Ví dụ tích hợp và smoke test Python |
| 5.19 · Benchmark và Production Readiness | Compiler benchmark, HTTP smoke, health và readiness | Đã thử cục bộ, tải sâu và đối soát production chờ duyệt |
| 5.20 · Recovery | Dừng đột ngột, mất kết nối, duyệt đồng thời, nâng cấp schema | Kiểm tra ACK sau khởi động lại, chống ghi trùng và deadlock khi mở Inbox |
| 5.21 · Debugger | Xem revision, token, điều kiện và dữ liệu, fork một bước, xuất suite | Không ghi vào instance gốc, không gọi worker |
| 5.23 · Load testing | Đo start và complete, kiểm tra lịch sử | Đã thử nhẹ, tải sâu chờ duyệt |
| 5.24 · Monitoring | Prometheus theo tenant và cảnh báo mẫu | Chỉ operator, không xuất business key |
| 5.25 · Developer CLI | init và run offline | Tạo dự án mẫu và chạy suite cục bộ |
| 5.26 · Playground | Một lệnh Compose tạo demo tách biệt | Chờ readiness, mở cổng loopback |
| 5.27 · Migration Toolkit | BPMN sang native JSON, review và mock suite | Compile lại và đối chiếu bằng Verify, cần kiểm chứng trên Camunda |
| 5.28 · MCP | Công cụ offline và kết nối đọc theo tenant | Không có thao tác ghi engine, bật riêng xuất fixture |
| 6.1 · Error, multi-instance, call activity | Lỗi nghiệp vụ, lặp theo danh sách và gọi quy trình con trong Engine, Verify và Modeler | [flow.md](flow.md), khôi phục sau crash, Replay và Verify đi cùng đường |
| 6.2 · AI Task | Prompt và kiểu kết quả trong BPMN, model theo bí danh, guardrail, duyệt câu trả lời, trace OpenTelemetry hai chiều | [ai-task.md](ai-task.md), thử với server model giả, chưa đo trên model thật |
| 6.3 · Evals trong Verify | Chấm Before và After trên bộ ví dụ, chặn khi điểm giảm | Chạy lại từ câu trả lời đã ghi, không cần model |
| 6.4 · Event và biểu thức BPMN | FEEL đầy đủ hơn và số thập phân, timer theo ngày, lịch chạy, signal, escalation, terminate, compensation, subprocess lặp | [bpmn-events.md](bpmn-events.md), Engine, Replay và Verify đi cùng đường |
| Tạm hoãn | Chọn tính năng theo pilot trả phí. Các lựa chọn gồm lịch sử kiểm thử nhóm, quản trị deployment, managed cloud, AI worker dùng model local hoặc khóa của khách | Đo chi phí vận hành và giờ hỗ trợ mỗi khách. Với AI, thử lỗi model, vượt ngân sách và yêu cầu người duyệt trước hành động quan trọng |

## Orvex Expression Engine

- **1.1 · IR đã triển khai** — Lưu ngôn ngữ, biểu thức gốc và vị trí nguồn. Mặc định CEL cho native, giữ FEEL khi nhập từ Camunda 8. Xác định [hợp đồng provider](architecture.md#orvex-expression-engine).
- **2 · Verify** — Tích hợp CEL trước, sau đó hỗ trợ tập con FEEL có đối chứng. Với quy tắc chọn nhánh đúng đầu tiên, đặt `amount > 10000000` trước `amount > 50000000`. Verify phải chỉ ra nhánh thứ hai bị che và sinh ca thử ngay dưới, tại và trên mỗi ngưỡng.
- **3 · Engine** — Dùng chung chương trình đã biên dịch với simulator. Kiểm tra cùng dữ liệu cho cùng quyết định, thay đổi schema làm mất hiệu lực cache cũ và vượt ngân sách đánh giá trả lỗi có thể truy vết.

## Demo đầu tiên của Verify

So sánh hai phiên bản duyệt đơn hàng. Bản cũ yêu cầu quản lý duyệt đơn trên 10 triệu đồng, bản mới nâng ngưỡng lên 50 triệu. Chính sách của doanh nghiệp yêu cầu duyệt mọi đơn trên 20 triệu.

- Dùng bộ đơn 10, 15, 20, 25, 50 và 55 triệu đồng. Giả lập thanh toán và lưu đường đi của từng đơn ở cả hai phiên bản.
- Báo bốn đơn đổi nhánh (15, 20, 25, 50) và hai đơn vi phạm chính sách ở bản mới (25, 50). CI báo lỗi kèm mã đơn và bước bị bỏ qua.
- Kết luận áp dụng cho bộ dữ liệu đã thử. Sang giai đoạn 4, chạy lại cùng kịch bản từ lịch sử đã ghi với dịch vụ ngoài giả lập.

## Kiểm chứng thị trường trong 90 ngày

1. **Ngày 1–30** · Thu thập mẫu đã ẩn danh, hoàn thành IR và demo so sánh đầu tiên. Ghi lại thời gian kiểm tra thủ công để làm mốc đối chiếu.
2. **Ngày 31–60** · Mời 10 developer ngoài dự án thử CLI. Mục tiêu có 5 nhóm đưa ra tình huống thực tế hoặc mẫu lỗi. Đo thời gian tới báo cáo hữu ích đầu tiên.
3. **Ngày 61–90** · Mục tiêu 3 nhóm quay lại và 1 pilot trả phí. Nếu nhu cầu tập trung vào kiểm thử, ưu tiên CI và báo cáo. Nếu khách cần tự cấu hình quy trình, ưu tiên pilot nhúng. Nếu ít người quay lại, xem lại vấn đề khách cần giải quyết trước khi đầu tư sâu vào hạ tầng.

Đây là mục tiêu cần kiểm chứng. Xem [giả thuyết giá và chi phí](business.md) và [kế hoạch benchmark chờ duyệt](benchmark.md). Đo riêng compiler, runtime và worker. Chạy các bài phục hồi và benchmark đã duyệt trước pilot production.

## Các mức tương thích

Từ giai đoạn 3, ưu tiên parallel gateway trong runtime, ghép message với instance và boundary timer. Bổ sung subprocess và DMN theo mẫu thực tế. Mỗi phần tử hoặc extension có ca kiểm thử thành công, thất bại và phiên bản engine đối chứng.

1. File XML và DI. Kiểm tra bằng vòng mở, sửa, xuất, mở lại. So sánh cấu trúc và metadata, chấp nhận khác biệt định dạng XML.
2. Hành vi BPMN. So kết quả, trạng thái chờ, biến, số lần gọi dịch vụ, timeout và lỗi. Cần kiểm tra riêng Java delegate, expression, form, extension. Chỉ cho deploy phần đã xác minh.
3. Worker Zeebe. Cần kiểm tra quyền dùng giao thức, hợp đồng protobuf, authentication, activation, retry, timeout và từng phiên bản client. Đổi endpoint là mục tiêu nghiên cứu.
4. Chuyển instance đang chạy. Dự án riêng, cần mapping trạng thái, thời điểm cắt chuyển, đối soát và rollback. Pilot đầu ưu tiên để instance cũ chạy xong ở engine cũ.

Phạm vi ban đầu loại trừ tự xây Raft, marketplace, đầy đủ mọi BPMN element và phát hành SDK lên các package registry. Chỉ mở rộng sau khi có workload và người chịu trách nhiệm vận hành.
