# Tin báo nhân viên (nhóm nội bộ và tin nhắn riêng)

Mọi tin báo cho nhân viên đều gửi qua **Zalo OA**: vào một nhóm CRM nội bộ đã liên kết với OA, hoặc nhắn riêng một nhân viên trong whitelist Zalo OA. Kênh Zalo cá nhân và Internbot cũng gửi qua OA của nhóm hoặc nhân viên được chọn.

| Sự kiện | Nơi nhận | Cài đặt (Sửa kênh) | Mặc định |
|---|---|---|---|
| Khiếu nại mới, khách hỏi lại, lỗi tái diễn, chuyển luồng | Nhóm của luồng khiếu nại, không có thì nhóm bàn giao | Khiếu nại › Ghi khiếu nại thành case | Tắt |
| Khách yêu cầu gặp nhân viên | Người nhận Zalo của mục này hoặc nơi chuyển tiếp mặc định | Nhóm Zalo › Khi khách yêu cầu gặp nhân viên | Theo cấu hình |
| Câu hỏi bot tra cứu mà chưa trả lời được | Nhóm bàn giao, không có nhóm thì nhắn riêng từng nhân viên whitelist | Nhóm Zalo › Chuyển câu hỏi bot chưa trả lời được cho nhân viên | Tắt |
| AI bị lỗi | Người nhận Zalo của mục này hoặc nơi chuyển tiếp mặc định, thêm Telegram/email nếu có | Nhóm Zalo › Khi AI bị lỗi | Bật |
| Vấn đề nghiêm trọng khi tóm tắt phiên chat | Người nhận Zalo của mục này hoặc nơi chuyển tiếp mặc định | Nhóm Zalo › Gửi cảnh báo vấn đề từ tóm tắt phiên | Bật |
| Việc nội bộ mới | Người phụ trách, nhân viên của luồng, hoặc nhóm của luồng | Việc nội bộ › Báo việc nội bộ mới | Tắt |
| Bản nháp Internbot | Nhóm giám thị | Chung › Internbot | Theo cài đặt Internbot |
| Chiến dịch gửi lỗi | Nhóm cảnh báo chiến dịch | Nhóm Zalo › Cảnh báo chiến dịch | Tắt |

Trên Zalo OA và Zalo cá nhân, mỗi mục trên có thể chọn riêng một nhóm CRM nội bộ hoặc một nhân viên trong whitelist OA. Với cấu hình cũ, mỗi mục dùng nơi chuyển tiếp mặc định. Nếu chọn **Không gửi qua Zalo** cho cảnh báo lỗi AI, các đường gửi Telegram/email đã cấu hình vẫn hoạt động. Nơi chuyển tiếp mặc định vẫn dùng cho các luồng hiện có, gồm cả chuyển tin khách khi bot lỗi.

Tin báo đơn Cloudify, đối soát và chiến dịch gửi vào nhóm của **khách**, không phải nhóm nhân viên.

## Báo việc nội bộ mới

Việc nội bộ là các mục trên trang **Việc nội bộ**: nhân viên hoặc khách nhờ làm một việc cần theo dõi (soạn hàng, kiểm tồn, gọi xác nhận...). Bot tạo việc khi đọc tin trong nhóm hoặc chat riêng (Zalo OA, Zalo cá nhân, Internbot).

Cài đặt ở tab **Việc nội bộ** của Sửa kênh, riêng với khiếu nại và bàn giao, nhưng một luồng có thể dùng chung nhóm với luồng khiếu nại.

Khi có việc mới, ai được báo:

1. **Người phụ trách**: tin nhắn tag và giao việc cho một nhân viên thì người đó nhận tin riêng (công tắc *Nhắn riêng người phụ trách*, mặc định bật). Người đó phải có trong whitelist Zalo OA; người được biết trên Zalo cá nhân được nhắn qua mục whitelist OA của cùng tài khoản CQA.
2. Không nhắn được người phụ trách, hoặc việc chưa có người nhận: **nhân viên cụ thể** của luồng, không có thì **nhóm nội bộ** của luồng.
3. Luồng không chọn ai, hoặc việc không thuộc luồng nào: nơi nhận ở mục *Khi việc không thuộc luồng nào*.

Có từ 2 luồng thì AI đọc tên và chi tiết việc rồi chọn luồng theo tên và mô tả (prompt **Xếp việc nội bộ vào luồng**, AI Engine › Việc nội bộ). Chỉ 1 luồng thì không gọi AI. Nội dung tin sửa ở **Tin báo việc nội bộ mới** (cùng nhóm).

- *Luôn báo thêm vào nhóm của luồng*: nhóm cũng nhận tin khi đã nhắn riêng một người.
- *Báo cả việc bot chuyển cho nhân viên*: việc sinh ra khi bot chuyển khách cho nhân viên đã được báo vào nhóm bàn giao, nên mặc định không báo lại ở đây.

Mỗi việc chỉ báo một lần (ghi vào `last_alert_at` của việc). Gửi không được thì bỏ đánh dấu để lượt gửi lại của Zalo thử lại. Tin không bao giờ gửi ngược vào chính nhóm chat sinh ra việc. Mọi lần gửi được ghi vào nhật ký thông báo với nguồn `internal_work`.
