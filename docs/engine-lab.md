# Kiểm chứng Orvex · 5.30–5.34

[Hướng dẫn tích hợp bằng tiếng Anh](integration-guide.md) · [Spring 0.2.0](spring-roadmap.md) · [React SDK](../sdk/react/README.md)

## 5.30 · Performance Lab

Chỉ chạy trên hạ tầng dành riêng cho test. Lệnh tạo deployment và instance thật. Các instance chờ, lịch sử và receipt vẫn còn sau khi đo. Tránh dùng tenant sản xuất, kể cả khi chỉ chạy một lần. Máy chạy CLI cần Python 3.10+.

```bash
go build -o orvex ./cmd/orvex
# Terminal 1, DATABASE_URL trỏ tới PostgreSQL thử nghiệm rỗng
ORVEX_DEV=1 ORVEX_DEV_TENANT=bench ORVEX_NO_DEMO=1 ./orvex engine
# Terminal 2
./orvex bench compare --scenario parallel --concurrency 2 --count 10 --out parallel
./orvex bench compare --scenario payload --payload-bytes 10240 --count 10 --out payload
```

Mở `parallel.html` để xem biểu đồ và phân vị. Dùng JSON cho CI. Mã thoát khác 0 nếu không kết nối được, không có mẫu thành công, gặp lỗi, ID trùng hay đối soát thất bại. Mỗi luồng gửi yêu cầu kế tiếp khi hoàn tất lượt trước. `--duration 10m` hoặc `--duration 24h` giới hạn thời gian nhận việc mới. Nếu đặt cả `--count` và thời gian, lệnh dừng nhận việc khi đạt một trong hai. Mặc định chạy 10 lượt nếu không có cả hai.

| Bài | Giá trị --scenario | Đo gì                                                        |
| --- | ------------------ | ------------------------------------------------------------ |
| B1  | instant            | Tạo và xác nhận kết thúc                                     |
| B2  | sequence           | Claim và complete 10 service task, kiểm tra số bước          |
| B3  | parallel           | 5 nhánh gateway rồi join, không có 5 worker chạy đồng thời   |
| B4  | human              | Thời gian ghi tới trạng thái chờ người duyệt                 |
| B5  | timer              | Ghi timer 86.400 giây, không đo sai số khi timer nổ          |
| B6  | message            | Nhận message có correlation key riêng, kiểm tra ID           |
| B7  | loop               | Complete 100 lượt trước khi thoát vòng lặp                   |
| B8  | payload            | Thay đổi kích thước biến bằng --payload-bytes                |
| B9  | restart            | Ghi các instance chờ, gọi --restart-hook rồi đọc lại từng ID |
| B10 | soak               | Lặp B1 theo thời gian, tự theo dõi xu hướng bộ nhớ bên ngoài |

Kiểm tra nhanh cục bộ đã qua cả 10 kịch bản, mỗi kịch bản 2 instance. B9 chạy riêng cũng đối soát đúng 10/10 instance sau restart. CPU và I/O đo tới trước lúc dừng engine.

B9 yêu cầu đường dẫn tới một executable do người vận hành kiểm soát. Hook phải khởi động lại đúng engine thử nghiệm và chờ sẵn sàng trong 120 giây. Công cụ không tự tìm và dừng service trên máy. Với B4 và B5, có thể tăng dần `--count` đến 100000 sau khi tính dung lượng database. Với B10, đặt cả ngân sách instance. Bộ tạo tải lưu một ID và một mẫu mỗi lượt trong RAM, đối soát cuối bài cần thêm một GET mỗi instance Orvex. Không dùng RSS của bộ tạo tải để kết luận engine bị rò bộ nhớ.

### Đối chiếu API

```bash
export ORVEX_BENCH_URL=http://127.0.0.1:8788/api/v1/tenants/bench
export CAMUNDA7_BENCH_URL=http://127.0.0.1:8080/engine-rest
export FLOWABLE_BENCH_URL=http://127.0.0.1:8081/flowable-rest/service
export ZEEBE_BENCH_URL=http://127.0.0.1:8082/v2
export CAMUNDA7_BENCH_PROCESS=Instant FLOWABLE_BENCH_PROCESS=Instant ZEEBE_BENCH_PROCESS=Instant
./orvex bench compare --engines orvex,camunda7,zeebe,flowable --scenario instant --count 30 --out comparison
```

