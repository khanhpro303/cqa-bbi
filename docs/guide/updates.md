# Cập nhật phiên bản

CQA chạy migration database khi app khởi động. Vì vậy một lần cập nhật cần được xem như thay đổi ứng dụng và dữ liệu, kể cả khi chỉ thay image container.

## Trước khi cập nhật

1. Ghi lại image hoặc commit đang chạy để có mốc khôi phục.
2. Sao lưu MySQL và các volume chứa file người dùng.
3. Xác minh bản sao lưu có thể đọc hoặc phục hồi trên môi trường thử nghiệm.
4. Đọc thay đổi của phiên bản mới, nhất là biến môi trường, migration và dịch vụ phụ thuộc.
5. Kiểm tra dung lượng đĩa trước khi pull hoặc build image mới.

Không thay image, xóa container cũ và dọn image rollback trong cùng một bước. Hãy giữ lại mốc khôi phục cho tới khi kiểm tra xong bản mới.

## Bản cài dùng image

Chỉ áp dụng khi bản triển khai hiện tại đã khai báo image và đúng các volume, mạng và dịch vụ phụ thuộc. Giữ nguyên bộ tệp Compose của bản đang chạy. Bản `docker-compose.hub.yml` trong repo không kèm Redis hoặc Personal Zalo Gateway.

Trong thư mục triển khai, với các dịch vụ đã chọn đúng phiên bản cần dùng, kiểm tra cấu hình trước khi tải image.

```bash
docker compose config --quiet
docker compose pull
docker compose up -d
docker compose ps
```

Sau đó kiểm tra:

```bash
docker compose exec -T app wget -q -O- http://127.0.0.1:8080/health
docker compose logs --tail=200 app
```

`docker compose up -d` tạo lại service khi image hoặc cấu hình thay đổi. Dữ liệu chỉ được giữ khi Compose vẫn trỏ đúng volume cũ.

## Bản cài build từ source

Kiểm tra `git status --short` và chọn đúng commit cần triển khai. Chỉ build khi mã nguồn đã ở đúng phiên bản, không có thay đổi ngoài dự kiến. Ghi lại kết quả `git rev-parse HEAD` để đối chiếu.

```bash
git rev-parse HEAD
docker compose config --quiet
docker compose build --build-arg VERSION="$(git rev-parse HEAD)"
docker compose up -d
docker compose exec -T app wget -q -O- http://127.0.0.1:8080/health
```

Chờ app khởi động và hoàn tất migration trước khi kết luận về kết quả kiểm tra. Khi bỏ qua tham số build `VERSION`, Dockerfile dùng `v1`, không đủ để xác định commit.

## Kiểm tra sau cập nhật

- Đối chiếu `status: "ok"` và `version` trong JSON của `/health` với bản đã build. Nếu có SSL, kiểm tra thêm đường dẫn HTTPS thực tế. HTTP trả chuyển hướng 301 chưa cho biết app đã sẵn sàng.
- Container `app`, `nginx`, `db` và Redis đều healthy hoặc running theo cấu hình.
- Log app không có lỗi migration, MySQL, Redis hoặc khóa mã hóa.
- Đăng nhập được và mở đúng workspace.
- Thử một luồng đọc an toàn thuộc tính năng quan trọng của môi trường đó.
- Worker đã đăng ký với Redis nếu môi trường dùng webhook hoặc tác vụ nền.

Giao diện tự tải lại khi gặp bundle JavaScript cũ, nhưng vẫn nên mở lại trang sau khi bản mới đã healthy.

## Có nên tự động cập nhật? {#tu-dong-cap-nhat-tuy-chon}

`docker-compose.hub.yml` có Watchtower và chỉ theo dõi các service có label tương ứng. Cơ chế này kiểm tra image định kỳ rồi có thể tạo lại `app` và `nginx`.

Tự động cập nhật phù hợp khi bạn đã có:

- backup tự động và cảnh báo sức khỏe;
- quy trình xử lý migration thất bại;
- image được ghim và kiểm thử theo chính sách phát hành của bạn;
- người chịu trách nhiệm kiểm tra sau cập nhật.

Không nên coi việc tự pull tag `latest` là một quy trình rollback. Muốn khôi phục chắc chắn, cần biết chính xác image cũ, cấu hình cũ và trạng thái database tương thích.

## Khi bản mới không healthy

1. Dừng việc dọn image và volume.
2. Đọc log app, MySQL, Redis và nginx.
3. Xác định lỗi xảy ra trước hay sau migration.
4. Khôi phục image/cấu hình theo mốc đã ghi lại.
5. Chỉ phục hồi database từ backup khi đã xác định migration làm dữ liệu không còn tương thích.

Không dùng `docker compose down -v` để rollback. Lệnh đó xóa volume và làm mất dữ liệu mà rollback cần dùng.
