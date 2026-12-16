# Giả thuyết kinh doanh và chiến lược

## Khách hàng đầu tiên

Nhóm Java có Camunda 7 CE đang đánh giá đường nâng cấp và agency tích hợp quy trình cho ERP, HRM, duyệt chi. Người sử dụng là developer và vận hành. Người duyệt ngân sách là trưởng kỹ thuật hoặc chủ agency. Kiểm chứng số ngày họ tốn để kiểm kê model, sửa extension, so kết quả và vận hành sau chuyển đổi.

## Từ công cụ cộng đồng đến doanh thu

1. Phát hành CLI và Studio cục bộ theo Apache 2.0. Thu hút qua ví dụ BPMN, báo cáo tương thích có thể đưa vào CI và fixture đóng góp tự nguyện. Xin phép riêng trước khi công khai dữ liệu khách.
2. Bán dịch vụ đánh giá một quy trình có rủi ro cao. Giao danh sách extension, hành vi cần kiểm chứng, trace nguồn/đích, dự toán công và phương án rollback. So sánh cả Operaton, CIB seven, Flowable và Camunda 8. Báo cáo tự động đầy đủ và trace hai engine là phần cần phát triển.
3. Chỉ xây dịch vụ hosting sau khi có nhu cầu lặp lại và kiểm thử restore. Thu phí cho triển khai, nâng cấp, quản trị nhiều môi trường, lưu trữ, hỗ trợ và SLA. Lõi self-host giữ quyền sử dụng production theo giấy phép.
4. Tài sản tích lũy là bộ tình huống tương thích có kết quả đối chứng, connector đã kiểm thử, báo cáo hiệu năng tái lập và uy tín hỗ trợ. AI tùy chọn dùng khóa của khách, tách hóa đơn token và chi phí suy luận local.

## Thử trong 30 ngày

Phỏng vấn 10 nhóm, xin 5 mô hình đã ẩn danh cùng kết quả mong đợi. Đo thời gian tự mở model đầu tiên, lỗi phổ biến và công sửa tay. Demo lại với 3 nhóm và thử chốt 1 báo cáo có phí. Nếu khách chỉ muốn giữ nguyên Java delegate, ưu tiên dịch vụ kiểm thử chuyển C7 sang fork. Nếu nhu cầu chính là workflow mới gọn nhẹ, ưu tiên runtime Go. Đây là mục tiêu kiểm chứng, chưa có khách hàng xác nhận.

## Giá thử và chi phí

- Đánh giá migration 5–20 triệu đồng theo phạm vi đã chốt. Triển khai ban đầu 3–10 triệu, hỗ trợ 3–20 triệu/tháng. Kiểm chứng qua báo giá và giờ thực làm trước khi nhận SLA.
- Gói cloud giả định 29/99/299 USD mỗi tháng. Với VPS 24 USD và backup tuần 20%, chi phí đã 28,80 USD trước DB rời, hỗ trợ và thuế. Gói 29 USD cần giới hạn tài nguyên hoặc hạ tầng dùng chung có cách ly tenant đã kiểm chứng.
- Mốc giá từng khảo sát tại DigitalOcean là 24 USD/tháng cho Basic 2 vCPU, 4 GiB và 126 USD cho General Purpose 4 vCPU, 16 GiB. Ba máy loại sau là 378 USD trước storage và DB. Chưa có báo giá Enterprise từ Camunda. Không suy ra mức tiết kiệm giữa một VPS và cụm HA. [VM](https://www.digitalocean.com/pricing/droplets) · [Backup](https://www.digitalocean.com/pricing/backups)
- Theo dõi lãi gộp mỗi khách sau hạ tầng, giờ hỗ trợ, phí dịch vụ và chi phí bán hàng. Một người sáng lập cần giới hạn số biến thể triển khai và khung giờ hỗ trợ.
