# Thử nghiệm thương mại trong 90 ngày

Mục tiêu thử nghiệm là có 3 đội pilot, trong đó 1 đội trả tiền. Chưa có xác nhận từ khách hàng. Người phù hợp để phỏng vấn là tech lead của công ty làm ERP hoặc SaaS dùng Spring Boot và PostgreSQL, đang tự viết luồng duyệt hoặc duy trì Camunda 7.

| Thời gian  | Việc cần làm                                                                                                                     | Điều kiện tiếp tục                                                                                                            |
| ---------- | -------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------- |
| Ngày 1–30  | Phỏng vấn 10 đội, xin 5 model đã ẩn dữ liệu, đo thời gian tích hợp hiện tại và chi phí xử lý một lần sai luồng.                  | Có 3 đội đồng ý thử, mỗi đội chỉ định người duyệt và người vận hành. Nếu thiếu, tìm nguyên nhân trước khi mở rộng SDK.        |
| Ngày 31–60 | Mỗi đội chọn một luồng. So sánh đầu ra với hệ thống cũ bằng Verify, nhúng Inbox, thử restart và rollback ở staging.              | Các case bắt buộc cho kết quả đúng, không mất yêu cầu hoặc lặp tác dụng phụ trong bài thử. Đội khách tự chạy lại được.        |
| Ngày 61–90 | Giao báo cáo sai khác, chi phí vận hành, giờ hỗ trợ, rủi ro và kế hoạch quay lại hệ thống cũ. Gửi báo giá khi khách đồng ý nhận. | Ít nhất 1 hợp đồng trả phí. Nếu chỉ mua đánh giá migration, tiếp tục bán dịch vụ này và kiểm chứng riêng nhu cầu dùng engine. |

## Mẫu phỏng vấn

“Lần gần nhất một thay đổi luồng duyệt gây lỗi là khi nào? Ai phát hiện và mất bao lâu để sửa? Anh/chị có thể chạy thử một model đã ẩn dữ liệu trong môi trường nội bộ không? Ai có quyền quyết định mua nếu thử nghiệm đạt mục tiêu?”

## Phiếu theo dõi từng đội

Ghi mã đội, vấn đề gần nhất, chi phí hiện tại, số ngày tích hợp, tỉ lệ case khớp, p95 với tải đã chốt, thời gian phục hồi, số lệnh mất hoặc trùng, giờ hỗ trợ, người quyết định và lý do mua hoặc từ chối. Chốt tiêu chí trước khi đo. Giữ BPMN và log ở phía khách trừ khi có thỏa thuận riêng. Xin phép trước khi công bố case study.

Giá thử theo [kế hoạch kinh doanh](business.md) là 5–20 triệu đồng cho đánh giá migration, 3–10 triệu cho tích hợp ban đầu và 3–20 triệu mỗi tháng cho hỗ trợ. Tách ba khoản khi hỏi khách. Chỉ cam kết SLA sau khi có dữ liệu trực ca, diễn tập phục hồi và chi phí thực tế.
