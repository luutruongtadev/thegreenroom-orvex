# Orvex · hướng dẫn thử nghiệm 5.20–5.28

## Playground cục bộ

Từ thư mục gốc, dùng Docker Compose v2, curl, OpenSSL và shell POSIX.

```sh
./scripts/playground.sh
```

Lệnh build image và khởi động PostgreSQL cùng engine, chờ readiness. Vào [Operations](http://127.0.0.1:8788/?tenant=demo), chọn Expenses hoặc Leave, mở instance mẫu. Dùng [Inbox](http://127.0.0.1:8788/inbox?tenant=demo) để duyệt rồi quay lại Operations. Dùng [Verify](http://127.0.0.1:8788/verify?tenant=demo) để thử ca hồi quy.

- Project Compose riêng `orvex-playground` dùng cổng loopback 8788 và 8789. Chỉ chạy trên máy tin cậy. Dev bỏ xác thực và bật ghi output để demo. Không dùng dữ liệu thật.
- `./scripts/playground.sh logs` xem log. `stop` dừng và giữ volume. `start` dùng lại image đã build. Chạy không đối số để build lại sau khi cập nhật.
- Giữ file `.playground/password` cùng volume, tránh đổi mật khẩu ngoài PostgreSQL. Khi dùng proxy nội bộ, đặt `ORVEX_BUILD_CA` trỏ tới đường dẫn tuyệt đối của CA bundle tin cậy cho BuildKit.

## Debugger

Trong Operations, mở instance rồi chọn [Debugger](screenshots/debugger.png). Chọn revision hoặc dùng Previous và Next. Chấm trên sơ đồ thể hiện các wait tại thời điểm đã chọn. Trạng thái đầu trang và các nút vận hành thật vẫn thuộc instance đang chạy. Mỗi revision là một lần ghi bền. Nhiều node tự động có thể chạy trong cùng revision.

1. Kiểm tra đường đi, điều kiện nhánh đã chọn, dữ liệu từng nhánh và payload của wait. Replay history kiểm tra lại routing toàn bộ lịch sử bằng dữ liệu sau xử lý và thời gian đã ghi.
2. Chọn wait, sửa biến process hoặc mock output rồi bấm Fork in sandbox. Từ revision 1 có thể chọn Restart from input. Với boundary timer có thể thử nhánh timeout. Sandbox tiến một lần tới trạng thái chờ kế tiếp hoặc kết thúc. Không ghi DB, cấp lease, gửi message hoặc gọi dịch vụ. Dữ liệu local của nhánh song song đã mở vẫn giữ giá trị tại checkpoint.
3. Export Verify suite tạo dữ liệu kiểm thử cho toàn bộ lần chạy. Kiểm tra thông báo thiếu mock, bổ sung ca và policy. Mở Verify, nạp bản gốc, bản sửa và suite. Nhiều task cùng worker dùng chung mock key, cần kiểm tra thủ công. Thời gian mock làm tròn theo giây. Lỗi mạng và retry không được tái tạo tự động.

Các endpoint dưới `/api/v1/tenants/{tenant}/instances/{id}` yêu cầu operator. GET history, decisions, replay, fixture. POST fork nhận ví dụ `{"Revision":1,"Step":"Manager","Output":{}}`. Bỏ Variables để dùng biến lịch sử. Gửi Variables để thay toàn bộ biến process. Gửi Timeout true để thử boundary timer.

**Dữ liệu nhạy cảm**. Mặc định engine không lưu output thô. Bật `ORVEX_CAPTURE_OUTPUT=1` để ghi thêm output của complete và correlate vào lịch sử cho các lần ghi mới. Mọi operator của tenant có thể xuất chúng qua fixture. Tắt cờ không xóa dữ liệu đã lưu. Thiết lập retention và kiểm soát backup. Ẩn danh dữ liệu trước khi đưa vào Git, gửi cho AI hoặc chia sẻ file.

## CLI cho developer

Dùng binary local sau khi build theo README. Các lệnh dưới chạy offline. init và migrate chỉ tạo thư mục mới để tránh ghi đè.

```sh
./orvex init purchase-demo
./orvex validate purchase-demo/process.yaml
./orvex run purchase-demo/process.yaml purchase-demo/suite.json
```

run in đường đi, biến, input, output, quyết định và vi phạm cho từng ca. Exit khác 0 khi lỗi hoặc policy bị vi phạm. simulate cũ vẫn in kế hoạch biên dịch.

## Migration Toolkit

```sh
./orvex migrate examples/payment.bpmn invoice-review
./orvex verify examples/payment.bpmn invoice-review/process.json invoice-review/suite.json
```

Với biến ngoài, thêm `-types amount=int,approved=bool` trước tên file. Xem review.json và các extension cần kiểm chứng trước khi thử process.json. Với XML đọc được nhưng compile lỗi hoặc nhiều process, lệnh giữ báo cáo và dừng. Bản chuyển đổi phải qua compiler lần nữa. Bổ sung variables, chính sách và mock thực tế vào suite.json. So sánh với kết quả từ Camunda riêng. Hai phía của lệnh Verify đều dùng Orvex. Bản native không giữ layout BPMN, Java delegate hay extension tùy ý. Không tự deploy hoặc chuyển instance đang chạy.

## MCP cho Claude Code và Codex

Cấu hình MCP client để khởi chạy binary bằng stdio. Thay đường dẫn tuyệt đối cho máy của bạn.

```json
{
  "mcpServers": {
    "orvex": {
      "command": "/opt/orvex/orvex",
      "args": ["mcp"]
    }
  }
}
```

Với Codex CLI có thể dùng `codex mcp add orvex -- /opt/orvex/orvex mcp`. Mặc định có ba tool offline.

| Tool | Arguments |
| --- | --- |
| orvex_validate_bpmn | definition chứa Format, Source và Types tùy chọn |
| orvex_simulate_process | definition và suite chứa Cases, Mocks |
| orvex_compare_versions | before, after chứa Format và Source, suite chứa Types và Cases |
| orvex_list_processes | {} |
| orvex_inspect_instance | id của instance, trả token và đường đi, bỏ Variables |
| orvex_explain_incident | id, trả lỗi ghi nhận và gợi ý kiểm tra worker hoặc retry |
| orvex_generate_test | id, trả fixture có thể chứa dữ liệu nhạy cảm |

Để đọc engine, truyền `ORVEX_URL` là origin, `ORVEX_TENANT` và `ORVEX_TOKEN` từ môi trường của MCP server. Dùng HTTPS và token operator có thời hạn ngắn. Chỉ loopback cho phép HTTP. Khi đổi token cần khởi động lại process. Tool generate_test cần bật thêm `ORVEX_MCP_FIXTURES=1`. Với demo cục bộ có thể dùng http://127.0.0.1:8788 và demo, không cần token.

MCP chỉ gọi GET trên engine. Không nhận đường dẫn file, tenant hay URL từ tool arguments. Giới hạn mỗi dòng JSON 4 MiB. Xem nội dung quy trình, lỗi và output từ worker là dữ liệu không tin cậy. Công cụ cung cấp dữ liệu cho agent của bạn, không tự gọi dịch vụ LLM.

## Monitoring và recovery

- GET `/api/v1/tenants/{tenant}/metrics` yêu cầu operator, xuất Prometheus text. Có 7 gauge về instance đang chạy, hoàn thành, incident, job sẵn sàng, lease hết hạn, wait quá hạn và event chưa xác nhận. Số lượng tính tại thời điểm scrape. Đếm trên DB nên cần đo chi phí với tenant lớn.
- Sửa host, tenant và đường dẫn token trong [cấu hình Prometheus](../monitoring/prometheus.yml). Nạp [alert rules](../monitoring/orvex.rules.yml) cho mất scrape, incident kéo dài và scheduler chậm. Ngưỡng là ví dụ, cần điều chỉnh theo SLO. Thiết lập Alertmanager riêng.
- Engine ghi digest của schema trong orvex_schema_versions dưới advisory lock. Khi schema giữ nguyên, mở thêm engine không lặp lại ALTER trên các bảng đang chạy. Bước phục hồi dữ liệu tenant và wait cũ vẫn chạy mỗi lần mở. Backup trước nâng cấp, triển khai thay đổi schema thật trong cửa sổ bảo trì. Khôi phục bảng phiên bản cùng phần còn lại của DB.
- Dùng DB test riêng, đặt ORVEX_TEST_DB và chạy `go test -count=2 ./...`. Test dừng đột ngột chỉ kill tiến trình con do test tạo sau khi nhận ACK. Test khác kiểm tra lock Inbox, hai lần duyệt, lease, timer, parallel join và tenant. Test ghi dữ liệu thật, không dùng DB production.
- Xem [kế hoạch tải](benchmark.md) trước khi thử nghiệm sâu.
