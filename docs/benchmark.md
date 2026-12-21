# Kế hoạch đo hiệu năng thực tế · chờ duyệt

Đã chạy smoke test cục bộ cho Phase 5.19. Các ngưỡng tải sâu vẫn là giả thuyết kỹ thuật chờ duyệt.

Xem [kiểm chứng sau PR #1](pr1-check.md) cho bài đo HTTP có ghi PostgreSQL và kiểm tra sau khi khởi động lại.

## Đo thử cục bộ

Chạy ở thư mục gốc. Hai lệnh Python cần engine dev tại 127.0.0.1 cổng 8788 và tenant demo. Lệnh preview chỉ gửi định nghĩa tổng hợp, không deploy hay ghi instance.

```sh
git rev-parse HEAD
go version
go test -run '^$' -bench ReviewCompile -benchtime=10x -benchmem ./engine
python3 scripts/pilot.py check --dev
python3 scripts/pilot.py preview --dev --requests 20 --concurrency 1
```

Số đo tham khảo trong workspace phát triển Phase 5.19, Linux amd64, Xeon Platinum 8573C, Go 1.24.6, GOMAXPROCS 5. Quy trình gồm một human task và end, compiler thêm start. Một lần thử ngắn trên máy dùng chung.

| Bài thử | Kết quả |
| --- | --- |
| Compile YAML trong Go, 10 vòng | 130 µs/op, 20.119 B/op, 186 allocs/op |
| HTTP JSON, 1 warm-up rồi 20 yêu cầu tuần tự | 20/20 đúng, p50 1,140 ms, p95 1,707 ms, p99 3,730 ms |

Client mở kết nối mới mỗi lần, kiểm tra Process và thứ tự bước, tính percentile theo nearest rank trên các lần thành công. Với 20 mẫu p99 chính là giá trị lớn nhất. Một lỗi cũng làm script trả mã khác 0. Các số trên chưa đo ghi bền, worker, recovery hay số quy trình hoàn tất mỗi giây.

## Trước pilot production

- Dùng `python3 scripts/pilot.py check --origin https://workflow.example.org` với địa chỉ thật, bỏ cờ dev. Script yêu cầu GET /healthz trả 200 ok, /readyz trả 200 ready và /api/v1/tenants trả 401 khi thiếu token. Readiness kiểm tra trong 2 giây khả năng truy vấn, bảng cần thiết, trạng thái primary và chế độ ghi. Nó chưa thử INSERT hoặc kiểm tra worker.
- Tắt ORVEX_DEV, cấu hình TLS, issuer, audience, xác minh token sai tenant bị từ chối và designer không thể promote production. Để thử preview trên staging, đặt ORVEX_TOKEN có quyền designer qua secret manager và thêm `--tenant`. Không đưa token vào log.
- Sao lưu PostgreSQL rồi khôi phục trên DB tách biệt theo [Operations](operations.md). Đối soát instance, job, lịch sử phát hành và phiên bản đang trỏ tới. Ghi RPO/RTO đo được. Thử dừng engine giữa hai bước và kiểm tra tính idempotent của worker.
- Kiểm tra cảnh báo hàng đợi, lỗi worker, kết nối DB và dung lượng đĩa. Chạy Verify trên fixture thật đã ẩn danh. Thử promote và rollback theo [hướng dẫn phát hành](releases.md). Nếu có sai lệch dữ liệu hoặc quyền truy cập, dừng rollout. Chỉ chốt SLO sau khi duyệt và chạy bài tải tương ứng.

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

## 5.20 và 5.23 · Đo luồng ghi bền

Chỉ chạy trên tenant thử nghiệm được phép ghi. Mỗi lần tạo một phiên bản LoadApproval và giữ lại dữ liệu để đối soát. Script yêu cầu quyền designer, starter, approver và operator. Khởi động [playground](alpha.md) rồi chạy thử tối thiểu.

```sh
python3 -B scripts/load.py --disposable --count 5 --rate 2 --concurrency 2 > load.json
```

Bộ phát tải open-loop lên lịch theo đồng hồ monotonic, không chờ yêu cầu trước hoàn tất. Mỗi instance có business key riêng, payload chuỗi 1 KiB, một human task do client hoàn thành ngay. Khi hết slot, ghi nhận dropped. Đo độ trễ từ lúc lên lịch tới ACK complete, tách lag phía client và thời gian start. Sau cửa sổ đo, kiểm tra đúng hai revision, business key, version, trạng thái cuối và biến approved. Không tự retry. Lệnh trả mã lỗi khi có bất kỳ instance nào bị bỏ hoặc chưa đối soát được. JSON giữ từng key và ID đã nhận để tra cứu thêm sau lỗi mạng. Với timeout, đối soát thêm theo business key trên DB trước khi kết luận mất dữ liệu.

Kết quả smoke local ban đầu trên Linux amd64, PostgreSQL cùng máy, dev, bật ghi output. 5/5 hoàn tất và khớp lịch sử, 0 dropped. Trung vị từ lịch gửi tới ACK là 31,067 ms. Mức lớn nhất 51,885 ms. Mẫu rất nhỏ, chưa dùng để chốt SLO, sizing, hoặc so sánh throughput với engine khác.

Trước khi tăng tải cần duyệt môi trường và thời lượng. Dùng --origin HTTPS, --tenant riêng và truyền ORVEX_TOKEN từ secret manager. Ghi cả commit, cấu hình DB, giới hạn máy và cờ capture. Script giới hạn 100.000 instance, 500 lượt mỗi giây và 128 slot mỗi lần. Giai đoạn tiếp theo chạy nhiều mức tải trên hai máy, thêm worker thật, kiểm tra ledger tác động bên ngoài, timer và backlog theo ma trận ở trên. Đối soát sau tải có thể tạo nhiều lượt đọc riêng.

Lần lặp riêng trong [Docker Compose](results/alpha-load.json) dùng mã engine tại commit 1767c7e, PostgreSQL 17.12, loopback và cùng tham số. Có 5/5 ca khớp, trung vị 38,558 ms và tối đa 66,649 ms. Không gộp hai mẫu. Trường verified_per_second dùng khoảng từ khi bắt đầu lập lịch tới ACK cuối, nên với 5 lượt có thể cao hơn tốc độ gửi đặt trước. Không dùng trường này làm giới hạn công suất.
