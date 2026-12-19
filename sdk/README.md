# Orvex application SDK · 5.18

[Spring Boot Starter](../docs/spring-roadmap.md) cho Java 17+, Spring Boot 3.5 và PostgreSQL. Dùng bản này để nhận việc bằng annotation và ghi lệnh cùng transaction nghiệp vụ.

Worker Python cho agent (LangGraph, CrewAI): xem [docs/python-agents.md](../docs/python-agents.md). Copy source vào ứng dụng. Ba client dùng HTTP cho deploy, versions, releases, publish, start, tasks và complete. Các bản này chưa phát hành lên package registry. Để viết service worker xem [gRPC](../docs/workers.md). Xem [quyền và body](../docs/releases.md#api) trước khi dùng.

Cung cấp origin HTTPS, tenant và hàm trả token hiện tại, không kèm tiền tố Bearer. Ví dụ giả định đã phát hành Order và có quyền starter. Mỗi yêu cầu gọi lại hàm token. Client không tự retry khi ghi. Nếu mất kết nối sau khi gửi yêu cầu, đối soát instance trước khi thử lại. Dùng BusinessKey riêng cho từng hồ sơ.

## TypeScript · Fetch và AbortSignal.timeout

```ts
import { Orvex } from "./typescript/orvex";
const api = new Orvex("https://workflow.example.org", "acme", getAccessToken);
const instance = await api.start("production", "Order", "order-42", {
  amount: 25000000,
});
console.log(instance.ID, instance.Version);
```

Compile với TypeScript, target ES2022 và thư viện DOM. Lỗi HTTP JSON trả OrvexError có status. Dùng số nguyên trong miền an toàn của JavaScript cho version và revision.

## Python 3.10+

```python
from orvex import Orvex
api = Orvex("https://workflow.example.org", "acme", get_access_token)
instance = api.start("production", "Order", "order-42", {"amount": 25000000})
print(instance["ID"], instance["Version"])
```

Lỗi HTTP trả urllib.error.HTTPError. Xem [smoke.py](python/smoke.py) để thử trọn vòng từ deploy tới duyệt. Chỉ chạy `python3 -B sdk/python/smoke.py` với engine dev và DB dùng thử tại 127.0.0.1 cổng 8788. Lệnh tạo một định nghĩa, một release dev và một instance trong tenant demo.

## Java 17+

```java
import java.net.URI;
import orvex.Orvex;
// Trong method có xử lý IOException và InterruptedException
var api = new Orvex(URI.create("https://workflow.example.org"), "acme", this::getAccessToken);
var result = api.start(Orvex.Environment.production, """
    {"Process":"Order","BusinessKey":"order-42","Variables":{"amount":25000000}}
    """);
if (result.statusCode() / 100 != 2) throw new IllegalStateException("HTTP " + result.statusCode());
var json = result.body();
```

Biên dịch bằng `javac -d build/sdk sdk/java/Orvex.java`. Java trả HttpResponse<String>. Dùng JSON codec của ứng dụng để tạo body từ dữ liệu động và đọc kết quả. Với complete, truyền ID của instance và JSON gồm Revision, Step, Output. Task có thể cần claim trước qua [API Inbox](../docs/tasks.md).
