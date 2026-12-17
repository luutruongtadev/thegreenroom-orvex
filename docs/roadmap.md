# Lộ trình Orvex

Orvex Native Specification là đặc tả chính của workflow. Ưu tiên YAML và JSON cho developer, API và AI Agent. Studio tiếp tục hỗ trợ BPMN 2.0 qua adapter. Các định dạng cùng dùng [Orvex IR](architecture.md#orvex-native-specification). Mỗi giai đoạn kết thúc bằng một demo có thể lặp lại.

| Giai đoạn | Phạm vi | Điều kiện chuyển tiếp |
|---|---|---|
| 1 · Đọc và chỉnh sửa, đã triển khai | Go CLI, Gin, bpmn-js, mô phỏng cấu trúc | Đổi tên task, xuất và nhập lại Invoice giữ worker và retry. Từ chối reference hỏng. Parallel join xuất hiện đúng một lần |
| 1.1 · Native Specification, kế hoạch | Định nghĩa schema v1, parser YAML/JSON, adapter BPMN và compiler dùng chung cho CLI và Gin | Ba bản Invoice tương đương cho cùng đồ thị IR, worker, retry và thứ tự mô phỏng. Báo lỗi khi gặp phiên bản lạ, ID trùng hoặc bước đích thiếu |
| 2 · Runtime PostgreSQL | Deploy version bất biến, create/get instance, variables, execution token, history, hoàn thành user task, cancel | Khởi động lại khi chờ phê duyệt, tiếp tục đúng phiên bản. Hai lần complete đồng thời chỉ có một chuyển trạng thái |
| 3 · Worker | gRPC Go SDK, lease, heartbeat, retry, incident, timer, idempotency, outbox | Giết worker trước và sau khi commit. Job được giao lại nếu cần. Kết quả từ lease cũ bị từ chối. Kiểm tra tác dụng phụ bằng mock có khóa idempotency |
| 4 · BPMN nghiệp vụ | Exclusive gateway và FEEL giới hạn, message correlation, parallel runtime, timer boundary, subprocess, DMN theo nhu cầu | So sánh trace với engine nguồn trên fixture ẩn danh. Lập ma trận theo từng element và extension, kèm trường hợp lỗi |
| 5 · Vận hành | Console, Inbox, tìm theo business key, xem token trên sơ đồ, retry có audit, OIDC, phân quyền, OpenTelemetry, backup/restore, Docker Compose | Khôi phục sang DB sạch, đối chiếu số instance và job. Chạy benchmark đã duyệt trước pilot production |
| 6 · AI và kinh tế | Worker dùng model local hoặc BYOK, giới hạn lượt gọi, chi phí và thời gian, duyệt thủ công, chi phí theo instance | Mock được lỗi model và vượt ngân sách. Chạy pilot có người trả phí, đo giờ hỗ trợ |

## Các mức tương thích

1. File XML và DI. Kiểm tra bằng vòng mở, sửa, xuất, mở lại. So sánh cấu trúc và metadata, chấp nhận khác biệt định dạng XML.
2. Hành vi BPMN. So kết quả, trạng thái chờ, biến, số lần gọi dịch vụ, timeout và lỗi. Cần kiểm tra riêng Java delegate, expression, form, extension. Chỉ cho deploy phần đã xác minh.
3. Worker Zeebe. Cần kiểm tra quyền dùng giao thức, hợp đồng protobuf, authentication, activation, retry, timeout và từng phiên bản client. Đổi endpoint là mục tiêu nghiên cứu.
4. Chuyển instance đang chạy. Dự án riêng, cần mapping trạng thái, thời điểm cắt chuyển, đối soát và rollback. Pilot đầu ưu tiên để instance cũ chạy xong ở engine cũ.

Phạm vi ban đầu loại trừ tự xây Raft, marketplace, đầy đủ mọi BPMN element và SDK đa ngôn ngữ. Chỉ mở rộng sau khi có workload và người chịu trách nhiệm vận hành.