Ba adapter ngoài yêu cầu deploy sẵn model tương đương. Dùng [Instant](../scripts/spring/instant.bpmn) cho B1, B8 và B10. B3 yêu cầu model song song tương đương và đổi các biến PROCESS. Các bài còn lại chỉ dành cho Orvex. Với Camunda 8 cần Orchestration Cluster REST API hỗ trợ `awaitCompletion`. Không trỏ vào cổng gRPC. Hai REST adapter C7 và Flowable yêu cầu phản hồi có `ended=true`. Mỗi adapter ngoài kiểm tra kết quả API và ID trùng, chưa đọc lại lịch sử nên `reconciliation_failures` là null. Orvex gửi lệnh có khóa chống trùng và đọc lại instance ngay trong phép đo. Không xem sự chênh lệch số lượt gọi API là khác biệt giữa hai ngôn ngữ lập trình.

Biến môi trường dùng tiền tố `ORVEX_BENCH_`, `CAMUNDA7_BENCH_`, `FLOWABLE_BENCH_` hoặc `ZEEBE_BENCH_`.

- `AUTH` là toàn bộ header Authorization, ví dụ Bearer và token. Dùng HTTPS khi ra ngoài loopback.
- `PID` kích hoạt đọc CPU, đỉnh RSS từ lúc process khởi động và byte I/O trên Linux. Trường thiếu quyền đọc sẽ không có trong báo cáo.
- `DB` là DSN PostgreSQL thử nghiệm. Số giao dịch lấy theo chênh lệch pg_stat_database, gồm lưu lượng nền, có độ trễ và không tách riêng từng tenant.
- `HOURLY_COST` là chi phí toàn cấu hình mỗi giờ theo cùng đơn vị tiền. Chi phí một triệu lượt bằng giá giờ nhân một triệu, chia cho 3.600 và số lượt xác nhận mỗi giây. Thiếu giá thì để trống. Phải cộng cả database, ổ đĩa, mạng và replica khi nhập giá.

### So sánh cục bộ có thể chạy lại

