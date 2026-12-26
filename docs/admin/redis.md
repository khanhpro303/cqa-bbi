# Redis của CQA

CQA dùng Redis cho hàng đợi Asynq, khóa xử lý và trạng thái tạm thời của nhiều luồng chatbot. Redis cần độ trễ thấp và nên nằm gần app. Nếu app không kết nối được Redis, tiến trình khởi động hiện tại dừng. Nếu webhook Zalo không có hàng đợi khả dụng, tin có thể không được xử lý.

## Kiến trúc trong repository

`docker-compose.redis.yml` tạo một project Compose riêng tên `cqa-redis`:

- image mặc định `redis:8.12.2-alpine`;
- yêu cầu mật khẩu;
- bật AOF và ghi mỗi giây;
- dùng chính sách `noeviction` để không tự xóa task khi đầy;
- không publish cổng Redis ra host;
- nối vào mạng Docker của app;
- giới hạn dữ liệu mặc định `256mb`, container `512m`.

Project Redis tách khỏi project app để đợt triển khai image không vô tình tạo lại hoặc xóa Redis.

## Biến cấu hình

| Biến | Mặc định | Ghi chú |
|---|---|---|
| `REDIS_URL` | `redis://localhost:6379/0` | URL app dùng; trong container phải trỏ tới hostname Redis thật |
| `REDIS_PASSWORD` | Bắt buộc với Compose Redis | Nằm trong file env riêng của project Redis |
| `REDIS_MAXMEMORY` | `256mb` | Khi đầy, Redis từ chối ghi |
| `CQA_REDIS_IMAGE` | `redis:8.12.2-alpine` | Có thể ghim image đã kiểm thử |
| `CQA_APP_NETWORK` | `cqa-personal-zalo_default` | Mạng Docker external nối Redis với app |

Giữ file chứa `REDIS_PASSWORD` ngoài repository, quyền đọc tối thiểu và có trong quy trình backup bí mật.

## Cài mới

Khi dùng Redis riêng theo file Compose trong repo, tạo trước mạng của app. Với bản cài mới, đã có `.env` ở thư mục dự án, có thể tạo container MySQL mà chưa khởi động dịch vụ.

```bash
docker compose -f docker-compose.yml create db
docker inspect cqa-db --format '{{json .NetworkSettings.Networks}}'
```

Kiểm tra tên mạng trong kết quả. Nếu đã có mạng, dùng luôn tên mạng mà app tham gia. Khai báo đúng tên đó trong `CQA_APP_NETWORK` cùng mật khẩu `REDIS_PASSWORD` ngẫu nhiên dạng hex trong file env riêng của Redis, ví dụ `/srv/secrets/cqa-redis.env`. Hai biến đều cần được truyền cho project Redis.

```bash
docker compose --env-file /srv/secrets/cqa-redis.env -f docker-compose.redis.yml up -d --wait
docker compose --env-file /srv/secrets/cqa-redis.env -f docker-compose.redis.yml ps
```

Khi Redis đã healthy, đặt `REDIS_URL` trong `.env` của app với cùng mật khẩu rồi tiếp tục [cài ứng dụng](/guide/installation). Nếu đã có Redis đang xử lý việc, xem phần chuyển dữ liệu dưới đây trước khi thay URL.

Ví dụ dạng URL trong cùng mạng Docker:

```text
redis://:<password>@cqa-redis:6379/0
```

Không publish cổng 6379 ra Internet. Không đặt mật khẩu thật trực tiếp trong tài liệu, ticket hoặc lệnh có thể bị ghi vào shell history.

## Chuyển từ Redis hiện có

Repository có `scripts/redis_on_vps.sh` dành cho môi trường đang chạy. Script có hai pha:

- `prepare` khởi chạy Redis mới, sao chép thử rồi xóa bản thử. App vẫn dùng Redis cũ.
- `switch` dừng app, sao chép lần cuối, thay đúng một dòng `REDIS_URL`, bật app và kiểm tra health cùng worker registration.

Script có rollback tự động về URL cũ nếu app mới không healthy. Redis nguồn chỉ được đọc.

Trước khi dùng, đặt rõ các đường dẫn của môi trường thay vì dựa vào giá trị mặc định trong script:

```bash
export CQA_ROOT=/srv/cqa
export CQA_BACKUP_ROOT=/srv/cqa-backups
export CQA_REDIS_ENV=/srv/secrets/cqa-redis.env
```

Sau đó chạy từ phiên quản trị được kiểm soát:

```bash
bash scripts/redis_on_vps.sh prepare
bash scripts/redis_on_vps.sh switch
```

Nếu Redis nguồn dùng chung với project khác, phải xác định prefix cần loại trừ trước khi sao chép. Script đã tự loại các heartbeat worker `asynq:servers*` và `asynq:workers*`. Chỉ thêm `--exclude` khi đã kiểm kê key và biết prefix thuộc hệ thống khác.

Sau khi switch, không đổi thủ công về Redis cũ. Queue cũ đã ngừng nhận task mới và replay có thể làm chạy lại công việc đã xử lý.

## Kiểm tra sau thay đổi

- Container `cqa-redis` healthy.
- Container app có đúng `REDIS_URL` mong đợi.
- `/health` của app trả thành công.
- App không restart loop.
- Có worker đăng ký trong tập Asynq server.
- Log không có lỗi kết nối, xác thực hoặc `OOM command not allowed`.

## Khi Redis đầy

Với `noeviction`, lệnh ghi mới bị từ chối thay vì xóa task cũ. Hãy kiểm tra nguồn tăng dữ liệu, task lỗi/retry, lịch sử queue và dung lượng ổ đĩa trước khi tăng `REDIS_MAXMEMORY`. Việc tăng giới hạn cần đi cùng giới hạn RAM của container và dung lượng AOF.

Không chạy `FLUSHALL` trên Redis đang hoạt động. Công cụ chuyển đổi chỉ flush Redis đích trong các điểm đã kiểm soát của chính quy trình chuyển dữ liệu.
