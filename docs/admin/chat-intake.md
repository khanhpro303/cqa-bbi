# Cách bot nhận tin

Trước khi agent đọc một tin nhắn, app phải biết cuộc chat đang mở hay đóng và bot có nên lên tiếng không. Phần này dùng một luật chung cho Zalo OA, khách OA chưa xác thực và Zalo cá nhân ở chế độ Chatbot.

Chỉnh ở **Agents AI › Kênh › Cách bot nhận tin**. Owner hoặc admin có quyền sửa Agents AI và xem AI Engines mới đổi được, người khác chỉ xem. Mỗi lần đổi có dòng **Đổi cách bot nhận tin** trong [Nhật ký hoạt động](/usage/activity-logs).

## Ba mức {#ba-muc}

| Mức | Ai theo cách mới |
|---|---|
| **Tắt** | Không ai. Bot chạy như trước |
| **Nhân viên** | Người nhắn là nhân viên đã xác thực |
| **Mọi người** | Cả nhân viên và khách |

Bật cho nhân viên trước, dùng thử vài ngày rồi mới bật cho mọi người. Tắt là về như cũ từ tin nhắn tiếp theo, không cần cập nhật app.

## Gõ từ khóa mở kèm câu hỏi {#tu-khoa-kem-cau-hoi}

Áp dụng cho chat riêng. Từ khóa đặt ở **Kênh chat › Cài đặt kênh › Chatbot & Session**.

| Người nhắn gõ | Khi tắt | Khi bật |
|---|---|---|
| `chào bull` | Mở phiên, gửi câu chào | Như cũ |
| `chào bull ơi, còn size L không` | Bot im | Mở phiên và trả lời luôn, không gửi câu chào |
| `còn size L không` lúc phiên đã đóng | Bot im | Như cũ: có đặt từ khóa thì ai cũng phải gõ |
| `chào bull` lúc phiên đang mở | Zalo cá nhân mở lại phiên và chào, Zalo OA đưa cho agent, khách OA chưa xác thực thì bot im | Như cũ |
| Từ khóa đóng, ví dụ `tạm biệt` | Đóng phiên | Như cũ. Phải gõ đúng y, `tạm biệt size M nha` không đóng phiên |

- Tin phải **bắt đầu** bằng từ khóa và sau từ khóa phải hết từ: `chào bullet` không tính.
- Phiên đang mở thì tin có từ khóa kèm câu hỏi là tin thường, không mở phiên mới.
- Gõ không dấu (`chao bull`) là một từ khóa khác. Muốn nhận cả hai thì điền `chào bull; chao bull`.
- Khách báo hàng lỗi ngay sau từ khóa thì bot ghi nhận, báo lại và mở phiên luôn.
- Các trường hợp không cần từ khóa từ trước vẫn vậy: trả lời tin giao việc, trả lời trợ lý riêng, duyệt email, duyệt ghi chú, khách đang thương lượng với agent bán hàng.
- **Trong nhóm không đổi.** Vẫn phải gọi tên, tag bot hoặc gõ đúng y từ khóa, hoặc bật [chế độ trợ lý nhóm](/admin/group-assistant).

### Ô từ khóa để trống {#tu-khoa-de-trong}

- **Zalo cá nhân**: không cần từ khóa, ai đã được [duyệt chat](/usage/personal-zalo#duyet-chat-va-nhom) nhắn riêng là bot trả lời.
- **Zalo OA, mức Tắt hoặc Nhân viên**: dùng từ khóa mặc định của hệ thống (`CHATBOT_SESSION_KEYWORD`, thường là `chào bull`). Ô hiện sẵn từ khóa đó bằng chữ mờ.
- **Zalo OA, mức Mọi người**: không cần từ khóa, ai nhắn riêng bot cũng trả lời, kể cả người lạ. Trong nhóm, từ khóa mặc định vẫn là một cách gọi bot như cũ.

Để không kênh nào tự đổi cách trả lời, app đã điền sẵn từ khóa mặc định vào các Zalo OA đang để trống, một lần. Zalo OA kết nối mới cũng được điền sẵn. Vì vậy đổi `CHATBOT_SESSION_KEYWORD` về sau chỉ có tác dụng với kênh kết nối sau đó; kênh đang có thì sửa trong cài đặt kênh. Khi bạn chọn **Mọi người**, app liệt kê các kênh còn để trống rồi mới hỏi xác nhận.

## Kiểm tra vì sao bot im {#vi-sao-bot-im}

Log của `cqa-app` ghi lý do bằng cùng một bộ mã ở mọi kênh: dòng `[intake]` khi mở phiên hoặc khi Zalo cá nhân im, dòng `[zalo-drop]` khi Zalo OA im.

| Mã | Nghĩa |
|---|---|
| `open_keyword` | Tin chỉ có từ khóa mở |
| `open_keyword_and_text` | Tin bắt đầu bằng từ khóa mở và có câu hỏi |
| `no_keyword_set` | Kênh không đặt từ khóa |
| `expected_reply` | Bot đang chờ câu trả lời này nên không cần từ khóa |
| `called` | Trong nhóm, tin gọi bot |
| `no_session` | Phiên đã đóng và tin không có từ khóa |
| `not_addressed` | Trong nhóm, tin không gọi bot |
| `end_keyword` | Từ khóa đóng |

## Internbot, Telegram, Hỏi CQA và MCP ngoài {#kenh-khac}

Zalo cá nhân ở chế độ Internbot không dùng từ khóa: nhân viên đã liên kết nhắn riêng là được trả lời. Telegram và Hỏi CQA không có từ khóa hay phiên phải mở: người đã đăng nhập nhắn là được trả lời. MCP ngoài chỉ cho công cụ khác đọc dữ liệu, không nhận tin nhắn nên không có phần này.
