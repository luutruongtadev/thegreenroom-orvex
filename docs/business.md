# Giả thuyết kinh doanh và chiến lược

[Kế hoạch pilot 90 ngày cho đội Spring Boot](pilot-90.md)

## Khách hàng đầu tiên

Nhóm Java có Camunda 7 CE đang đánh giá đường nâng cấp và agency tích hợp quy trình cho ERP, HRM, duyệt chi. Người sử dụng là developer và vận hành. Người duyệt ngân sách là trưởng kỹ thuật hoặc chủ agency. Kiểm chứng số ngày họ tốn để kiểm kê model, sửa extension, so kết quả và vận hành sau chuyển đổi.

## Từ công cụ cộng đồng đến doanh thu

1. Phát hành CLI và Studio cục bộ theo Apache 2.0. Thu hút qua ví dụ BPMN, báo cáo tương thích có thể đưa vào CI và fixture đóng góp tự nguyện. Xin phép riêng trước khi công khai dữ liệu khách.
2. Bán dịch vụ đánh giá một quy trình có rủi ro cao. Giao danh sách extension, hành vi cần kiểm chứng, trace nguồn/đích, dự toán công và phương án rollback. So sánh cả Operaton, CIB seven, Flowable và Camunda 8. Báo cáo tự động đầy đủ và trace hai engine là phần cần phát triển.
3. Chỉ xây dịch vụ hosting sau khi có nhu cầu lặp lại và kiểm thử restore. Thu phí cho triển khai, nâng cấp, quản trị nhiều môi trường, lưu trữ, hỗ trợ và SLA. Lõi self-host giữ quyền sử dụng production theo giấy phép.
4. Tài sản tích lũy là bộ tình huống tương thích có kết quả đối chứng, connector đã kiểm thử, báo cáo hiệu năng tái lập và uy tín hỗ trợ. AI tùy chọn dùng khóa của khách, tách hóa đơn token và chi phí suy luận local.

## Orvex Verify và điều kiện để doanh nghiệp trả tiền

Verify giúp đội dự án biết bản sửa quy trình làm đổi hành vi ở đâu trước khi deploy. Ba trở ngại cần kiểm chứng với khách là model thật có thể bị từ chối khi validate, việc chuẩn bị suite còn nhiều thao tác tay, và kết quả kiểm thử chưa gắn với luồng duyệt phát hành của họ. Chưa có khách hàng xác nhận nhu cầu trả tiền.

`orvex verify BEFORE AFTER suite.json` đã chạy offline với đồng hồ ảo và mock, không cần DB hay worker. Verify so sánh nhánh, thời gian mô phỏng, quyết định DMN và mapping biến, kiểm tra policy CEL như “trên 20 triệu phải qua Manager”, và liệt kê nhánh chưa được thử qua `Untested`. CLI có exit code cho CI, báo cáo JSON và HTML. Modeler có màn hình Verify. [Hướng dẫn Verify và Migration Analyzer](releases.md).

### Mức 1 · Mở và kiểm tra được model thật

