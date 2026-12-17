# Phase 5.1 — Quản lý tenant

## Chạy thử

Từ thư mục gốc, giữ nguyên volume và mật khẩu nếu đã cài Orvex. Chế độ phát triển cấp toàn quyền và chỉ phù hợp cho máy cá nhân.

```sh
unset ORVEX_DB_PASSWORD
./scripts/local-db.sh init
ORVEX_DEV=1 docker compose up -d --build
```

1. Mở [Tenants](http://localhost:8788/admin). Tenant demo có hai workflow Expenses và Leave, mỗi workflow có một yêu cầu chờ Manager. Khởi động lại giữ nguyên hồ sơ đã duyệt. Nếu có dữ liệu cũ, Orvex đăng ký các tenant đã có definition. Tên ban đầu là ID.
2. Nhấn **+ New tenant**, nhập ID cố định và tên hiển thị. ID gồm 1–64 ký tự chữ Latin, chữ số, dấu gạch dưới hoặc gạch ngang. Tenant mới bắt đầu trống.
3. Trong **Tenant settings & limits**, chỉnh tên, giới hạn và trạng thái. Zero nghĩa là không giới hạn. **Active** đếm instance chưa hoàn thành hoặc hủy, gồm cả incident. **Jobs** gồm job và retry. **Versions** đếm mọi phiên bản đã deploy trong tenant. Vượt giới hạn trả HTTP 429. Hạ giới hạn không xóa hồ sơ.
4. **Inbox** mở [hộp việc](http://localhost:8788/inbox) đúng tenant. Dùng dropdown để chuyển tenant đang hoạt động. Với OIDC, cung cấp token trong mỗi trang. Token không được đưa vào URL.
5. **Locked** chặn API nghiệp vụ, claim, heartbeat và xử lý timer. Công việc bên ngoài đang chạy có thể vẫn tạo tác dụng phụ. Thời gian lease và deadline vẫn trôi. Khi mở khóa, các tác vụ quá hạn sẽ được xử lý theo lịch Tick.

Dữ liệu mẫu chỉ được tạo ở chế độ phát triển cho tenant demo. Tên workflow đã dùng, giới hạn tài nguyên, khóa tenant và quy tắc Manager của hệ thống có thể ngăn tạo mẫu. Không tự động tạo tenant mới từ URL. API Go Deploy dành cho host tin cậy vẫn tự đăng ký tenant khi deploy.

## Người dùng và phân quyền

Cấu hình [OIDC](platform.md) và đặt ORVEX_PLATFORM_ADMINS thành danh sách giá trị sub phân cách bằng dấu phẩy, không có khoảng trắng. Chỉ cấp cho quản trị viên nền tảng tin cậy. Họ thấy mọi tenant, quản lý và mở khóa được tenant, mặc định có quyền admin trên mọi tenant. Quyền quản trị nền tảng chỉ thu hồi bằng cấu hình host và khởi động lại.

Trong **Users & roles**, nhập sub chính xác, chọn quyền rồi lưu. Người dùng phải có token chứa tenant tương ứng. Nếu chưa có bản ghi, quyền lấy từ token. Khi đã lưu, danh sách trong database thay thế quyền token ở yêu cầu tiếp theo. Danh sách trống không cấp quyền. Disabled chặn truy cập nghiệp vụ. Quản lý tài khoản, đăng nhập và mật khẩu thuộc nhà cung cấp danh tính. Tenant admin không có quyền quản lý registry. Ô Groups ghi đè claim `groups` của token và quyết định ai được nhận User Task, xem [tasks.md](tasks.md). Chế độ dev bỏ qua định danh nên cần OIDC để kiểm tra quyền người dùng thực.

## API

| Endpoint | Mục đích |
|---|---|
| GET /api/v1/tenants | Danh sách tenant và thống kê theo quyền |
| POST /api/v1/tenants | Tạo với ID, Name, Locked, MaxActive, MaxVersions |
| PUT /api/v1/tenants/{id} | Thay thế Name, Locked, MaxActive và MaxVersions |
| GET /api/v1/tenants/{id}/members | Liệt kê các tài khoản có cấu hình riêng |
| PUT /api/v1/tenants/{id}/members | Lưu Subject, Roles và Disabled |

Các endpoint quản trị ngoài GET danh sách tenant cần quyền quản trị nền tảng. Không có thao tác xóa tenant. [Backup](operations.md) gồm cả bảng tenant và thành viên.
