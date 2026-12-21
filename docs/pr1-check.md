# Kiểm chứng sau PR #1

Mã nguồn [f51ad00](https://github.com/luutruongtadev/thegreenroom-orvex/commit/f51ad008a891e8415fe4935c9e3dd4b6093cc639). Đây là một lần đo ngắn trên máy dùng chung. Chưa xác định công suất tối đa, SLO hoặc mức tương thích toàn bộ với Camunda.

## Độ tin cậy

Trước merge, bộ test Go với PostgreSQL, go vet, race detector cho engine, Verify và CLI, 7 test frontend và build frontend đều qua. Cây mã sau merge giống bản đã kiểm tra. Trên main, 14 test sau qua đủ ba lượt trên database thử nghiệm.

```sh
go test -count=3 -v -run 'Test(AbruptRestart|Recovery|SandboxAndConcurrentApproval|NonInterruptingMessageSubprocess|OuterBoundaryDuringHandler|RepeatedTaskBoundary|TaskBoundaryMessage|TaskBoundaries|EventSubprocessKeepsBoundary|ParallelReview|EmbeddedHandlerDelaysExit|MessageBuffer|MessageCorrelation|ScopeEvents)$' ./engine
```

Cần đặt ORVEX_TEST_DB tới PostgreSQL dùng riêng cho test. Các ca bao gồm nhận nhiều message khi handler đang chờ, hoàn thành ngược thứ tự qua kết nối engine mới, giữ boundary trong lúc xử lý, ngắt user task và service task có lease, replay và phục hồi sau khi tiến trình bị dừng đột ngột. Xem [giới hạn Verify](events.md) trước khi chuyển BPMN. Chưa chạy đối chiếu trực tiếp với một cụm Camunda.

## HTTP và PostgreSQL

Go 1.24.6 trên Linux amd64, CPU quota 4, RAM 16 GiB, PostgreSQL 19.0 qua Unix socket, fsync và synchronous_commit bật. Engine ở chế độ dev, Gin release, client Python và DB cùng máy. Dùng DB riêng với dữ liệu demo. Mỗi workflow có payload 1 KiB và một user task được hoàn tất ngay. Giới hạn 32 lượt đồng thời. Lần đo này không có worker ngoài hoặc message lặp.

```sh
python3 -B scripts/load.py --disposable --rate 100 --count 1500 --concurrency 32
```

| Thời gian (ms) | p50 | p95 | p99 |
| --- | ---: | ---: | ---: |
| Client trễ so với lịch | 0.273 | 8.186 | 30.700 |
| Request khởi tạo | 5.467 | 18.875 | 54.742 |
| Từ lịch phát đến xác nhận hoàn tất | 22.463 | 72.892 | 141.643 |

Trong khoảng 15 giây, đạt 99.9 workflow/s, xác minh 1.500/1.500, không bỏ lượt. Client đọc lịch sử ngoài thời gian đo. [Kết quả tổng hợp](pr1-load.json). Ổ đĩa còn dưới 20% trống nên chỉ đo một mức, không tăng tải. Độ trễ client có đóng góp vào p99.

Sau khi đo xong, dừng engine bằng SIGKILL, giữ PostgreSQL chạy và mở lại engine. Đọc lại qua HTTP đủ 1.500 lịch sử với revision 1 và 2, đúng business key, completed và approved=true. SQL riêng cho LoadApproval ghi nhận 1.500 business key khác nhau, 1.500 instance hoàn tất ở revision 2, 3.000 bản ghi lịch sử và 0 việc chờ. Chưa thử mất điện, failover DB, dừng giữa tải hay chạy dài ngày.
