# Kế hoạch đo hiệu năng thực tế · chờ duyệt

Chưa chạy tải. Giai đoạn 1 chỉ kiểm tra chức năng. Mọi ngưỡng bên dưới là giả thuyết kỹ thuật để duyệt trước khi tốn ngân sách.

## Cần duyệt

- Đợt A chỉ đo compiler và HTTP tại máy phát triển. Đợt B dùng máy 4 vCPU, 8 GiB, NVMe cho engine + DB, máy phát tải và worker tách riêng cùng vùng. Chốt nhà cung cấp, giới hạn giờ và ngân sách trước khi thuê.
- Đợt C so sánh riêng triển khai HA cùng RPO, replication và mức chịu lỗi. Chỉ thực hiện sau khi runtime có recovery và đã kiểm tra quyền benchmark, công bố của từng sản phẩm.
- Duyệt bộ BPMN, payload, thời gian giữ dữ liệu, SLO và mức tải. Dùng dữ liệu tổng hợp theo phân bố hồ sơ thực, loại bỏ thông tin khách hàng. Đợt đầu dùng AI mock.

## Ma trận

| Đợt | Thử nghiệm | Phép đo |
|---|---|---|
| A · phiên bản hiện tại | Sinh đồ thị chuỗi và fork/join 10, 100, 1.000 bước. Đo Go Compile riêng rồi POST Gin qua loopback, concurrency 1/8/32. Có file lỗi cuối luồng | ns/op, B/op, allocs/op, RSS, p50/p95/p99, HTTP lỗi, số node đúng |
| B1 · sau persistence | 1 task, 10 task, duyệt hóa đơn chờ người, song song 5 nhánh. Tạo sẵn 10k rồi 100k instance chờ, thêm 1 triệu khi đủ disk | root hoàn thành/s, node/s, độ trễ từ start đến end, CPU, RAM, WAL, IOPS, lock, hàng đợi |
| B2 · sau worker | Giữ payload 1/10/100 KiB, mock 0/50/500 ms. Thay lần lượt REST JSON, unary gRPC, stream, batch 1/10/50. Giữ concurrency và pooling ngang nhau | thời gian từ job sẵn sàng đến worker nhận, từ complete đến commit, bytes/job, retry, p99 |
| B3 · phục hồi | Dừng worker sau side effect trước ACK, restart engine khi chờ, rớt kết nối DB, callback trùng, timer cùng hạn, tải lệch một instance | thời gian phục hồi, job kẹt, tác dụng phụ trùng, sai trạng thái và timer trễ |
| C · vận hành | Lịch sử 1/30/90 ngày, dashboard lọc theo key và thống kê rộng trong lúc ghi. Restore vào DB sạch. Chạy bền 72h nếu được duyệt | query lag, RSS theo thời gian, backup/restore, backlog, chi phí trên 1 triệu root hoàn thành |

## Quy trình lặp lại

1. Ghi commit, Go, Gin, phiên bản đối thủ, flags, OS, CPU và giới hạn container, loại disk, RTT, PostgreSQL, fsync, isolation, index, retention, số worker, seed, checksum fixture. Giữ cùng nghiệp vụ, audit, durability và dữ liệu khởi tạo. Kiểm tra kết quả trước khi đo.
2. Đợt A dùng Go benchmark với benchmem và bộ phát HTTP. B và C dùng bộ phát tải open-loop, ghi cả yêu cầu đến muộn và bị bỏ. Tăng 5 → 20 → 50 → 100 → 200 → 500 root/s theo khả năng máy. Ramp tuần tự, warm-up 2 phút, đo 10 phút mỗi mức, lặp 3 lần với snapshot sạch. Đo cold start riêng.
3. Đo end-to-end bằng monotonic clock bên phát. Đồng bộ clock khi đo xuyên máy và ghi sai số. Tách thời gian chờ người, model và API ngoài. Báo cả tốc độ gửi, nhận và hoàn thành. Dừng tăng tải nếu lỗi >1%, backlog tăng liên tục 3 phút, disk trống <20% hoặc chạm ngân sách. Sai lệch dữ liệu dừng ngay.
4. Đối soát mỗi business key, token sau join, job terminal và sổ mock side effect. Yêu cầu 0 mất instance đã ACK, 0 side effect trùng trong mock có idempotency. Đo riêng duplicate delivery. Để queue xả hết rồi đối soát.
5. Lưu cấu hình, script, histogram, CSV và profile pprof theo commit. Báo trung vị và khoảng dao động qua các lần lặp. Chi phí/triệu = tổng chi phí phân bổ cho thời gian đo × 1.000.000 / số root hoàn tất. Liệt kê riêng VM, DB, backup, license, nhân công và token.

## Mốc tham chiếu và mục tiêu

Camunda 8.10 công bố tải bền 1 root/s sinh 50 tiến trình con, tổng 51 instance/s, 560 flow node/s và 100 task/s với payload khoảng 11 KB. Truy vấn khả dụng dưới 5 giây. Mức stress 300 PI/s dùng sơ đồ đơn giản khác. Bài RDBMS ghi khoảng 70% tốc độ ghi secondary storage so với Elasticsearch/OpenSearch trong điều kiện thử của họ. Các số này không quy đổi trực tiếp thành root/s của Orvex. [Sizing](https://docs.camunda.io/docs/components/best-practices/architecture/sizing-self-managed/) · [RDBMS](https://docs.camunda.io/docs/self-managed/concepts/secondary-storage/rdbms-benchmark-results/)

Mốc thử B1 riêng cho sơ đồ 1 task, 1 KiB, mock tức thì là 100 root/s, lỗi <0,1%, backlog ổn định và API đọc primary p95 <50 ms. Mốc B2 là dispatch p95 <100 ms. Đo RSS engine rảnh dưới 150 MiB và startup dưới 2 giây khi DB đã sẵn sàng. Các ý tưởng 500 root/s, 2.000 job/s, 1.000 worker và 1 triệu instance chờ là các bài thử độc lập về sau.
