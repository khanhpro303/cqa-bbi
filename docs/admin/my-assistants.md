# Trợ lý của tôi

Mỗi nhân viên tự tạo các trợ lý AI riêng: đặt tên, viết lời dặn, chọn công cụ,
chọn model và mức chi phí, chọn trợ lý nào được giao việc cho trợ lý nào. Trợ lý
nhận việc, tự làm, chia việc cho nhau, hỏi lại khi thiếu thông tin và trả kết
quả ngay trên trang.

Trợ lý riêng dùng chung một lõi với agent của công ty: cùng bảng `ai_agents`,
cùng bộ chạy [Giao việc](./agent-tasks.md), cùng công cụ và cùng bộ kiểm quyền.
Phần khác nằm ở chủ sở hữu (`owner_user_id`) và giới hạn dành riêng.

## Bật cho nhân viên

1. **Agents AI** đang bật, và công ty có khóa của ít nhất một nhà cung cấp AI.
2. **Owner** vào **Người dùng**, cấp quyền **Trợ lý cá nhân** (Sửa) cho từng người,
   kể cả admin. Quyền này mặc định tắt và không nằm trong mẫu công việc nào, vì trợ
   lý tốn chi phí AI và làm việc bằng quyền của người đó. Như các quyền AI khác, admin
   không cấp được quyền này và không đặt lại được mật khẩu của người đang có nó.
3. Mở menu **Trợ lý của tôi**.

## Người tạo chọn gì

| Phần | Ghi chú |
| --- | --- |
| Tên, mô tả | Mô tả là câu mà các trợ lý khác đọc để biết nên giao việc gì |
| Lời dặn | Prompt của trợ lý, không có mẫu ghi sẵn trong code |
| Công cụ | Các công cụ chạy được khi giao việc. Công cụ cần quyền mà người đó chưa có thì bị khóa và ghi rõ quyền còn thiếu |
| Model | Nhà cung cấp mà công ty đã có khóa, model bất kỳ của nhà cung cấp đó |
| Chi phí tối đa một việc | Để 0 là dùng mức chung ở Giới hạn; không vượt quá mức quản trị đặt |
| Được giao việc cho | Chỉ các trợ lý khác của chính người đó. Trợ lý điều phối là trợ lý được giao việc cho các trợ lý còn lại |

## Ai thấy và làm được gì

| Vai | Làm được |
| --- | --- |
| Người tạo | Sửa, xóa trợ lý; giao việc, trả lời, duyệt email, dừng việc; xem trực tiếp từng bước |
| Đồng nghiệp | Không thấy trợ lý và việc của người khác |
| Người có quyền AI Agents | Xem việc của trợ lý riêng ở **Giao việc → Trợ lý riêng** và dừng được. Không giao, không trả lời thay. Việc có dữ liệu khách chỉ xem được khi họ có quyền với dữ liệu đó |
| Owner, admin có quyền AI Agents | Như trên, thêm xem từng bước chạy ở **Phiên agent** theo quyền của trang đó |
| Người có quyền Nhật ký | Chỉ thấy ai tạo, sửa, giao lúc nào và model, không thấy tên trợ lý hay tên việc |

- Trợ lý làm việc thay cho người tạo, nên chỉ đọc được dữ liệu mà người đó được
  xem trên app. Mỗi lượt chạy kiểm tra lại quyền; mất quyền thì việc dừng. Mất quyền
  với dữ liệu mà một việc đã đọc thì chính người đó cũng chỉ còn thấy tên và trạng
  thái của việc.
- Trợ lý riêng không trả lời chat, không vào Bộ điều phối và không hiện ở danh
  sách agent của công ty.
- Xóa một người khỏi công ty thì xóa luôn các trợ lý của người đó và dừng việc đang mở.

## Giới hạn

Owner / admin đặt ở **Agents AI → Giao việc → Giới hạn**.

| Giới hạn | Mặc định | Tối đa |
| --- | --- | --- |
| Trợ lý riêng của một nhân viên | 3 | 20 |
| Việc mở cùng lúc của một nhân viên | 2 | 20 |
| Chi phí cao nhất một việc (USD) | 5 | 100 |

Các giới hạn chung của Giao việc (số tầng, số lượt, số lần gọi tool...) áp dụng
cho cả trợ lý riêng. Việc của trợ lý riêng chạy ở hàng đợi riêng
(`agent_tasks_personal`), nên không chiếm lượt chạy của việc công ty. Báo cáo nặng
trên Cloudify thì mọi việc giao dùng chung một làn, tách khỏi chat, nên các việc
cùng tra có thể chờ nhau.

Chi phí ghi vào nhật ký chi phí AI với tác vụ `agent_task`, kèm trợ lý và người
giao. Model chưa có trong bảng giá và nhà cung cấp không báo chi phí thì trần chi
phí tính tạm theo 5 USD một triệu token vào và 25 USD một triệu token ra, để trần
vẫn có tác dụng; nhật ký chi phí vẫn ghi 0 như các tác vụ khác.

Trần chi phí của trợ lý riêng được kiểm trước mỗi lần gọi AI, tính chung cho cả
việc và các việc con đang chạy cùng lúc: chạm trần thì lượt đó dừng, việc hỏi có
nâng ngân sách không. Chi phí của một lần gọi chỉ biết sau khi gọi, nên mỗi lượt
đang chạy có thể vượt trần bằng một lần gọi. Nâng ngân sách một lần là đủ cho cả
việc: mọi trợ lý đã dừng vì chạm trần làm lại lượt vừa dừng. Việc của agent công ty
vẫn kiểm trước mỗi lượt chạy.

Người giao trả lời khi lượt vừa hỏi còn chưa kết thúc hẳn thì lượt mới chờ lượt
đó xong rồi mới chạy (thường vài giây), để câu trả lời không bị mất. Máy chủ khởi
động lại đúng lúc đó thì có thể chờ tới 6 phút.

Xóa trợ lý thì việc đang mở của trợ lý đó dừng; việc đã xong vẫn còn.

Trước khi quay lại phiên bản chưa có trang này, dừng hết việc đang mở của trợ lý
riêng: phiên bản cũ không biết trợ lý có chủ và sẽ chạy tiếp như việc của công ty.

## API

Dưới `/api/v1/tenants/:id/my-assistants`, quyền `personal_assistants`. Mọi route
chỉ trả và sửa trợ lý của người đang đăng nhập.

- `GET`: `{assistants, work}`; `work` là việc đang mở của từng trợ lý.
- `GET /options`: công cụ, nhà cung cấp, giới hạn đang áp dụng.
- `POST`, `PUT /:assistantId`: tạo, sửa. Lỗi `invalid_agent` kèm `field`;
  `too_many_assistants` khi đủ số trợ lý.
- `DELETE /:assistantId`.

Việc của trợ lý đi qua cùng API [Giao việc](./agent-tasks.md#api) với `scope=mine`.
