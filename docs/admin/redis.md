# Redis của CQA trên VPS

App dùng Redis cho hàng đợi, phiên chat và khoá xử lý tin. Mỗi tin nhắn hỏi Redis
nhiều lần nối tiếp nhau, nên Redis phải nằm gần app. Redis chạy bằng
`docker-compose.redis.yml`, là project Compose riêng (`cqa-redis`), nên deploy app
không tạo lại hay xoá nó. Redis không mở cổng ra ngoài, chỉ app trong cùng mạng
Docker nối vào được.

- Mật khẩu: `/home/karien/.cqa-redis.env`, script tự tạo.
- Dữ liệu: volume `cqa-redis_data`, ghi xuống đĩa mỗi giây (AOF).
- Bộ nhớ: tối đa 256 MB (`REDIS_MAXMEMORY`). Đầy thì Redis từ chối ghi, không tự
  xoá việc đang chờ.

## Chuyển từ Redis ở xa về VPS

Chạy trên VPS, trong thư mục code của app, sau khi image có `/app/redis-copy` đã lên:

```bash
bash scripts/redis_on_vps.sh prepare --exclude 'rq:*'
bash scripts/redis_on_vps.sh switch --exclude 'rq:*'
```

`prepare` bật Redis mới và chép thử, app vẫn chạy bình thường. Nó in số khoá theo
tiền tố: khoá của dự án khác dùng chung Redis cũ thì thêm `--exclude '<tiền tố>:*'`.
`switch` dừng app, chép thật, đổi `REDIS_URL` trong `.env` rồi bật lại app. Nếu app
không khoẻ, script tự trả `REDIS_URL` cũ và bật lại. Redis cũ chỉ bị đọc.

Sau khi app đã chạy trên Redis mới thì đừng đổi `REDIS_URL` về Redis cũ: hàng đợi ở
đó đã cũ, tin đã xử lý có thể chạy lại.
