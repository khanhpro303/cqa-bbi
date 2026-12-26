# Cài đặt

CQA hiện gồm nhiều thành phần hơn bản phát hành ban đầu. Ngoài ứng dụng Go/Vue và MySQL, các luồng nhận tin, hàng đợi và tác vụ nền cần Redis. Một số tính năng còn cần kho dữ liệu bán hàng, Personal Zalo Gateway hoặc dịch vụ AI riêng.

Trang này mô tả cách chuẩn bị một bản cài mới từ mã nguồn. Nếu bạn đang vận hành CQA, hãy đọc [Cập nhật phiên bản](/guide/updates) trước khi thay đổi container.

## Thành phần tối thiểu

| Thành phần | Vai trò |
|---|---|
| Docker Engine và Docker Compose | Chạy ứng dụng và các dịch vụ phụ thuộc |
| MySQL 8 | Dữ liệu nghiệp vụ của CQA |
| Redis | Hàng đợi webhook, chatbot và tác vụ nền |
| Nginx | Reverse proxy HTTP/HTTPS |

Dung lượng cần thiết phụ thuộc số kênh, lịch sử tin nhắn, file đính kèm và các model được dùng. Hãy theo dõi CPU, RAM, ổ đĩa, dung lượng volume MySQL và Redis trên chính môi trường triển khai.

## Chuẩn bị mã nguồn

```bash
git clone https://github.com/khanhpro303/cqa-bbi.git
cd cqa-bbi
cp .env.example .env
```

Không commit file `.env`. File này chứa mật khẩu database, khóa mã hóa và thông tin kết nối dịch vụ.

## Cấu hình bắt buộc

Tạo các giá trị riêng cho từng môi trường:

```bash
openssl rand -hex 16  # DB_PASSWORD
openssl rand -hex 16  # MYSQL_ROOT_PASSWORD
openssl rand -hex 32  # JWT_SECRET
openssl rand -hex 16  # ENCRYPTION_KEY, 32 ký tự ASCII = 32 byte
```

Điền ít nhất các biến sau trong `.env`:

```text
DB_PASSWORD=<mật-khẩu-user-cqa>
MYSQL_ROOT_PASSWORD=<mật-khẩu-root-mysql>
JWT_SECRET=<chuỗi-tối-thiểu-32-ký-tự>
ENCRYPTION_KEY=<đúng-32-byte>
REDIS_URL=redis://:<mật-khẩu>@<redis-host>:6379/0
```

`POSTGRES_URL` không ngăn ứng dụng khởi động, nhưng các chức năng đọc kho bán hàng như gợi ý sản phẩm, ưu đãi chiến dịch và tra cứu khách ngoài cache sẽ không hoạt động khi thiếu biến này.

Xem [Biến môi trường](/reference/env-vars) để biết các nhóm cấu hình tùy chọn.

## Chuẩn bị Redis

File `docker-compose.yml` chính không tạo Redis. `REDIS_URL` phải trỏ tới một Redis mà container `app` truy cập được. Với môi trường CQA đang vận hành trên VPS, repository có file Compose và công cụ chuyển dữ liệu riêng. Xem [Redis của CQA](/admin/redis).

Không dùng `localhost` trong `REDIS_URL` để chỉ một container Redis khác. Bên trong container `app`, `localhost` chính là container ứng dụng.

## Chạy từ source

Trước khi chạy, kiểm tra cổng của `personal-zalo-gateway` trong bản Compose dùng để cài đặt. Cấu hình mẫu `3100:3100` mở cổng trên mọi giao diện mạng của máy chủ. Nếu chỉ app gọi gateway qua mạng nội bộ Compose, bỏ mục `ports` của riêng gateway trong bản triển khai. Nếu cần truy cập từ chính máy chủ, giới hạn ánh xạ thành `127.0.0.1:3100:3100`.

Sau khi chuẩn bị Redis, chạy các lệnh sau trong thư mục dự án. Compose khởi tạo MySQL và chờ kiểm tra sức khỏe trước khi chạy app.

```bash
docker compose config --quiet
docker compose build --build-arg VERSION="$(git rev-parse HEAD)"
docker compose up -d
docker compose ps
```

Dùng `config --quiet` để kiểm tra cấu hình mà không in các giá trị bí mật ra màn hình. Gắn mã commit lúc build giúp nhận biết bản app trong phản hồi kiểm tra sức khỏe.

Kiểm tra ứng dụng:

```bash
docker compose exec -T app wget -q -O- http://127.0.0.1:8080/health
docker compose logs --tail=100 app
```

Khi `/health` trả về JSON có `status: "ok"`, truy cập tên miền HTTPS đã cấu hình hoặc địa chỉ HTTP trong mạng thử nghiệm và hoàn tất trang **Thiết lập ban đầu**. API setup chỉ tạo tài khoản đầu tiên khi hệ thống chưa có user.

## Tự động cập nhật (tùy chọn) {#tu-đong-cap-nhat-tuy-chon}

Bản `docker-compose.hub.yml` không kèm Redis hay Personal Zalo Gateway. Không dùng tệp này thay trực tiếp cho bản cài từ mã nguồn. Bản này có Watchtower để theo dõi các image đã gắn label. Đây là lựa chọn vận hành, không phải điều kiện cài đặt. Chỉ bật khi đã có backup, cảnh báo sức khỏe và mốc image để rollback. Xem [Có nên tự động cập nhật?](/guide/updates#tu-dong-cap-nhat-tuy-chon) trước khi dùng tag tự cập nhật.

## Chạy trên máy cá nhân

Docker Desktop có thể dùng để đọc giao diện và thử luồng phát triển. Máy vẫn phải có Redis mà container truy cập được. Các webhook từ nền tảng bên ngoài cần một URL mà nền tảng đó gọi được, vì vậy `localhost` chỉ phù hợp cho những thao tác không cần callback từ Internet.

## Xem trạng thái và log

```bash
docker compose ps
docker compose logs --tail=200 app
docker compose logs --tail=200 nginx
```

Nếu app không lên, kiểm tra theo thứ tự:

1. `DB_PASSWORD`, `JWT_SECRET` và `ENCRYPTION_KEY` có hợp lệ không.
2. MySQL có ở trạng thái healthy không.
3. `REDIS_URL` có thể truy cập từ container `app` không.
4. Volume lưu file và database còn đủ dung lượng không.

## Dừng hoặc gỡ bản cài

```bash
docker compose down
```

Lệnh trên dừng container và giữ volume. Tham số `-v` xóa các volume do Compose quản lý, bao gồm dữ liệu MySQL và file lưu trữ. Chỉ dùng sau khi đã xác định đúng project Compose và có bản sao lưu đã kiểm tra phục hồi.

## Bước tiếp theo

- [Cập nhật phiên bản](/guide/updates)
- [Tên miền và SSL](/guide/domain-ssl)
- [Thiết lập ban đầu](/guide/initial-setup)
- [Redis của CQA](/admin/redis)
