# Agent Python: LangGraph, CrewAI và các framework khác

Orvex không thay framework agent. LangGraph (hay CrewAI, OpenAI Agents SDK) lo phần agent suy nghĩ và chọn bước. Orvex lo phần còn lại: luật được phép làm gì, người duyệt, và lưu vết mọi bước. Gói `orvex_worker` trong [sdk/python](../sdk/python/orvex_worker) nối hai phần với nhau chỉ bằng vài dòng.

Cần Python 3.10+, `grpcio` và `protobuf` 7.35+ (bản sinh mã dùng runtime này). Chưa phát hành lên PyPI: copy thư mục `orvex_worker` vào ứng dụng, hoặc đặt `sdk/python` vào `PYTHONPATH`.

## Ví dụ ngắn nhất

```python
import orvex_worker as ow
from langchain_core.tools import tool

@tool
@ow.gated()                        # hỏi Orvex trước khi chạy
def post_journal_entry(amount: int, invoice: str) -> str:
    """Book a journal entry."""
    return book(amount, invoice)

def handle(job: ow.Job) -> dict:   # job.variables là các input đã ánh xạ
    final = agent.invoke({"invoice": job.variables["invoice"]})
    return {"booked": final["booked"]}

stub = ow.connect("orvex.example.com:443", token)          # TLS + bearer token
ow.run(stub, ow.Options("acme", "invoice-agent", concurrency=4), handle)
```

Ví dụ chạy được, dùng LangGraph thật với model giả: [examples/agent-python/invoice_agent.py](../examples/agent-python/invoice_agent.py). Nó xử lý chính workflow [agent-invoice.yaml](../examples/agent-invoice.yaml) của ví dụ Go, nên [luật](action-gate.md), Inbox và tab Agent hoạt động y hệt.

Agent đã có sẵn OpenTelemetry không cần gọi `ow.span`: xem [nhận trace](ai-task.md#trace-opentelemetry-và-langfuse). Kết quả mà quy trình đã dự tính, như thẻ bị từ chối, ném `ow.BpmnError(code, message)` thay vì exception thường.

## API

| Hàm | Việc |
|---|---|
| `ow.run(stub, Options, handler, stop=None)` | Nhận job, gia hạn lease, báo hoạt động, hoàn thành hay báo lỗi. `handler` là hàm thường hoặc `async`. `stop` là `threading.Event` để dừng êm. |
| `ow.connect(addr, token, tls=True)` | Tạo stub gRPC. `tls=False` chỉ để thử với engine dev. |
| `ow.span(kind, name)` | Context manager ghi một hoạt động: `MODEL`, `TOOL`, `FILE`, `MEMORY`, `SUBAGENT`, `NOTE`. Có `.set(k, v)`, `.usage(in, out, cost_micros)`, `.record(input, output)`. Lỗi ném ra trong khối được ghi vào span. Span lồng nhau theo cấu trúc `with`. |
| `@ow.traced(kind)` | Decorator bọc hàm trong một span. |
| `ow.gate(tool, args, park=False)` | Hỏi cổng, chặn đến khi có quyết định (`park=True`: nhả job, xem docs/action-gate.md). Ném `Denied` nếu bị từ chối hay không được duyệt. |
| `@ow.gated(tool=None, args=None)` | Decorator: `gate` rồi mới chạy hàm, trong một span loại tool. Mặc định tên tool là tên hàm và args là tham số của hàm. Đặt `args=lambda ...` để chọn phần luật được thấy. |
| `await ow.agate(...)` | Bản async của `gate`, chờ trong thread để event loop không bị chặn. |

Trạng thái của job đi theo `contextvars`, nên chạy được qua thread của LangGraph và `asyncio`. Ngoài handler của `run`, `span` không ghi gì (để test), còn `gate` luôn ném `Denied`.

## Lưu ý

- `Denied` không phải lỗi của job. Bắt nó nếu muốn trả `booked: False` cho workflow rẽ nhánh. Để nó nổ ra ngoài thì job bị báo lỗi và engine thử lại.
- `LeaseLost` được ném khi mất lease (heartbeat bị `ABORTED`). Đừng bắt nó: job đã thuộc về lần thử khác. SDK tự bỏ qua kết quả của job đó.
- Python không hủy được thread đang chạy. `job.lost` là `threading.Event` được đặt khi mất lease, để vòng lặp dài tự kiểm tra và dừng.
- `ow.gate` tính khóa từ tên tool và args theo JSON chuẩn (khóa sắp xếp). Job thử lại hỏi cùng hành động thì nhận lại quyết định cũ.
- Mọi giới hạn của [cổng kiểm soát](action-gate.md#giới-hạn) áp dụng như nhau.
- Sinh lại mã gRPC bằng `scripts/protoc.sh` (cần `grpcio-tools`).
- Chạy test: `python3 -m pytest sdk/python/test_worker.py`. Test dùng server gRPC giả trong tiến trình, không cần engine.
