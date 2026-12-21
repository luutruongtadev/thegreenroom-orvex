# AI Task

AI Task là một bước BPMN gọi model mà không cần viết worker. Khai báo prompt và kiểu kết quả; engine gọi model, kiểm câu trả lời, áp [guardrail](#guardrail), [ngân sách](agents.md#ngân-sách) và [cổng kiểm soát](action-gate.md). Khi cần agent tự chọn tool, dùng [worker agent](agents.md) thay cho AI Task.

![AI Task trong Modeler](screenshots/ai-task.png)

```yaml
Read:
  type: job
  inputs: { text: "= text" }
  results: { supplier: string, amount: int }
  ai:
    model: fast # bí danh; bỏ trống là model mặc định
    system: You read Vietnamese supplier invoices.
    prompt: |
      Take the supplier's name and the total in whole dong:
      {{text}}
    fields:
      supplier: { description: Company that issued the invoice, maxLength: 200 }
      amount: { min: 1 }
    guard: { pii: redact, injection: review, reviewGroups: [accounting] }
  budget: { tokens: 20000, cost: 1 }
  catch:
    - { next: ByHand, outputs: { problem: errorMessage } }
  next: Approve
```

Trong BPMN, `ai` là zeebe property `orvex.ai` chứa JSON cùng cấu trúc. Trong Modeler, chọn Service Task rồi đổi **Done by** thành **AI model**. Mẫu đầy đủ: [ai-invoice.yaml](../examples/ai-invoice.yaml).

- `{{path}}` đọc input của bước. Deploy bị từ chối nếu prompt đọc biến không có.
- Model phải trả đúng một JSON object khớp `results`. `fields` thu hẹp thêm: `description`, `enum`, `min`, `max` (số nguyên), `maxLength` (chuỗi).
- Trả lời sai thì model được hỏi lại kèm lý do, `repairs` lần (mặc định 1, tối đa 5).
- `temperature` và `maxTokens` là tuỳ chọn.
- `forEach` dùng được: mỗi phần tử một lần gọi.

## Khi không ra kết quả

| Mã lỗi              | Khi nào                                                            |
| ------------------- | ------------------------------------------------------------------ |
| `AI_INVALID_OUTPUT` | Hỏi lại hết lượt mà vẫn sai kiểu hoặc ngoài giới hạn               |
| `AI_GUARDRAIL`      | Guardrail chặn, hoặc người duyệt từ chối nội dung guardrail nêu ra |
| `AI_REFUSED`        | Model từ chối trả lời                                              |
| `AI_REJECTED`       | Luật hoặc người duyệt từ chối câu trả lời                          |

Đây là [lỗi nghiệp vụ](flow.md#lỗi-nghiệp-vụ-bpmn-error): bắt bằng `catch` hoặc error boundary, ví dụ chuyển cho người nhập tay. Không bắt thì thành incident. Model không trả lời, quá tải hay sai cấu hình là lỗi kỹ thuật: job được thử lại theo `retries` rồi mới mở incident.

## Cấu hình model

Người vận hành khai báo model, tác giả quy trình chỉ dùng bí danh. Đặt `ORVEX_MODELS` là đường dẫn file JSON hoặc chính nội dung JSON:

```json
{
  "models": [
    {
      "alias": "fast",
      "url": "http://litellm:4000/v1",
      "model": "gpt-4o-mini",
      "keyEnv": "LITELLM_KEY",
      "inputCost": 0.15,
      "outputCost": 0.6,
      "fallback": ["local"],
      "perMinute": 60
    },
    {
      "alias": "local",
      "url": "http://vllm:8000/v1",
      "model": "qwen3-8b",
      "tenants": ["acme"],
      "timeoutSeconds": 60
    }
  ],
  "guardrail": { "url": "https://guard.internal/check", "keyEnv": "GUARD_KEY" }
}
```

- `url` là gốc API tương thích OpenAI (`/chat/completions`): LiteLLM, vLLM, hay nhà cung cấp trực tiếp. Orvex không tự làm gateway đầy đủ. Khi cần quản lý nhiều khoá, cache hay cân bằng tải, đặt LiteLLM ở giữa và trỏ `url` vào đó. Model tự host chạy sau vLLM hoặc KServe cũng chỉ là một `url`.
- `keyEnv` là **tên** biến môi trường chứa khoá. Khoá không nằm trong file, trong quy trình hay trong lịch sử.
- `inputCost`, `outputCost` là giá cho một triệu token, cùng đơn vị tiền với ngân sách.
- `fallback` được thử khi model lỗi mạng, quá tải hoặc vượt `perMinute`. Yêu cầu sai (HTTP 400, 413, 422) không được gửi tiếp.
- `perMinute` tính riêng cho từng tenant, trong từng tiến trình engine.
- `tenants` giới hạn tenant được dùng. Model đầu tiên mà tenant được dùng là mặc định.
- `jsonMode`: `schema` (mặc định), `object`, hoặc `none` cho server không nhận `response_format`.

`ORVEX_AI_CONCURRENCY` là số lần gọi cùng lúc của một engine (mặc định 4). Không đặt `ORVEX_MODELS` thì AI Task nằm chờ ở trạng thái `job`. Với chính sách `Workers` của tenant, thêm `orvex.ai` vào danh sách.

`GET /api/v1/tenants/{tenant}/models` liệt kê bí danh tenant được dùng, cho quyền `designer`.

## Guardrail

| Khoá             | Kiểm                                                             | Giá trị                               |
| ---------------- | ---------------------------------------------------------------- | ------------------------------------- |
| `pii`            | Email, số điện thoại, số thẻ, IBAN, CCCD trong prompt            | `redact`, `block`, `review`           |
| `outputPii`      | Như trên trong câu trả lời                                       | `redact`, `retry`, `block`, `review`  |
| `injection`      | Câu ra lệnh cho model nằm trong dữ liệu, tiếng Anh và tiếng Việt | `block`, `review`                     |
| `deny`, `onDeny` | Câu trả lời khớp biểu thức chính quy cấm                         | `block` (mặc định), `retry`, `review` |
| `maxInputChars`  | Độ dài prompt                                                    | số ký tự                              |
| `hook`           | Hỏi dịch vụ guardrail của máy chủ, cho cả prompt và câu trả lời  | `true`                                |

- `redact` thay bằng `[email]`, `[phone]`… trước khi gửi model. Biến của quy trình giữ nguyên.
- `review` tạo yêu cầu trong **Agent approvals** của Inbox cho `reviewGroups` hoặc `reviewUsers`. Job được nhả trong lúc chờ. Người duyệt thấy tối đa 2.500 ký tự đầu của prompt, hoặc câu trả lời.
- Dịch vụ `guardrail` nhận `POST {"tenant","process","step","stage":"input"|"output","text"}` và trả `{"allowed": bool, "reason": "…"}`. Có thể bọc Guardrails AI hay dịch vụ kiểm duyệt khác bằng vài dòng. Dịch vụ không trả lời thì nội dung **không** được đi tiếp: job lỗi và thử lại.

Kiểm PII và injection dựa trên mẫu. Chúng bắt trường hợp thường gặp, không chặn được người cố tình lách. Quyết định quan trọng vẫn cần luật ở cổng kiểm soát và người duyệt.

## Duyệt câu trả lời

Thêm `actions` với tool `ai.result`. `args` là câu trả lời:

```yaml
actions:
  - {
      tool: ai.result,
      args: { amount: int },
      when: "args.amount > 500000000",
      decision: approve,
      candidateGroups: [accounting],
    }
  - { tool: ai.result, decision: allow }
```

Câu trả lời được duyệt chính là câu được ghi vào quy trình. Model không được hỏi lại sau khi duyệt. Đã khai báo `actions` thì phải có luật cho `ai.result`, vì không luật nào khớp nghĩa là từ chối. Câu trả lời dài tối đa 16 KiB.

## Đo chất lượng trong Verify

`evals` chấm câu trả lời của AI Task trên một bộ ví dụ, với cả bản Before và After, và báo vi phạm khi điểm giảm.

```json
{
  "evals": [
    {
      "id": "doc-hoa-don",
      "step": "Read",
      "min": 0.9,
      "maxDrop": 0.02,
      "judge": "fast",
      "cases": [
        {
          "id": "abc",
          "input": { "text": "Cong ty ABC, tong cong 38.500.000 dong" },
          "expect": { "supplier": "ABC", "amount": 38500000 },
          "checks": ["output.amount > 0"]
        },
        {
          "id": "mo-ho",
          "input": { "text": "Tam ung dot 1" },
          "criteria": ["Does not invent a supplier"],
          "weight": 2
        }
      ]
    }
  ]
}
```

- Điểm của một ví dụ là trung bình của `expect` (từng trường đúng hay sai), `checks` (CEL trên `input` và `output`) và `criteria` (model `judge` chấm 0–10). Câu trả lời mà AI Task sẽ từ chối được 0 điểm.
- `min` là điểm thấp nhất của After. `maxDrop` là mức giảm tối đa so với Before (mặc định 0,05).
- Evals dùng đúng prompt, schema, `redact` và cách hỏi lại của engine. Các guardrail khác không áp trong evals.

Lần đầu, gọi model và lưu câu trả lời:

```sh
ORVEX_MODELS=models.json ./orvex verify before.yaml after.yaml suite.json -answers answers.json -record -summary
```

Commit `answers.json`. Sau đó CI chấm lại từ file, không cần model hay khoá:

```sh
./orvex verify before.yaml after.yaml suite.json -answers answers.json -junit verify.xml
```

Mỗi câu trả lời gắn với đúng yêu cầu đã gửi. Đổi prompt, model, schema hay ví dụ thì câu trả lời cũ không còn khớp, Verify báo thiếu và cần `-record` lại. File chứa nguyên văn câu trả lời, nên dùng ví dụ đã ẩn danh. Model giới hạn theo tenant: đặt `ORVEX_TENANT` khi ghi.

Suite có `evals` chưa được chấm luôn tính là vi phạm. API Verify và Dashboard chỉ chấm từ `answers` gửi trong suite, không bao giờ tự gọi model.

## Trace OpenTelemetry và Langfuse

Mỗi lần gọi model hiện trong [tab Agent](agents.md) với token, chi phí và thời gian.

**Xuất ra** Langfuse hoặc bất kỳ backend OTLP nào:

```sh
ORVEX_OTLP_ENDPOINT=https://cloud.langfuse.com/api/public/otel
ORVEX_OTLP_HEADERS="Authorization=Basic%20<base64 của public:secret>"
```

Engine gửi mỗi hoạt động đã kết thúc theo quy ước GenAI, một trace cho mỗi instance. Backend lỗi thì gửi lại sau, không mất dữ liệu. Bật lần đầu chỉ gửi hoạt động trong 24 giờ gần nhất. Prompt và câu trả lời chỉ được gửi khi bật cả `ORVEX_CAPTURE_AGENT_CONTENT=1` và `ORVEX_OTLP_CONTENT=1`.

**Nhận vào** từ agent đã có sẵn OpenTelemetry (LangGraph, CrewAI, OpenAI Agents… qua instrumentation của chúng):

```python
provider = TracerProvider()
provider.add_span_processor(ow.JobSpanProcessor())   # đặt trước
provider.add_span_processor(BatchSpanProcessor(OTLPSpanExporter(
    endpoint="https://orvex.example.com/api/v1/tenants/acme/otlp/v1/traces",
    headers={"Authorization": "Bearer " + token})))
```

- Endpoint nhận OTLP/HTTP protobuf và JSON, có hoặc không nén gzip, quyền `worker`.
- Span cần `orvex.instance_id`, `orvex.step` và `orvex.revision`. `JobSpanProcessor` tự gắn. Ngôn ngữ khác gắn bằng tay từ job, trên span gốc hoặc từng span.
- Chỉ span gọi model, tool, agent và retriever được giữ. Span HTTP và span khác được bỏ qua.
- Token và chi phí từ trace cũng tính vào ngân sách khi job còn chạy. Trace đến sau khi job xong vẫn được ghi.
- Hoạt động nhận từ trace không được xuất lại, để Langfuse không thấy hai lần.