Dùng Linux và JDK 21. Cấu hình `DATABASE_URL` cho PostgreSQL rỗng, rồi tạo hai classpath theo [hướng dẫn](spring-roadmap.md#đo-thử-trên-linux) và classpath thứ ba như sau.

```bash
mvn -f examples/verify/flowable/pom.xml dependency:build-classpath -Dmdep.outputFile="$PWD/flow.cp"
python3 scripts/spring/probe.py "$PWD/orvex" --classpath c7.cp c8.cp --flowable flow.cp > local.json
```

Đây là phép đo độc lập với lệnh so sánh REST. C7 và Flowable dùng H2 nhúng với full history, Zeebe dùng test engine, Orvex dùng HTTP và PostgreSQL riêng. Không cộng RAM/CPU của PostgreSQL vào process Orvex. Chỉ có 5 lượt làm nóng và 30 mẫu tuần tự, P99 là mẫu lớn nhất. Cần chạy cùng hạ tầng, độ bền, số replica, workload, phiên bản và chính sách log trước khi công bố lợi thế chi phí hoặc tốc độ.

[Dữ liệu gốc](results/lab-four.json) đo model Instant chỉ có start và end với binary Orvex từ mã 0589e4c, PostgreSQL 19 và JDK 21. Đơn vị là mili giây.

| Cấu hình                |    p50 |    p95 |    p99 |
| ----------------------- | -----: | -----: | -----: |
| Orvex HTTP + PostgreSQL |  9.671 | 67.307 | 90.719 |
| Camunda 7.24 + H2       |  9.991 | 29.624 | 54.689 |
| Zeebe 8.7 test engine   | 15.425 | 33.005 | 35.217 |
| Flowable 7.2 + H2       |  7.214 | 44.510 | 47.270 |

Ở lần đo này Orvex có p95 cao nhất. Không thể tách tác động của ngôn ngữ khỏi database, giao thức và cấu hình engine. Chưa chạy đối chiếu REST trên các cụm thật, tải 100.000 instance hay thử liên tục 24 giờ.

## 5.31 · Reliability Lab

```bash
python3 scripts/spring/reliability.py "$PWD/orvex" --pending 1000
```

Docker tạo một PostgreSQL 17 mới trên loopback, script tạo hai engine trên cùng tenant và proxy TCP riêng. Kết thúc sẽ dọn container thử nghiệm. Không cần truy cập database đang sử dụng. Kiểm tra mất worker sau claim, lease cũ, engine bị kill, hai replica cùng claim, mất phản hồi complete, message trùng trong TTL, ngắt mạng tới database, restart database và đếm lại các instance chờ. Message ID chỉ chặn trùng trong lúc message còn trong buffer. Thử nghiệm này không chứng minh exactly-once với hệ thống thanh toán bên ngoài.

Kết quả một lần chạy cục bộ với PostgreSQL 17 trong Docker đạt 1.000/1.000 instance chờ sau khi khởi động lại database và ứng dụng. Các kiểm tra lease, hai replica, mất phản hồi, message trùng và gián đoạn mạng đều qua. Kết quả chỉ xác nhận các tình huống đã mô phỏng.

## 5.32 · Cache model đã biên dịch

Engine vẫn đọc definition trong transaction. Cache 64 vị trí được đánh chỉ mục theo SHA-256 của definition đầy đủ, gồm types, format và DMN. Bỏ qua cache khi JSON lớn hơn 128 KiB. Chỉ lưu kết quả biên dịch thành công. Hai model cùng vị trí có thể đẩy nhau ra. Không cache biến, quyền, lease hay trạng thái instance. Chạy lại bằng lệnh sau.

```bash
go test ./engine -run TestCachedProgram -bench 'Benchmark(Cached|Deployment)Program' -benchmem -count 3
```

[Log benchmark](results/program-cache.txt) đo riêng bước lấy chương trình với một model nhỏ. Cache hit khoảng 3–4 microsecond và 592 byte mỗi lượt, biên dịch lại khoảng 0,4–0,6 ms và 87 KB. Không nhân tỷ lệ này với throughput của engine. Chưa thay đổi pool, batch ghi database, timer scheduler hoặc giao thức khi chưa cô lập được chi phí từng phần.

## 5.33 · Spring Enterprise

0.2.0 đã phát hành. Các module mới dùng 0.3.0-SNAPSHOT. Build và cài ba module từ source. Cần Docker để chạy test migration bằng Testcontainers. Với database thử nghiệm riêng có thể đặt TEST_JDBC và TEST_PASSWORD.

```bash
for module in sdk/spring-boot sdk/spring-boot/test-kit sdk/spring-boot/enterprise; do
  mvn -B -f "$module/pom.xml" clean install || exit 1
done
sdk/spring-boot/bundle.sh
```

Thêm dependency `io.github.luutruongtadev:orvex-spring-enterprise:0.3.0-SNAPSHOT`. Đăng ký bean sau trong ứng dụng đã cấu hình OAuth2 client credentials. Với worker nền, dùng AuthorizedClientServiceOAuth2AuthorizedClientManager và một đăng ký service account. Không đặt token tĩnh cùng lúc.

```java
@Bean
OrvexTransport transport(OAuth2AuthorizedClientManager manager, OpenTelemetry telemetry) {
    return new EnterpriseTransport(manager, "orvex", telemetry,
        CircuitBreaker.ofDefaults("orvex"));
}
```

Spring Security cấp token cho mỗi lần gửi. OpenTelemetry tạo client span và truyền context theo propagator của ứng dụng. Resilience4j chặn yêu cầu khi breaker mở. Cấu hình breaker theo loại lỗi nghiệp vụ của ứng dụng. Không tự động lặp lại lệnh không có khóa chống trùng. OAuth2 đã test với client manager giả, chưa chạy với IdP bên ngoài.

Chọn **một** cách migration và tắt Spring SQL init. Flyway dùng `spring.flyway.locations=classpath:orvex/flyway`, Liquibase dùng `spring.liquibase.change-log=classpath:orvex/liquibase/master.yaml`. Cài thư viện tương ứng ở ứng dụng. Kiểm tra trước nếu đã có migration cùng version. [Ứng dụng Boot 4.0.4](../sdk/spring-boot/boot4) dùng starter AspectJ và mapper Jackson 2 riêng để tương thích. Phạm vi smoke test là khởi động context và ghi Outbox. Xem [Spring 0.2.0](spring-roadmap.md) cho semantics và các giới hạn transaction.

## 5.34 · Embed

Xem [React SDK](../sdk/react/README.md) và [ví dụ ERP](../frontend/ERP.tsx). Chạy frontend build trước khi build Go. Mở `/erp?tenant=bench` trên server dev ở trên. New demo request tạo quy trình mua hàng, chuyển sang Operations. Vào Inbox, chọn đúng đơn và Complete task. Quay lại Operations để xem trạng thái. Modeler có thể deploy model thật nếu tài khoản có quyền. Demo dùng cùng origin, token trong bộ nhớ và không tự cấp quyền theo tên người dùng truyền vào. Có thể đổi màu nhấn, tiêu đề và khung ngoài. Giữ watermark BPMN.io theo giấy phép.
