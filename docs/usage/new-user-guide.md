# Hướng dẫn cho người dùng mới

Lần đầu đăng nhập, trang chủ của công ty tự mở cửa sổ **Hướng dẫn sử dụng**. Cửa sổ liệt kê những phần người đó dùng nhiều nhất, theo đúng quyền được cấp, rồi dẫn đi từng bước trên màn hình thật.

## Khi nào tự mở

- Chỉ tự mở một lần cho mỗi tài khoản. Bấm **Bắt đầu**, **Để sau** hoặc đóng cửa sổ đều tính là đã xem, kể cả khi đổi máy.
- Tài khoản đã từng đăng nhập trước khi có tính năng này không tự mở.
- Vào thẳng một trang khác, ví dụ từ link công việc trong Zalo, thì chưa mở. Hướng dẫn chờ tới khi vào trang chủ.

## Xem lại

- Bấm tên của bạn ở cuối menu, chọn **Xem hướng dẫn**.
- Hoặc vào **Cài đặt** → **Trợ giúp** → **Hướng dẫn sử dụng**, nếu bạn có quyền vào Cài đặt.

Khi xem lại, có thể chọn một phần để xem riêng. Phần đã xem có dấu tích trên trình duyệt đó.

## Khi đang xem

| Thao tác | Kết quả |
|----------|---------|
| Bấm vào vùng sáng, hoặc phím Esc | Hướng dẫn thu nhỏ để bạn dùng thử. Bấm **Tiếp tục hướng dẫn** để quay lại đúng bước. |
| Phím ← → | Lùi hoặc tới một bước. |
| **Mục lục** | Quay về danh sách các phần. |

## Thêm phần mới vào hướng dẫn

Dành cho người phát triển. Thêm một mục trong `frontend/src/components/guide/chapters.ts`, chữ trong `frontend/src/i18n/guide-vi.ts` và `guide-en.ts`, rồi gắn `data-guide="<tên>"` lên phần cần chiếu sáng. Hướng dẫn chỉ đưa ra những trang có trong menu của người xem. Test `guide-chapters.spec.ts` báo lỗi khi thiếu một trong ba thứ trên.
