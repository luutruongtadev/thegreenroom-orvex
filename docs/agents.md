# Hoạt động của agent

Một bước `job` có thể do một agent AI xử lý. Bên trong bước đó, agent tự quyết định gọi model, tool, đọc file, dùng memory hoặc giao việc cho subagent. Orvex ghi lại các hoạt động này và hiển thị chúng trong tab **Agent** của trang instance. Sơ đồ BPMN giữ nguyên các bước đã vẽ, còn hoạt động bên trong agent nằm dưới bước đó.

## Chạy thử

```sh
ORVEX_DEV=1 ORVEX_CAPTURE_AGENT_CONTENT=1 DATABASE_URL=... ./orvex engine   # terminal 1
go run ./examples/agent-worker -tenant demo                                  # terminal 2
```

Deploy [examples/agent-invoice.yaml](../examples/agent-invoice.yaml), start một instance với biến `invoice`, rồi mở instance trong Operations. Bấm bước **Agent reads invoice** trên sơ đồ, hoặc chọn tab **Agent**. Worker mẫu giả lập model và tool bằng các khoảng chờ ngắn. Thay các hàm giả bằng lời gọi thật và giữ nguyên các dòng `worker.Start`.

## Tab Agent

[Ảnh dạng cây](screenshots/agent-tree.png) · [Ảnh dạng waterfall](screenshots/agent-waterfall.png)

- **Tree** hiện ai gọi ai. Các lời gọi của subagent nằm bên dưới subagent. Bấm mũi tên để thu gọn.
- **Waterfall** hiện mỗi hoạt động trên trục thời gian của lần chạy, nên thấy ngay bước nào chậm và bước nào chạy song song.
- Dòng tóm tắt cộng tổng thời gian, token, chi phí, số hoạt động theo loại và số lỗi.
- Bấm một dòng để xem trạng thái, lỗi, thời gian, token, chi phí, thuộc tính, và Input/Output nếu được lưu.
- Khi job còn chạy, trang hỏi lại mỗi 1,5 giây và chỉ lấy phần đã đổi, các thanh đang chạy nhấp nháy. Khi hoạt động cuối kết thúc, trang tải lại instance để sơ đồ đi tiếp.
- Bước được thử lại sinh một lần chạy mới. Chọn lần thử trong danh sách **Attempt**.

Tab chỉ hiện khi instance có hoạt động agent, và chỉ dành cho operator. Inbox không gọi API này.

## Báo cáo từ worker Go

```go
ctx, call := worker.Start(ctx, worker.Tool, "lookup_purchase_order")
call.Set("po", po)
result, err := lookup(ctx, po)
call.Record(map[string]any{"po": po}, result).End(err)
```

- Loại: `worker.Model`, `Tool`, `File`, `Memory`, `Subagent`, `Note`.
- `Start` nhận context. Truyền context nó trả về cho subagent thì các lời gọi của subagent tự lồng bên dưới.
- `Set` thêm thuộc tính nhỏ như model, đường dẫn, `mode: read` hay `write`, khóa memory. `Usage(in, out, costMicros)` ghi token và chi phí, tính theo phần triệu đơn vị tiền của tài khoản. `Record(input, output)` gắn nội dung. `End(err)` kết thúc, có lỗi thì đánh dấu đỏ.
- Bên ngoài handler của `worker.Run`, `Start` trả về span không ghi gì, nên code agent vẫn chạy được trong test.
- SDK gom sự kiện và gửi mỗi 0,5 giây, gửi nốt trước khi hoàn thành hay báo lỗi job. Báo cáo lỗi chỉ ghi log, không làm hỏng job. Lease mất, engine cũ không có lệnh này, hoặc lô bị từ chối thì SDK ngừng báo cho job đó.

## Giao thức

gRPC `ReportActivity` nhận `JobKey` và 1–100 `Activity`. Worker HTTP gửi `POST /api/v1/tenants/{tenant}/instances/{id}/activities` với `{Step, Revision, Lease, Activities}` và quyền `worker`. Đọc lại bằng `GET .../activities?after=SEQ` với quyền `operator`.

Mỗi activity có `id` do worker đặt, duy nhất trong một lần thử. Gửi lúc bắt đầu với `status: running`, rồi gửi lại cùng `id` khi kết thúc với `ok` hoặc `error` và `finished`. Quy tắc:

- Chỉ ghi được khi lease còn hiệu lực. Lease cũ trả `ABORTED` hoặc 409. Lệnh này không gia hạn lease.
- `parent` phải là activity đã báo trước đó trong cùng lần thử. Vì vậy không thể tạo vòng.
- Hoạt động đã kết thúc không đổi được. `parent`, `kind` và thời điểm bắt đầu cố định từ lần báo đầu. Thuộc tính gửi sau được gộp vào thuộc tính cũ.
- Giới hạn: tên và id tối đa 200 byte, lỗi cắt ở 1 KiB, thuộc tính 16 KiB, Input và Output 64 KiB, tối đa 2.000 hoạt động cho một lần thử.

## Dữ liệu nhạy cảm

Mặc định engine **không lưu** Input và Output, chỉ lưu tên, loại, thời gian, token, chi phí, thuộc tính và lỗi. Bật `ORVEX_CAPTURE_AGENT_CONTENT=1` để lưu nội dung cho các lần ghi mới. Mọi operator của tenant đọc được chúng. Tên, thuộc tính và lỗi vẫn luôn được lưu, nên đừng đặt bí mật hay dữ liệu cá nhân vào đó. Chưa có cơ chế tự xóa dữ liệu cũ: thiết lập retention cho bảng `orvex_activities` cùng lịch sử instance.

## Giới hạn

- Chỉ worker gửi qua SDK Go hoặc gọi trực tiếp API mới có dữ liệu. Chưa nhận trace OpenTelemetry và chưa làm proxy MCP.
- Cập nhật trực tiếp dùng polling 1,5 giây, không phải đẩy từ server.
- Tab hiện hoạt động của một instance. Chưa có báo cáo tổng hợp chi phí hay tool theo quy trình.
- Verify chưa dùng dữ liệu này để so sánh hai lần chạy.
