# Phân loại hội thoại bằng tag Pancake

CQA có thể đếm hội thoại Messenger theo tag mà nhân viên gắn trong Pancake. Tính năng này không dùng AI và không gắn, sửa hoặc xóa tag trên Pancake.

::: info Token này còn dùng để trả lời khách
Page access token đã lưu cũng cho nhân viên có quyền Sửa **Hội thoại** [trả lời khách Messenger từ CQA](./messages.md#messenger-qua-pancake), và giúp tin mới của Fanpage về CQA nhanh hơn. Xóa token thì cả hai việc này dừng theo.
:::

Mỗi Fanpage chỉ dùng một nguồn phân loại tại một thời điểm, **Meta** hoặc **Pancake**. Nguồn mặc định của workspace là nguồn đang được bật trên nhiều Fanpage hoạt động hơn. Khi bằng nhau, CQA mở Meta. Mỗi người vẫn có thể đổi nguồn đang xem trong tab trình duyệt.

## Chuẩn bị

- Fanpage Facebook đã kết nối và có hội thoại trong CQA.
- Page access token trong **Pancake → Cài đặt → Công cụ**.
- User access token trong **Pancake → Tài khoản → Cài đặt cá nhân** nếu muốn nhận thay đổi gần thời gian thực.
- Quyền **Chất lượng CSKH · Xem** để xem báo cáo và **Chất lượng CSKH · Sửa** để yêu cầu đối soát tag.
- Quyền **Cài đặt hệ thống · Sửa** để lấy danh mục và chỉnh ánh xạ tag. Chỉ Owner lưu hoặc thay token.

Token được mã hóa và không hiện lại sau khi lưu. User token dùng chung cho các Fanpage trong cùng workspace. Giao diện hiện cảnh báo khi token thiếu hoặc kết nối thời gian thực chưa sẵn sàng.

## Cấu hình một Fanpage

1. Vào **Chất lượng CSKH**, bấm **Phân loại**.
2. Chọn nguồn **Pancake** và chọn một Fanpage cụ thể.
3. Nếu Fanpage đang bật nguồn Meta, tắt cấu hình Meta trước.
4. Owner dán và lưu **Page access token**. CQA thử token với Pancake ngay lúc này: Pancake không nhận thì báo lỗi dưới ô nhập và giữ nguyên token cũ. Lưu **User access token** nếu dùng cập nhật gần thời gian thực; token này không được thử khi lưu, xem trạng thái kết nối ngay bên dưới.
5. Bấm **Lấy danh mục tag từ Pancake**.
6. Ánh xạ tag vào ba nhóm **Phù hợp**, **Chưa phù hợp** và **Tiềm năng**. Một tag chỉ được nằm trong một nhóm.
7. Bật **Phân loại bằng tag Pancake**, rồi lưu cấu hình.
8. Bấm **Đối soát tag** cho lượt đọc đầu tiên.

Tag đã có sẵn khi CQA tiếp nhận hội thoại được khóa khỏi danh sách theo dõi. Cơ chế này giữ các tag nguồn hoặc quảng cáo riêng khỏi ba nhóm vận hành.

## Cách đọc số liệu

| Trạng thái | Ý nghĩa |
| --- | --- |
| **Phù hợp / Chưa phù hợp / Tiềm năng** | Hội thoại có tag thuộc đúng một nhóm đã cấu hình. |
| **Chưa phân loại** | Dữ liệu tag còn mới và không có tag thuộc ba nhóm. |
| **Xung đột tag** | Có tag thuộc từ hai nhóm trở lên. Nhân viên cần sửa trong Pancake. |
| **Chưa xác định** | Chưa cấu hình, chưa đọc được tag, đọc lỗi hoặc dữ liệu đã cũ. |

Khách có tag trên Pancake nhưng chưa khớp với hội thoại trong CQA được báo riêng. CQA không tự tạo hội thoại để làm cho hai bên khớp nhau.

## Đối soát và cập nhật

- **Đối soát tag** yêu cầu đọc lại dữ liệu Pancake cho Fanpage đang chọn.
- **Làm mới số liệu** chỉ tải dữ liệu CQA đã lưu.
- Khi kết nối thời gian thực hoạt động, giao diện hiển thị trạng thái và thời điểm sự kiện gần nhất.
- Nếu kết nối thời gian thực tắt hoặc mất kết nối, lượt đối soát định kỳ vẫn là nguồn sửa sai. Thời gian xuất hiện tag mới vì thế có thể chậm hơn.

Không coi cảnh báo trong giao diện là thông báo gửi ra email, Messenger hoặc Pancake. CQA chỉ hiển thị trạng thái và số đếm trên màn hình.

## Xử lý lỗi nhanh {#xu-ly-loi-nhanh}

| Hiện tượng | Cách kiểm tra |
| --- | --- |
| Báo “Chưa lưu: Pancake không nhận token này” | Lấy lại **Page access token** của đúng Fanpage đang chọn ở **Pancake → Cài đặt → Công cụ**. Hay nhầm với User access token hoặc token của Facebook. Vẫn lỗi thì kiểm tra tài khoản Pancake còn quyền trên Fanpage đó. |
| Báo “Chưa lưu: chưa hỏi được Pancake” | Pancake đang bận hoặc mất kết nối. Chờ ít phút rồi lưu lại. |
| Trả lời khách báo “Pancake không nhận token của Fanpage này” | Token đã lưu không còn dùng được, thường vì có người tạo token mới trong Pancake. Owner lưu token mới, rồi người viết tin bấm **Gửi lại** ở tin lỗi. |
| Không lấy được danh mục tag | Kiểm tra Page token đúng Fanpage, rồi lưu token mới và thử lại. |
| Nút đối soát bị khóa | Kiểm tra quyền Sửa của Chất lượng CSKH, chọn một Fanpage đang hoạt động và kiểm tra Page token đã lưu. |
| Cảnh báo Meta đang bật | Tắt theo dõi Meta của Fanpage trước khi bật Pancake. |
| Websocket chờ hoặc mất kết nối | Kiểm tra User token và trạng thái kết nối. Tiếp tục dùng đối soát để cập nhật. |
| Nhiều hội thoại “Chưa xác định” | Xem trạng thái đối soát, lỗi từng phần và độ mới dữ liệu trước khi kết luận nhân viên chưa gắn tag. |

Xem thêm [Chất lượng CSKH Messenger](./service-quality.md), [nhãn Meta Inbox](./meta-inbox-labels.md) và [ghi chú kỹ thuật về nguồn Pancake](../Pancake-Tags.md).