- **Camunda 7.** Khách mục tiêu là đội Java đang dùng Camunda 7 CE. Adapter hiện nhận external task qua `camunda:topic` và `camunda:type="external"`. Kiểm kê các thuộc tính và extension như `assignee`, `class`, `delegateExpression`, `formKey`, listener và biểu thức JUEL `${...}`. Báo chính xác node nào cần chuyển đổi hoặc xác minh. Với metadata không ảnh hưởng ca test, có thể cho phép phân tích kèm cảnh báo. Nếu assignment, listener hoặc Java delegate ảnh hưởng kết quả, đánh dấu ca chưa kiểm chứng cho đến khi có mock hoặc kết quả đối chứng.
- **Vòng lặp.** Engine và Verify chạy vòng lặp có cấu trúc, kể cả quanh nhánh song song, event gateway và subprocess, giới hạn 1.000 lần ghé mỗi ca trong Verify ([vòng lặp](loops.md)). [Ví dụ vòng lặp](verify.md#rework-loops).
- **FEEL.** Tập con hiện tại hỗ trợ so sánh số nguyên, so sánh bằng hoặc khác cho chuỗi và boolean, cùng `and`/`or`. Đánh giá ngày và hàm theo model thu được. [Giới hạn expression](expression.md).
- **BPMN và DMN.** Đo tần suất gặp call activity, multi-instance, inclusive gateway, error boundary/end, signal, `timeDate` và receive task. DMN hiện hỗ trợ UNIQUE và FIRST. Đưa COLLECT, RULE ORDER, ANY và DRG có decision requirement vào backlog theo nhu cầu pilot.

### Mức 2 · Giảm công tạo và duy trì suite

- Tạo ca ngay dưới, tại và ngay trên ngưỡng từ điều kiện đã phân tích. Cho người dùng xác nhận kết quả mong đợi.
- Tận dụng xuất fixture từ lịch sử Orvex đã có. Bổ sung quy trình nhập ca đã ẩn danh và kết quả thực thi từ Camunda. Báo rõ mock thiếu, nhánh chưa thử, ca đã đối chứng trên engine và ca chỉ mô phỏng. [Giới hạn xuất fixture](alpha.md#debugger).
- Thêm trình soạn suite trên UI, theo dõi coverage qua các lần chạy và chọn baseline theo phiên bản production đã chốt.

### Mức 3 · Đưa kết quả vào quy trình duyệt phát hành

- Đóng gói GitHub Action và mẫu GitLab CI. Gắn báo cáo với commit và phiên bản suite, tóm tắt kết quả trên PR và cho nhóm chọn lỗi nào chặn merge.
- Tận dụng báo cáo HTML hiện có. Thêm phần tóm tắt cho người duyệt nghiệp vụ và JUnit để CI hiển thị kết quả. Xem xét PDF khi khách cần lưu theo quy trình nội bộ.
- Khi có nhu cầu dùng theo nhóm, lưu lịch sử kiểm thử và ghi nhận ai đã duyệt sai khác nào, vào lúc nào, cho bản phát hành nào.

### Mức 4 · Điều kiện mua và triển khai

- CLI đã chạy offline. Bổ sung tài liệu bảo mật cho cách chạy self-host, nguồn dữ liệu, che trường nhạy cảm, phân quyền artifact và retention.
- Giữ lõi Apache 2.0. Chuẩn bị hợp đồng hỗ trợ với phạm vi và SLA theo năng lực, cùng hóa đơn phù hợp khi bán tại Việt Nam.
- Có 1–2 case study từ quy trình thật, công bố khi khách cho phép. Đo số giờ QA, sai khác quan trọng phát hiện trước deploy và mức độ tự chạy lại ở lần sửa tiếp theo.

### Thứ tự đề xuất

1. **Nâng cấp Camunda Migration Analyzer hiện có (`orvex analyze`).** Báo theo phần tử và thuộc tính, phân loại hỗ trợ, cần sửa và cần đối chứng. Thêm gợi ý xử lý và dùng báo cáo làm đầu vào cho gói đánh giá migration **5–20 triệu đồng** theo phạm vi. Đây là giá thử.
2. **Đã triển khai vòng lặp có giới hạn trong Verify và FEEL** cho chuỗi, boolean và điều kiện kết hợp. Kiểm chứng thêm trên các model pilot.
3. **Đã đóng gói CI và đưa kết quả lên PR.** GitHub Action và mẫu GitLab CI lưu HTML kể cả khi vi phạm policy. Cấu hình merge check theo [hướng dẫn CI](verify.md#ci).
4. **Đã triển khai [sinh ca từ ngưỡng số nguyên](verify.md#generate-boundary-cases)** trong CLI, API và Verify Dashboard. Tiếp theo là nhập ca từ lịch sử Camunda đã ẩn danh.

Chạy song song kế hoạch 30 ngày bên dưới. Phỏng vấn 10 đội, xin 5 model đã ẩn danh kèm kết quả mong đợi và thử dùng báo cáo tương thích trên các model đó. Dùng lỗi thực tế để quyết định thứ tự mở rộng BPMN và DMN.

## Thử trong 30 ngày

Phỏng vấn 10 nhóm, xin 5 mô hình đã ẩn danh cùng kết quả mong đợi. Đo thời gian tự mở model đầu tiên, lỗi phổ biến và công sửa tay. Demo lại với 3 nhóm và thử chốt 1 báo cáo có phí. Nếu khách chỉ muốn giữ nguyên Java delegate, ưu tiên dịch vụ kiểm thử chuyển C7 sang fork. Nếu nhu cầu chính là workflow mới gọn nhẹ, ưu tiên runtime Go. Đây là mục tiêu kiểm chứng, chưa có khách hàng xác nhận.

## Giá thử và chi phí

- Đánh giá migration 5–20 triệu đồng theo phạm vi đã chốt. Triển khai ban đầu 3–10 triệu, hỗ trợ 3–20 triệu/tháng. Kiểm chứng qua báo giá và giờ thực làm trước khi nhận SLA.
- Gói cloud giả định 29/99/299 USD mỗi tháng. Với VPS 24 USD và backup tuần 20%, chi phí đã 28,80 USD trước DB rời, hỗ trợ và thuế. Gói 29 USD cần giới hạn tài nguyên hoặc hạ tầng dùng chung có cách ly tenant đã kiểm chứng.
- Mốc giá từng khảo sát tại DigitalOcean là 24 USD/tháng cho Basic 2 vCPU, 4 GiB và 126 USD cho General Purpose 4 vCPU, 16 GiB. Ba máy loại sau là 378 USD trước storage và DB. Chưa có báo giá Enterprise từ Camunda. Không suy ra mức tiết kiệm giữa một VPS và cụm HA. [VM](https://www.digitalocean.com/pricing/droplets) · [Backup](https://www.digitalocean.com/pricing/backups)
- Theo dõi lãi gộp mỗi khách sau hạ tầng, giờ hỗ trợ, phí dịch vụ và chi phí bán hàng. Một người sáng lập cần giới hạn số biến thể triển khai và khung giờ hỗ trợ.
