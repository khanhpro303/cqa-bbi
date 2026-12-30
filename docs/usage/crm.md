# CRM: nhóm Zalo và khách hàng

Trang **CRM** là nơi nối danh tính Zalo với mã khách hàng và nhóm phụ trách. Dữ liệu ở đây được dùng cho chatbot, tra cứu ERP, chiến dịch, đơn hàng và phân quyền theo nhóm.

## Quyền truy cập

- Cần quyền `crm:r` để xem các tab CRM.
- Cần quyền `crm:w` để tạo, sửa, lưu trữ nhóm, kích hoạt khách và thay đổi liên kết.
- Chủ workspace và quản trị viên có thêm các thao tác quản lý hàng loạt, liên kết nhóm Zalo cá nhân và gán chi nhánh KiotViet.
- Chỉ chủ workspace được xóa vĩnh viễn nhóm hoặc xóa cache phiên chat của nhóm.
- Người chỉ có quyền `orders:r` vẫn mở được tab **Theo dõi đơn hàng**, dù không có quyền xem các tab CRM khác.

## Danh bạ nhóm

Tab **Danh bạ nhóm** gồm nhóm đang hoạt động và nhóm đã lưu trữ.

Một nhóm CRM có thể chứa một hoặc nhiều mã khách hàng. Từ từng dòng nhóm, người có quyền phù hợp có thể:

- sửa tên, kênh, mã khách và loại nhóm;
- với nhóm nội bộ, bật hoặc tắt [Báo tiến độ việc ngay trong nhóm](../admin/dong-nghiep.md#trong-nhom) (chỉ chủ workspace và quản trị viên). Nhóm đang bật có dòng **Báo tiến độ việc trong nhóm** dưới tên;
- xem hoặc cập nhật thành viên;
- xem mã QR của nhóm OA;
- chọn chủ nhóm;
- cấu hình quyền ERP của nhóm;
- gán nhãn **Cần quản lý**;
- lưu trữ hoặc khôi phục nhóm.

Với nhóm Zalo cá nhân, đầu trang còn hiển thị tối đa 50 nhóm chưa gắn mã khách. Có thể tìm theo tên hoặc ID, phân loại từng nhóm hoặc dùng **Gắn mã hàng loạt**.

### Lưu trữ và xóa vĩnh viễn

**Lưu trữ** làm bot ngừng trả lời trong nhóm, tạm dừng lịch chiến dịch của nhóm và hủy giỏ hàng đang mở. Thành viên, cấu hình, lịch sử chat và đơn hàng vẫn được giữ, nên có thể khôi phục sau.

**Xóa vĩnh viễn** chỉ dành cho chủ workspace. Thao tác này xóa nhóm CRM, liên kết thành viên, mã khách, quyền ERP và lượt gửi chiến dịch của nhóm. Lịch sử chat, hồ sơ khách và đơn hàng vẫn được giữ theo mã khách. Với nhóm OA, chủ workspace có thể chọn giải tán luôn nhóm Zalo thật. Đây là thao tác không thể hoàn tác.

## Khách hàng Zalo

Tab **Khách hàng** hiển thị khách đã kích hoạt, gồm tên Zalo, số điện thoại liên kết, mã khách, Zalo User ID và thời điểm cập nhật.

- Mục **Chưa xác minh** giúp chủ workspace hoặc quản trị viên nối người nhắn với tài khoản CQA. Người có quyền sửa CRM cũng có thể gửi mã kích hoạt.
- Nhãn **Cần quản lý** có thể được gán trực tiếp hoặc kế thừa từ nhóm CRM.
- Chủ workspace hoặc quản trị viên có quyền sửa CRM có thể gán chi nhánh KiotViet.
- Người có quyền sửa CRM có thể chạy phân tích AI cho khách hoặc xóa liên kết khách.

## Khách hàng Cloudify và chờ duyệt

- **Khách hàng Cloudify** dùng để đối chiếu khách Cloudify với số điện thoại và liên kết cần thiết trong CRM.
- **Chờ duyệt** chứa khách đang chờ kích hoạt. Người có quyền sửa CRM có thể duyệt, xóa, xem QR hoặc tạo mã kích hoạt.

## Các tab nghiệp vụ khác

- **Theo dõi đơn hàng** dùng quyền `orders`. Quyền ghi đơn cho phép đính kèm bằng chứng xác nhận.
- **Khuyến mãi B2B** hiển thị chương trình từ Mini App hoặc web đại lý. Chủ workspace và quản trị viên quản lý cấu hình và đồng bộ.
- **Chiến dịch CRM** tạo lịch gửi tin, ưu đãi, nhắc công nợ và chăm sóc theo mốc Cloudify. Xem [Hướng dẫn chiến dịch CRM](./campaigns.md).

## Ví dụ

Một nhóm có tên “Đại lý Minh Phát” được gắn mã `KH-DEMO-001`. Khi nhân viên cấu hình đúng thành viên và quyền ERP, bot trong nhóm tra cứu theo phạm vi của mã này. Nếu nhóm tạm ngừng sử dụng, hãy **Lưu trữ** để giữ lịch sử và có thể khôi phục sau.

## Lưu ý

- Chỉ gắn mã khách sau khi đã đối chiếu đúng nhóm và đúng khách.
- Một nhóm Zalo cá nhân chỉ hiển thị trong tài khoản đã đồng bộ nhóm đó.
- Khi một thao tác không xuất hiện, kiểm tra vai trò và quyền `crm`, `orders` hoặc `ai_engines` của tài khoản.
