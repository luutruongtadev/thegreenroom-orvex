# Worker ngoài tiến trình · Phase 5.14

Service task (`type: job`) không còn bắt buộc viết bằng Go và chạy chung process với engine. Worker viết bằng ngôn ngữ bất kỳ có thể nhận job qua gRPC, hoặc qua HTTP long-polling nếu không dùng được gRPC. Cả hai đi qua cùng lease, heartbeat, retry và incident như [WorkOne](engine.md) và [delivery contract](operations.md#delivery-contract).

## Chạy thử

```sh
ORVEX_DEV=1 DATABASE_URL=postgres://… ./orvex engine        # HTTP 8788, gRPC 8789
go run ./examples/worker -tenant demo -worker pay           # terminal thứ hai
```

Deploy và start [before.yaml](../examples/verify/before.yaml) như trong [engine demo](engine.md#restart-demo) với `amount` nhỏ hơn 10000000. Worker in `charge 500 for order-… (key demo/<id>/Pay, attempt 1)` và instance chuyển sang `completed`. Nếu dừng worker giữa chừng, job được giao lại khi lease hết hạn. Lần sau đó báo `attempt 2` với cùng key.

## gRPC

Định nghĩa: [proto/orvex/worker/v1/worker.proto](../proto/orvex/worker/v1/worker.proto). Service `orvex.worker.v1.Worker` có bốn RPC:

| RPC            | Việc                                                                                                                            | Lỗi đáng chú ý                                                                                     |
| -------------- | ------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------- |
| `ActivateJobs` | Nhận tối đa `max_jobs` (1–32) job của một loại worker. Nếu chưa có job, chờ tối đa `wait_seconds` (0–60) rồi trả danh sách rỗng | `PERMISSION_DENIED` khi token không có quyền worker, sai tenant, tenant bị khóa hoặc không tồn tại |
| `Heartbeat`    | Gia hạn lease thêm 30 giây. Gửi mỗi 10 giây                                                                                     | `ABORTED`: lease đã mất, dừng việc và không complete                                               |
| `CompleteJob`  | Ghi `output` và cho instance đi tiếp                                                                                            | `ABORTED` khi lease cũ hoặc job đã xong. `INVALID_ARGUMENT` khi output sai kiểu                    |
| `FailJob`      | Ghi lỗi. Engine retry với backoff 1, 2, 4… giây, hết lượt thì mở incident                                                       | `ABORTED` khi lease cũ                                                                             |

- Mỗi job có `lease` riêng. Không ghi lease vào log.
- `variables` là các input đã map của task. `output` phải khớp `results` khai báo trên task.
- Số đi qua `google.protobuf.Struct` dưới dạng double. Số nguyên chỉ chính xác trong khoảng ±2^53. Số lẻ trong output bị từ chối vì Orvex chỉ có kiểu `int`.
- `idempotency_key` có dạng `tenant/instance/step` và giữ nguyên qua các lần retry. Dùng nó để chống trùng tác dụng phụ, ví dụ trừ tiền hai lần khi worker chết sau khi trừ tiền nhưng trước `CompleteJob`.
- `failures` là số lần đã lỗi, `max_attempts` là tổng số lần cho phép, mặc định 3.
- Engine đánh thức các `ActivateJobs` đang chờ ngay khi có chuyển trạng thái trong cùng process. Job do replica khác tạo được thấy trong vòng một giây.

### Xác thực

Gửi token OIDC như HTTP, trong metadata `authorization: Bearer <token>`. Token cần claim `tenant` khớp tenant của request và quyền `worker`, hoặc là platform admin. Bản ghi thành viên trong [Console](tenants.md) ghi đè quyền trong token như với HTTP. Với worker dạng máy chủ, dùng client credentials của nhà cung cấp danh tính và cấp quyền `worker` cho subject của client đó. `ORVEX_DEV=1` bỏ qua token nhưng vẫn từ chối tenant không tồn tại hoặc bị khóa.

gRPC nghe ở `ORVEX_GRPC_ADDR`, mặc định `127.0.0.1:8789`. Đặt `off` để tắt. Server không tự bật TLS. Khi mở ra ngoài máy, đặt sau reverse proxy có TLS hỗ trợ HTTP/2, như với cổng HTTP. Compose mở cả hai cổng trên loopback.

### Client Go

Package [worker](../worker/worker.go) lo vòng nhận job, heartbeat, complete và fail:

```go
conn, _ := grpc.NewClient("orvex.example.com:443",
    grpc.WithTransportCredentials(credentials.NewTLS(nil)),
    grpc.WithPerRPCCredentials(worker.Bearer(token)))
err := worker.Run(ctx, workerpb.NewWorkerClient(conn),
    worker.Options{Tenant: "acme", Worker: "pay", Concurrency: 4},
    func(ctx context.Context, job *workerpb.Job) (map[string]any, error) {
        return map[string]any{"receipt": "r-1"}, payments.Charge(ctx, job.IdempotencyKey, job.Variables.Fields["amount"].GetNumberValue())
    })
```

- `Concurrency` giới hạn số job chạy cùng lúc. Client chỉ xin số job bằng số chỗ còn trống.
- Handler trả lỗi thì client gọi `FailJob` với nội dung lỗi. Nội dung này hiện cho operator, nên không đưa bí mật hay dữ liệu cá nhân vào lỗi.
- Heartbeat trả `ABORTED` thì context của handler bị hủy và client không báo kết quả cho job đó.
- Khi `ctx` của `Run` bị hủy, client ngừng nhận job mới và chờ các job đang chạy xong và báo kết quả.
- Lỗi mạng và `UNAVAILABLE` được thử lại với backoff tới 30 giây. Lỗi token hoặc quyền thì `Run` trả lỗi ngay.

Ngôn ngữ khác sinh client từ file proto bằng công cụ gRPC của ngôn ngữ đó. Sau khi sửa proto, chạy `scripts/protoc.sh` để sinh lại code Go trong `api/workerpb`.

## HTTP long-polling

Cho worker không dùng được gRPC. Đường dẫn tương đối với `/api/v1/tenants/{tenant}`, cần quyền worker:

```sh
echo '{"worker":"pay","maxJobs":4,"waitSeconds":15}' | post jobs/activate
```

Kết quả là một mảng claim giống `jobs/claim`, rỗng nếu hết thời gian chờ. `waitSeconds` tối đa 15 vì HTTP write timeout là 20 giây. Heartbeat, complete và fail dùng các route đã có trong [delivery contract](operations.md#delivery-contract). `jobs/claim` vẫn giữ nguyên và trả 404 khi không có job.

## Giới hạn

- Mỗi `ActivateJobs` chỉ nhận một loại worker. Không có streaming job, worker cần gọi lại sau mỗi lần trả về.
- Lease cố định 30 giây và chưa cấu hình được theo task.
- Engine không giới hạn số kết nối long-poll. Đặt giới hạn ở reverse proxy.
- Chưa có token riêng cho worker ngoài OIDC.
