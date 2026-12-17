# Claim và chuyển người duyệt · Phase 5.11

User Task có thể giao cho một nhóm ứng viên thay vì một người cố định. Người thuộc nhóm nhận task (Claim), trả lại (Release) hoặc chuyển cho người khác (Reassign). Operator có thể chuyển bất kỳ task nào. Mỗi thao tác là một revision mới, được ghi vào Timeline và outbox.

![Inbox với task đã nhận](screenshots/assignment-inbox.png)

## Khai báo ứng viên

```yaml
Approve:
  type: human
  candidateGroups: [finance, managers]
  candidateUsers: [carol]
  form: {approved: bool}
  next: Done
```

BPMN dùng `<zeebe:assignmentDefinition candidateGroups="finance,managers" candidateUsers="carol"/>`, giống Camunda 8. Trong Modeler, chọn User Task rồi nhập **Candidate groups** và **Candidate users**, cách nhau bằng dấu phẩy. Tên không được trống, trùng nhau hoặc chứa `,` hay `=`. Chưa hỗ trợ biểu thức FEEL cho ứng viên.

## Ai thấy và làm được gì

| Trạng thái task | Thấy trong Inbox và hoàn thành | Claim | Release | Reassign |
|---|---|---|---|---|
| Không assignee, không ứng viên | Mọi approver | Mọi approver | Người đã claim | Operator |
| Không assignee, có ứng viên | Ứng viên | Ứng viên | — | Operator |
| Đã có assignee | Chỉ assignee | — | Assignee hoặc operator, nếu task có ứng viên hoặc đã được claim | Assignee hoặc operator |

- Assignee cố định trong định nghĩa mà không có ứng viên thì không thể Release. Muốn đổi người, dùng Reassign.
- Reassign nhận subject bất kỳ, kể cả người không thuộc nhóm. Đây là quyết định của người giữ task hoặc operator. Nếu task có ứng viên, người được chuyển có thể Release về nhóm.
- Ứng viên có thể Complete mà không cần Claim. Claim giúp người khác biết task đã có người xử lý. Mỗi lệnh phải gửi Step và Revision hiện tại. Nếu task vừa được người khác nhận hoặc chuyển, yêu cầu trả 409 và Inbox nhắc tải lại.
- Trong Operations, operator thấy thanh phân công trên mỗi User Task đang chờ. Timeline hiển thị `claim`, `unclaim` và `assign → subject` cùng người thực hiện.

![Operator chuyển task và xem Timeline](screenshots/assignment-operations.png)

## Nhóm của người dùng

Orvex đọc claim `groups` (mảng chuỗi) trong token OIDC. Trong **Tenants → Users & roles**, nhập Groups để ghi đè nhóm từ token cho tenant đó. Để trống để dùng lại claim `groups`. Hiện chưa có cách lưu danh sách nhóm rỗng để thu hồi toàn bộ nhóm. Hãy bỏ quyền approver hoặc đánh dấu Disabled. `ORVEX_DEV=1` coi subject `dev` thuộc mọi nhóm, nên cần OIDC để kiểm tra giới hạn thật.

## API

| Yêu cầu | Quyền | Body |
|---|---|---|
| `POST /api/v1/tenants/{tenant}/instances/{id}/claim` | approver | `{"Step":"Approve","Revision":4}` |
| `POST …/instances/{id}/unclaim` | approver hoặc operator | `{"Step":"Approve","Revision":5}` |
| `POST …/instances/{id}/assign` | approver hoặc operator | `{"Step":"Approve","Revision":5,"Assignee":"carol"}` |
| `GET /api/v1/tenants/{tenant}/me` | thành viên tenant | Trả Subject, Roles, Groups và Supervisor |

Lấy Revision của task từ `GET /tasks`. Host nhúng Go gọi `ClaimTask`, `ReleaseTask` và `AssignTask`, truyền ngữ cảnh từ `engine.WithActor` và `engine.WithGroups`. Bọc thêm `engine.WithSupervisor` khi người gọi là operator.

## Nâng cấp

Engine tự thêm cột `candidate_groups`, `candidate_users` vào `orvex_waits` và cột `groups` vào `orvex_members`. Task cũ không có ứng viên nên giữ nguyên hành vi. Vẫn sao lưu PostgreSQL trước khi nâng cấp, như hướng dẫn trong [mapping.md](mapping.md#chạy-thật-và-nâng-cấp).
