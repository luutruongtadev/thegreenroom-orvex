# Orvex Spring 0.2.0 · J2–J8

[Bản 0.2.0 đã phát hành](https://github.com/luutruongtadev/thegreenroom-orvex/releases/tag/spring-boot-starter-v0.2.0) dùng Spring Boot 3.5.12 và Java 17 trở lên. [Bản 0.1.0](spring-boot.md) vẫn có thể dùng với API lập trình trực tiếp. Hai gói Maven của 0.2.0 nằm trong cùng ZIP. Xem [workflow](../.github/workflows/spring-starter.yml) để biết trạng thái build. Chưa công bố 0.2.0 lên Maven Central.

| Giai đoạn          | Cách kiểm tra                                                                                                                                                               |
| ------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| J2 · Annotation    | [JpaTest](../sdk/spring-boot/consumer/src/test/java/demo/JpaTest.java) đọc ID sau khi lưu và lấy input từ tham số hàm                                                       |
| J3 · JUnit         | [ScenarioTest](../sdk/spring-boot/consumer/src/test/java/demo/ScenarioTest.java) dùng CLI và đồng hồ ảo, không cần database                                                 |
| J4 · JPA và worker | [DrainTest](../sdk/spring-boot/consumer/src/test/java/demo/DrainTest.java) giữ đồng thời hai job và đóng worker trong lúc xử lý                                             |
| J5 · Khôi phục     | [DeliveryTest](../sdk/spring-boot/consumer/src/test/java/demo/DeliveryTest.java) và [probe.py](../scripts/spring/probe.py) kiểm tra mất phản hồi, lease cũ và khởi động lại |
| J6 · Đo thử        | [Số liệu từng lượt](results/spring-probe.json) cho quy trình hai sự kiện                                                                                                    |
| J7 · Camunda 7     | [Chuyển thư mục](../scripts/spring/migrate.py) và [kiểm tra theo đường đi thật](../scripts/spring/test_migration.py)                                                        |
| J8 · Phân phối     | CI tạo gói Maven, kiểm tra trên hai JDK. Central cần chủ namespace ký và duyệt                                                                                              |

## Cài từ source

Để build đúng 0.2.0, dùng tag `spring-boot-starter-v0.2.0`. Nhánh main hiện ở 1.3.0 với [tích hợp mới](engine-lab.md), phát hành cùng tag `orvex-v1.3.0` với mọi sản phẩm khác ([sản phẩm và phát hành](products.md)). Chạy tại gốc repo với Go, Maven và JDK. Có thể dùng một Orvex CLI tương thích đã cài đặt bằng cách đặt `ORVEX_CLI`.

```bash
go build -o orvex ./cmd/orvex
export ORVEX_CLI="$PWD/orvex"
mvn -B -f sdk/spring-boot/pom.xml clean install
mvn -B -f sdk/spring-boot/test-kit/pom.xml clean install
sdk/spring-boot/bundle.sh
mvn -B -f sdk/spring-boot/consumer/pom.xml -Dtest=ScenarioTest test
```

Hoặc tải artifact `spring-maven` từ GitHub Actions, mở lớp ZIP ngoài rồi chạy trong thư mục giải nén.

```bash
sha256sum -c orvex-spring-boot-starter-0.2.0.zip.sha256
unzip -n orvex-spring-boot-starter-0.2.0.zip -d "$HOME/.m2/repository"
```

Ứng dụng chỉ cần kiểm tra BPMN có thể dùng riêng dependency thứ hai với JUnit Jupiter. Gói test gọi CLI theo đường dẫn trong `-Dorvex.cli`, rồi tới `ORVEX_CLI`, cuối cùng là `orvex` trên PATH. ZIP không chứa binary Go.

```xml
<dependency>
  <groupId>io.github.luutruongtadev</groupId>
  <artifactId>orvex-spring-boot-starter</artifactId>
  <version>0.2.0</version>
</dependency>
<dependency>
  <groupId>io.github.luutruongtadev</groupId>
  <artifactId>orvex-spring-boot-starter-test</artifactId>
  <version>0.2.0</version>
  <scope>test</scope>
</dependency>
```

## Ghi đơn hàng và lệnh trong cùng transaction

Giữ cấu hình DataSource, migration `orvex.sql` và endpoint theo [hướng dẫn Starter](spring-boot.md). Nếu ứng dụng dùng JPA, thêm `spring-boot-starter-data-jpa` vào ứng dụng. Starter dùng `PlatformTransactionManager` của Spring. Cần một transaction manager mặc định và cùng DataSource cho Hibernate, JdbcTemplate và các bảng Outbox, Inbox.

```java
@Transactional
@OrvexProcess(process = "Order", businessKey = "#result.id", variables = "#p1")
public Sale submit(String id, Map<String, Integer> input) {
    Sale sale = new Sale();
    sale.id = id;
    sale.amount = input.get("amount");
    entityManager.persist(sale);
    return sale;
}

@OrvexWorker(type = "charge", concurrency = 2)
public Map<String, Boolean> charge(OrvexJob job, @OrvexVariable("amount") int amount) {
    paymentService.chargeOnce(job.key(), amount);
    return Map.of("paid", true);
}
```

- Đặt `orvex.versions.Order=19` với version thật đã deploy hoặc ghi trực tiếp `version = 19` trong annotation. Thiếu version sẽ bị từ chối trước khi gọi hàm.
- Gọi public method qua Spring proxy, bật AOP. Tránh self-invocation, hàm final, chạy bất đồng bộ, transaction riêng và nhiều DataSource. Advice mở transaction REQUIRED hoặc tham gia transaction hiện có. Khi có lỗi, transaction rollback cả phần đã flush.
- Các biểu thức dùng Spring read-only data binding với `#p0`, `#p1`, `#result`. Mặc định lấy toàn bộ kết quả làm variables. Nên chỉ định DTO hoặc map giới hạn field để tránh lưu dữ liệu nhạy cảm và quan hệ lazy. Mặc định request key là `process/businessKey`. Có thể ghi đè bằng `requestKey`. Việc gọi API bên ngoài vẫn cần khóa chống trùng riêng.
- Mỗi loại worker có 1–64 luồng xử lý, mặc định 1. Chọn số luồng theo khả năng của connection pool và dịch vụ đích. Khi Spring đóng context, worker dừng polling, giữ heartbeat trong lúc chờ các việc đang chạy, tối đa `orvex.shutdown-seconds` (mặc định 30). Hết hạn, Java gửi interrupt. Handler cần tôn trọng interrupt và tự đặt timeout.

## Kiểm tra workflow mà không chạy engine

```java
@OrvexTest
class ApprovalTest {
    @Test
    void largeOrder(OrvexScenario flow) {
        flow.start(Path.of("examples/verify/camunda7/mapped.bpmn"))
            .variable("amount", 25_000_000)
            .assertWaitingAt("Manager")
            .complete("Manager")
            .assertCompleted();
    }
}
```

Mỗi assertion chạy lại mô hình từ đầu bằng `orvex run`. `assertWaitingAt` yêu cầu Verify dừng tại node và kiểm tra có đi qua đó. `complete` đặt output giả cho lần mô phỏng tiếp theo. Cơ chế này kiểm tra đường đi theo mô hình. Để kiểm tra hợp đồng worker, cần khai báo mock theo tên worker và kiểu output như trong ScenarioTest. SDK hiện chưa phân biệt từng lần lặp của cùng một mock. Dùng suite JSON khi cần `visits`, DMN hoặc các policy phức tạp.

## Thử lỗi trên database dùng một lần

Chỉ dùng database trống dành riêng cho thử nghiệm. Ví dụ tạo database như [hướng dẫn dev](spring-boot.md). Đặt `DATABASE_URL` cho engine và `TEST_JDBC`, `TEST_PASSWORD` cho ứng dụng kiểm thử. Test dùng cùng database để chủ động làm lease hết hạn và đối soát kết quả. Production có thể tách database engine khỏi database ứng dụng.

```bash
python3 scripts/spring/probe.py "$ORVEX_CLI"
mvn -B -f sdk/spring-boot/consumer/pom.xml -Dorvex.local-binary="$ORVEX_CLI" clean verify
```

Probe chỉ dừng tiến trình do nó tự tạo. Lần đầu dừng sau claim, đợi engine giao lại cùng khóa bằng lease mới, kiểm tra lease cũ bị từ chối. Lần sau dừng sau complete, xác nhận trạng thái completed và request key vẫn trả đúng ID. Chưa kiểm tra PostgreSQL failover, mất điện toàn máy hoặc network partition kéo dài.

## Đo thử trên Linux

Dùng JDK 21 cho Zeebe test engine. Chạy lần lượt trên cùng máy. Mô hình [Instant](../scripts/spring/instant.bpmn) chỉ có start và end. Mỗi cấu hình khởi động nóng 5 lượt rồi đo 30 lượt tuần tự, không có worker. Bảng dưới là một lần chạy cục bộ với engine tại `502c75f`, PostgreSQL 19 và JDK 21. [Dữ liệu gốc](results/spring-probe.json) chứa cả thời gian CPU và RSS cực đại của từng process.

| Cấu hình                                    | P50 (ms) | P95 (ms) | P99 (ms) |
| ------------------------------------------- | -------: | -------: | -------: |
| Orvex qua HTTP, PostgreSQL riêng            |    6,491 |   12,265 |   21,598 |
| Camunda 7.24 nhúng, H2 memory, history full |    9,386 |   28,524 |   59,225 |
| Zeebe 8.7 test engine, withResult           |   13,205 |   21,535 |   25,884 |

Các cấu hình khác nhau về giao thức, lưu trữ, độ bền và chi phí JVM. RSS gồm startup của process được đo, không tính PostgreSQL riêng. Với 30 mẫu, P99 là giá trị lớn nhất. Chỉ dùng để kiểm tra công cụ đo. Trước khi so sánh năng lực production cần thống nhất tài nguyên, chế độ HA, workload, lịch sử và thời gian warmup. Chưa chạy tải sâu.

```bash
for v in 7 8; do
  mvn -f examples/verify/camunda$v/pom.xml dependency:build-classpath -Dmdep.outputFile="$PWD/c$v.cp"
done
python3 scripts/spring/probe.py "$ORVEX_CLI" --classpath c7.cp c8.cp
```

## Chuyển model Camunda 7 theo lô

Đặt từng file `name.bpmn` cạnh `name.suite.json`. Chỉ dùng nguồn tin cậy. Chạy `python3 scripts/spring/migrate.py source-folder new-output-folder`. Đích phải nằm ngoài nguồn và chưa tồn tại. Mỗi model có báo cáo gốc, bản BPMN đề xuất và nếu biên dịch được thì có quy trình JSON, suite mẫu, báo cáo Verify và JUnit. Script không deploy, không chuyển instance đang chạy.

Để đối chiếu với Camunda 7 thật, ví dụ dưới dùng runner H2 cho quy trình đồng bộ chỉ có một human task mỗi lần. Chỉ chạy BPMN đã kiểm tra trong môi trường cô lập vì delegate có thể thực thi code. Dùng classpath từ bước trên.

```bash
mkdir c7-source
cp examples/verify/camunda7/order.bpmn c7-source/
java -cp "$(cat c7.cp)" examples/verify/camunda7/Reference.java \
  c7-source/order.bpmn examples/verify/camunda7/suite.json c7-source/order.suite.json
python3 scripts/spring/migrate.py c7-source c7-output
```

[Ba đường đi đã ghi từ Camunda 7](../scripts/spring/order.suite.json) cho thấy đơn 9.999.999 và 10.000.000 bỏ qua Manager, còn đơn 10.000.001 cần duyệt. Chỉ phép so sánh JUEL đơn giản giữa biến khai báo `int` với số nguyên được đề xuất đổi sang CEL. Xem lại mọi thay đổi trong index, đặc biệt là kiểu dữ liệu và metadata Camunda. Trạng thái `candidate-tested` chỉ xác nhận suite chạy qua trên BPMN đề xuất và JSON. Thiếu kỳ vọng lấy từ engine gốc thì chưa có bằng chứng tương đương Camunda. `blocked`, `invalid-input`, `failed` và `needs-suite` làm lệnh trả mã khác 0.

## Phát hành

CI dùng ZIP từ job build trên hai runner Maven sạch. Java 17 kiểm tra engine từ xa, Java 21 kiểm tra local binary. Tag Starter chỉ phát hành sau khi cả hai qua. Xem [quy trình Central](spring-boot.md#ci-và-phát-hành) để ký hai dependency và gửi duyệt. Chạy thử GitHub Actions không tự cấp quyền Maven Central.
