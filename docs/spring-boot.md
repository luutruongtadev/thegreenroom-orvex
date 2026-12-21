# Orvex Spring Boot Starter 0.1.0

Xem [hướng dẫn cài bản phát hành 0.2.0](spring-roadmap.md) cho Starter Test, JPA và worker song song. Các lệnh cài gói 0.1.0 bên dưới dùng source cùng tag.

Dùng cho ứng dụng Spring Boot 3.5 có một PostgreSQL DataSource và Spring JDBC. CI kiểm tra Java 17 và 21 với Spring Boot 3.5.12, PostgreSQL 16. Engine Go chạy riêng. Ứng dụng có thể dùng database khác với engine.

## Cài dependency

Dùng engine từ [cùng tag](https://github.com/luutruongtadev/thegreenroom-orvex/tree/spring-boot-starter-v0.1.0) hoặc bản tương thích có `POST /commands/start` và trường `IdempotencyKey` trong `POST /jobs/activate`. Nâng cấp engine trước khi bật worker Java. Nếu build từ source, chạy `go build -o orvex ./cmd/orvex` tại gốc repo. Xem [hướng dẫn nền tảng](platform.md) để cấu hình OIDC.

[Tải gói Maven](https://github.com/luutruongtadev/thegreenroom-orvex/releases/tag/spring-boot-starter-v0.1.0) hoặc cài từ source bằng `mvn -f sdk/spring-boot/pom.xml clean install`. Gói phát hành chứa POM, JAR, source, Javadoc và checksum theo cấu trúc Maven. Dùng Maven Central cho các thư viện phụ thuộc. Cho đến khi tọa độ Orvex được công bố trên Central, cài gói vào kho cục bộ hoặc đưa vào Nexus/Artifactory của công ty.

```bash
set -eu
url=https://github.com/luutruongtadev/thegreenroom-orvex/releases/download/spring-boot-starter-v0.1.0
file=orvex-spring-boot-starter-0.1.0.zip
curl -fLO "$url/$file"
curl -fLO "$url/$file.sha256"
sha256sum -c "$file.sha256"
unzip -n "$file" -d "$HOME/.m2/repository"
```

Thêm vào `dependencies` của dự án Spring Boot dùng Maven.

```xml
<dependency>
  <groupId>io.github.luutruongtadev</groupId>
  <artifactId>orvex-spring-boot-starter</artifactId>
  <version>0.1.0</version>
</dependency>
```

Gradle dùng `repositories { mavenLocal(); mavenCentral() }` và `implementation("io.github.luutruongtadev:orvex-spring-boot-starter:0.1.0")`.

## Chạy thử với PostgreSQL rỗng

Ví dụ dưới đây dùng database thử nghiệm riêng. Test tạo bảng, chủ động làm hết hạn lease và đọc bảng engine để kiểm chứng. Tuyệt đối tránh trỏ vào database dùng chung. Ứng dụng thực chỉ cần các bảng trong schema `orvex` của ứng dụng.

```bash
# Từ thư mục gốc repo sau khi cài dependency
go build -o orvex ./cmd/orvex
export TEST_PASSWORD=local-dev
docker run --rm -d --name orvex-spring-demo -p 127.0.0.1:55441:5432 -e POSTGRES_PASSWORD="$TEST_PASSWORD" postgres:16
until docker exec orvex-spring-demo pg_isready -U postgres; do sleep 1; done
export DATABASE_URL="postgres://postgres:$TEST_PASSWORD@127.0.0.1:55441/postgres?sslmode=disable"
mvn -f sdk/spring-boot/consumer/pom.xml -Dorvex.local-binary="$PWD/orvex" clean verify
docker stop orvex-spring-demo
```

`orvex.local-binary` chỉ dành cho máy phát triển. Phải dùng đường dẫn tuyệt đối, URL `http://127.0.0.1:port`, token trống và `DATABASE_URL` riêng cho engine. Spring chạy tiến trình con với toàn quyền dev, tắt gRPC, chờ endpoint sẵn sàng rồi đóng tiến trình khi context đóng. Bỏ thuộc tính này để kết nối engine đã chạy. Xem [ứng dụng kiểm thử độc lập](../sdk/spring-boot/consumer).

## Tích hợp vào ứng dụng

Cài [orvex.sql](../sdk/spring-boot/src/main/resources/orvex.sql) bằng công cụ migration của ứng dụng. Dev có thể dùng `spring.sql.init.mode=always` và `spring.sql.init.schema-locations=classpath:orvex.sql`. Cấu hình DataSource của ứng dụng như bình thường.

```yaml
orvex:
  enabled: true
  url: https://workflow.example.org
  tenant: acme
  token: ${ORVEX_TOKEN}
  publishing: true
  workers: true
  poll-millis: 1000
  max-attempts: 8
```

Cấp quyền `starter` cho publisher, `worker` cho tiến trình nhận việc và `designer` cho người deploy. Có thể tách thành nhiều ứng dụng bằng hai cờ `publishing` và `workers`. Dùng HTTPS và giữ token ngoài source. Starter đọc token khi khởi động. Phải khởi động lại khi thay token.

Dùng model [order.bpmn](../sdk/spring-boot/consumer/src/test/resources/order.bpmn). Tại bước triển khai, gọi `client.deploy(new ClassPathResource("order.bpmn"), Map.of("amount","int","paid","bool"))` rồi lưu `version()` trả về. Với dev có thể dùng `orvex.deploy[0]=classpath:order.bpmn`, `orvex.types.amount=int`, `orvex.types.paid=bool`. Mỗi lần khởi động có thể tạo version mới. Không bật tự deploy trên từng replica production.

Ví dụ dùng các lớp trong `io.orvex.spring`. Phương thức `submit` phải được gọi qua Spring bean để `@Transactional` có hiệu lực. Bảng `orders` thuộc ứng dụng.

```java
@Service
class Orders {
  private final JdbcTemplate db;
  private final OrvexOutbox outbox;

  Orders(JdbcTemplate db, OrvexOutbox outbox) {
    this.db = db;
    this.outbox = outbox;
  }

  @Transactional
  public void submit(String id, int amount, long version) {
    db.update("insert into orders(id, amount) values (?, ?)", id, amount);
    outbox.enqueue("order-created/" + id, "Order", version, id, Map.of("amount", amount));
  }

  @OrvexWorker(type = "charge")
  public Map<String, Boolean> charge(OrvexJob job, @OrvexVariable("amount") int amount) {
    int rows = db.update("update orders set paid=true where id=? and amount=?",
                         job.businessKey(), amount);
    if (rows != 1) throw new IllegalStateException("Order mismatch");
    return Map.of("paid", true);
  }
}
```

Worker nhận tham số DTO cho toàn bộ input, `@OrvexVariable` cho từng biến và `OrvexJob` cho thông tin công việc. Mỗi loại việc dùng một phương thức public đồng bộ trên singleton Spring. Trả DTO, map hoặc void. Dùng cùng DataSource, transaction JDBC mặc định. Không tách giao dịch bằng `REQUIRES_NEW`, tự commit hoặc chạy bất đồng bộ. Mỗi tiến trình xử lý tuần tự các loại việc. Tăng replica nếu cần thêm worker.

## Đảm bảo, giới hạn và xử lý lỗi

- Lệnh start được ghi cùng transaction với đơn hàng. Publisher lấy tối đa 32 lệnh mỗi lượt bằng `SKIP LOCKED`. Nếu mất publisher, tiến trình khác lấy lại sau 30 giây. Mỗi lần cập nhật kiểm tra mã chủ sở hữu.
- Engine ghi khóa và mã băm payload cùng transaction tạo instance. Gửi lại cùng tenant, khóa và payload trả ID ban đầu. Thay dữ liệu hay version trả HTTP 409. Giữ khóa theo sự kiện nghiệp vụ và version cố định. `businessKey` vẫn phải duy nhất trong tenant và process. `OrvexClient.start` gửi trực tiếp, chỉ dùng khi không cần giao dịch với dữ liệu ứng dụng.
- Lỗi mạng, HTTP 408, 429 và 5xx được thử lại sau 1, 2, 4 giây, tối đa 256 giây giữa hai lần. Mặc định 8 lần. Các 4xx khác vào `DEAD` ngay. Xem `outbox.status(key)`, sửa nguyên nhân rồi gọi `outbox.replay(key)`. Không thay payload của khóa cũ. Kiểm tra instance trước khi phát sự kiện mới.
- Worker gia hạn mỗi 8 giây trên lease 30 giây. Khi handler lỗi, JDBC rollback và worker báo fail. Số lần thử việc do model quy định. Khi commit thành công, Inbox lưu kết quả theo khóa job. Nếu engine chưa nhận complete, lần giao lại dùng lease mới và gửi lại kết quả cũ. Khi hết lượt thử, cần xử lý incident. Vòng lặp tạo khóa mới cho lần vào bước tiếp theo.
- Không có đảm bảo exactly-once cho HTTP, email hay thanh toán ngoài PostgreSQL. Truyền `job.key()` cho dịch vụ ngoài có hỗ trợ idempotency. Lease không thể ngắt một HTTP request đã gửi. Đặt timeout riêng cho từng dịch vụ.
- Khi có Actuator, xem health `orvexOutbox` và gauge `orvex.outbox` theo `state`. Health xuống DOWN nếu có lệnh DEAD. Health này kiểm tra hàng đợi ứng dụng, không xác nhận kết nối engine.
- Không tự xóa outbox, inbox và receipt. Giới hạn quyền truy cập vì dữ liệu JSON có thể nhạy cảm. Chỉ dọn khi hết thời hạn giao lại và đối soát. Triển khai mỗi tenant trong một database hoặc role ứng dụng đáng tin cậy. Cột tenant tự nó không tạo cách ly quyền SQL.

## SQL gateway tùy chọn

Chạy [orvex-gateway.sql](../sdk/spring-boot/src/main/resources/orvex-gateway.sql) bằng chủ schema tin cậy sau migration cơ bản. Script có transaction riêng. Mỗi producer dùng login riêng, không cấp quyền trực tiếp trên bảng hay quyền tạo đối tượng trong schema. Hàm xác định tenant từ `session_user`, kể cả khi dùng `SET ROLE`. Cần publisher đang chạy cho tenant tương ứng.

```sql
INSERT INTO orvex.producers(login, tenant) VALUES ('order_writer', 'acme');
GRANT USAGE ON SCHEMA orvex TO order_writer;
GRANT EXECUTE ON FUNCTION orvex.enqueue_start(text,text,bigint,text,jsonb) TO order_writer;
-- Chạy trong transaction tạo đơn của order_writer. Thay 17 bằng version đã deploy.
SELECT orvex.enqueue_start('order-created/7','Order',17,'7','{"amount":42}'::jsonb);
```

## CI và phát hành

[Workflow](../.github/workflows/spring-starter.yml) chạy unit test, tạo gói, chuyển ZIP sang hai runner mới, kiểm tra checksum, chạy Orvex Verify trên model mẫu và chạy Maven độc lập với engine thật. Verify dùng cùng model ở hai đầu để kiểm tra khả năng mô phỏng. Kiểm tra thay đổi nghiệp vụ cần thêm baseline riêng.

Từ bản 1.3.0, Starter phát hành cùng tag `orvex-vX.Y.Z` và cùng phiên bản với mọi sản phẩm Orvex, trong release chung có cả engine. Xem [sản phẩm và phát hành](products.md). Tag `spring-boot-starter-v0.1.0` và `spring-boot-starter-v0.2.0` là các bản phát hành riêng trước đó.

Muốn đưa lên Maven Central, xác minh namespace `io.github.luutruongtadev` và tạo environment `central` có bảo vệ nhánh main cùng các secret `CENTRAL_USERNAME`, `CENTRAL_PASSWORD` (token Portal), `MAVEN_GPG_PRIVATE_KEY` (ASCII armored), `MAVEN_GPG_PASSPHRASE`. Công bố public key của người ký. Chạy workflow thủ công trên main với `stage_central`. Job ký đúng các file đã test và tải lên theo chế độ USER_MANAGED. Kiểm tra kết quả validation và duyệt phát hành trên Portal.
