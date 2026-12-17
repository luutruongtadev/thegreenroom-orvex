# Decision table và subprocess · Phase 5.19–5.20

## Decision table · 5.19

Bước `decision` chọn kết quả theo bảng quy tắc, chạy ngay trong engine mà không cần worker:

```yaml
Tier:
  type: decision
  results: { tier: string, limit: int }
  rules:
    - { when: "vip", then: { tier: gold, limit: 50 } }
    - { when: "amount > 1000", then: { tier: silver, limit: 10 } }
    - { then: { tier: basic, limit: 1 } }
  next: Route
```

- Quy tắc đầu tiên có điều kiện đúng sẽ thắng (hit policy *first*). Quy tắc cuối phải bỏ `when` và đóng vai mặc định, các quy tắc khác đều cần `when`, nên luôn có một quy tắc khớp.
- Mỗi `then` phải gán đủ mọi trường trong `results`, đúng kiểu, chỉ dùng giá trị literal. Không có `inputs`: điều kiện đọc trực tiếp biến của process. `outputs` tùy chọn, mặc định ghi các kết quả cùng tên.
- BPMN dùng `businessRuleTask` với `zeebe:properties`: `orvex.results` khai báo kiểu, `orvex.rules` là JSON `[{"when": "...", "then": {...}}]`. `zeebe:calledDecision` (DMN ngoài) chưa được hỗ trợ và bị từ chối.
- Modeler: chọn Business Rule Task, khai báo Result types, rồi thêm Rules. Mỗi rule có ô Condition (Smart Expression Editor) và ô kết quả JSON.
- Verify và Engine dùng cùng chương trình đã biên dịch. Decisions ghi quy tắc đã thắng, ví dụ `Tier.rules[1]`. Quy tắc chưa có ca thử nào chạy hiện trong `Untested`.

## Embedded subprocess · 5.20

BPMN `subProcess` được làm phẳng khi nạp:

- Start event bên trong nhận các luồng vào của subprocess, end event bên trong nối tới luồng ra. Cả hai trở thành task chuyển tiếp nên vẫn hiện trên Timeline.
- Subprocess phải có đúng một start và một end. Hỗ trợ lồng nhiều cấp.
- Chưa hỗ trợ: event subprocess (`triggeredByEvent`), boundary event gắn vào subprocess, extension trên chính subprocess (mapping, multi-instance). Các trường hợp này bị Validate từ chối.
- Native YAML không có bước subprocess. Xuất từ BPMN sang YAML sẽ ra luồng đã làm phẳng.
