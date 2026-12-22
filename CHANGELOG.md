# Thay đổi theo phiên bản

## 1.4.0

Bản đầu tiên có file tải kể từ 1.3.0. 1.3.1 và 1.3.2 không có file, nên các thay đổi dành cho chúng cũng nằm ở đây.

### Quy trình BPMN

- [Lỗi nghiệp vụ, lặp theo danh sách và gọi quy trình con](docs/flow.md).
- [Lịch chạy tự động, timer theo ngày, signal, escalation, terminate, compensation và subprocess lặp](docs/bpmn-events.md).
- FEEL có ngày giờ, danh sách, phép tính và hàm; kiểu `number` cho số thập phân; biểu thức trong inputs và outputs.
- Modeler chỉnh được tất cả phần trên. Bộ phân tích di chuyển Camunda nhận ra chúng.

### AI

- [AI Task, guardrail, duyệt câu trả lời và OpenTelemetry](docs/ai-task.md).
- Verify chấm điểm AI Task từ câu trả lời đã ghi.

### Castwork

- `CASTWORK_NODE` chọn bản Node.js để chạy, kể cả bản giải nén không cài đặt.
- Trên Windows, launcher ưu tiên Node.js để tránh file exe bị chặn.

### Khi nâng cấp

- Sao lưu PostgreSQL và dừng mọi replica cũ trước. Engine tự thêm bảng và cột mới. Bản cũ không đọc được instance dùng tính năng mới.
- Lịch chạy và ngày không ghi múi giờ theo UTC. Đặt `ORVEX_TIMEZONE=Asia/Ho_Chi_Minh` giống nhau trên mọi replica nếu dùng giờ Việt Nam.
