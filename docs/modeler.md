# Orvex Modeler · Phase 5.6

Mở [Modeler](http://localhost:8788/modeler) trong engine. Các đường dẫn cũ `/studio` và `/designer` chuyển về đây và giữ tenant trong URL. Nếu tự build, chạy `npm ci --ignore-scripts`, `npm run build` rồi `go build -o orvex ./cmd/orvex`. Docker thực hiện cả ba bước.

![Mô phỏng Order và chọn bước trên sơ đồ](screenshots/modeler.png)

## Thử một đơn hàng

1. Chọn **Order sample** rồi **Visual**. Trong **Inputs**, mẫu khai báo amount kiểu int, giá trị 25 triệu và worker pay giả lập.
2. Chọn **Condition** và **Evaluate** để kiểm tra `amount > 10000000`. Chọn **Simulate** rồi nhấn **Manager** trong Results để thấy vị trí bước duyệt. Đổi amount thành 5 triệu và chạy lại để thấy đường đi bỏ qua Manager.
3. Nhấn vào tác vụ hoặc đường nối ra khỏi exclusive gateway để sửa thuộc tính. Nhấn **Apply properties** trước khi đổi lựa chọn. Để thêm worker, tạo task rồi dùng menu thay đổi loại thành Service Task. Với Intermediate Catch Event loại timer, nhập số giây nguyên dương.
4. **Validate** kiểm tra khả năng chạy và chính sách tenant. **Deploy** tạo phiên bản bất biến. Phiên bản cần quyền designer, khởi chạy cần starter. Nhập business key mới, nhấn **Start** rồi mở instance trong Operations với quyền operator. Worker thật phải nhận job nếu muốn quy trình đi tiếp.
5. Để so sánh, chọn phiên bản gốc trong **Versions**, thay ngưỡng trong bản nháp thành 50 triệu và dán [suite mẫu](../examples/verify/suite.json) vào **Test suite**. **Verify** cho thấy bốn ca đổi đường đi và hai ca vi phạm. Mở Full report để xem chi tiết. Nếu chưa chọn phiên bản, Verify kiểm tra chính bản nháp theo các quy tắc của suite. Simulate và Verify không tạo instance.

## File và dữ liệu

- **Open** nhận BPMN XML, YAML và JSON. Dùng **Export** để tải định dạng đang mở. File không chứa cấu hình kiểm thử và khai báo kiểu biến bên ngoài workflow. **Save draft** lưu cả cấu hình và định dạng hiện tại trong sessionStorage theo tenant trên tab này. **Restore draft** đọc lại bản lưu đó. Không dùng biến có bí mật trên máy chung.
- BPMN giữ bố cục DI khi có sẵn. Modeler thử tự bố trí khi thiếu DI. Nếu import lỗi, mở **BPMN XML** để sửa. YAML và JSON chỉ biểu diễn các bước Orvex hỗ trợ. Việc sửa bản chuyển đổi có thể mất bố cục, chú thích và extension riêng. Xuất file gốc trước khi sửa. Chuyển đổi yêu cầu một ngôn ngữ điều kiện chung và ID phù hợp XML cho Visual.
- **Structure** tự cập nhật khi đang mở và kiểm tra theo đúng quy tắc deploy, dùng **Variable types** trong Inputs cho điều kiện. Dùng **Simulate** để chạy điều kiện và timer với dữ liệu. Thử [Mapping sample](mapping.md) với hai nhánh song song và form. Timer BPMN hỗ trợ thời lượng cố định như `PT60S`. [Verify](verify.md) mô tả CEL, tập con FEEL, mock và giới hạn.
- Chạy riêng `./orvex modeler` hoặc lệnh cũ `./orvex studio` trên 127.0.0.1:8788 khi không dùng engine. Chế độ này không cần PostgreSQL, không có chính sách tenant, lịch sử phiên bản, deploy hay start. Chỉ chạy một trong hai dịch vụ trên cổng 8788.

Xem [SDK và phân quyền](platform.md) để nhúng Modeler vào ứng dụng cùng origin.
