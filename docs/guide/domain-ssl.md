# Tên miền và SSL

Image nginx của CQA có thể cấp và gia hạn chứng chỉ Let's Encrypt bằng Lego. Khi không đặt `LEGO_DOMAIN`, nginx phục vụ HTTP. Khi có domain, nginx dùng HTTP-01 challenge trên cổng 80 rồi phục vụ HTTPS trên cổng 443.

## 1. Trỏ DNS

Tạo bản ghi `A` hoặc `AAAA` cho tên miền CQA về máy chủ. Trước khi xin chứng chỉ, kiểm tra DNS từ một mạng bên ngoài:

```bash
dig +short cqa.example.com A
dig +short cqa.example.com AAAA
```

Nếu dùng proxy CDN, kết quả có thể là IP của proxy. Khi đó hãy kiểm tra thêm cấu hình origin, chế độ SSL và khả năng chuyển tiếp HTTP-01 của nhà cung cấp.

## 2. Mở đường cho HTTP-01

- Cổng TCP 80 và 443 phải tới được container nginx.
- Không để một web server khác chiếm hai cổng này trên cùng IP.
- Domain phải trỏ đúng máy chủ trước lần cấp chứng chỉ đầu tiên.
- Nếu có NAT hoặc firewall, chuyển tiếp cả cổng 80 và 443.

Không bật HSTS ở một lớp proxy mới trước khi HTTPS của origin đã hoạt động ổn định.

## 3. Cấu hình nginx của CQA

Điền trong `.env`:

```text
LEGO_DOMAIN=cqa.example.com
LEGO_EMAIL=admin@example.com
```

Sau khi đổi biến môi trường, tạo lại container nginx để nó nhận giá trị mới:

```bash
docker compose up -d --force-recreate nginx
docker compose logs --tail=100 nginx
```

`docker compose restart nginx` chỉ khởi động lại container hiện có và không đảm bảo nạp biến môi trường vừa sửa.

Lần đầu, entrypoint chạy Lego để xin chứng chỉ. Ở các lần khởi động sau, nó kiểm tra gia hạn. Khi container tiếp tục chạy, vòng gia hạn kiểm tra mỗi 7 ngày và reload nginx sau khi gia hạn thành công.

## 4. Kiểm tra

```bash
curl --fail https://cqa.example.com/health
```

Kiểm tra thêm trên trình duyệt:

- chứng chỉ cấp cho đúng hostname;
- không có vòng lặp chuyển hướng;
- callback OAuth/webhook dùng đúng domain HTTPS;
- link trong thông báo dùng đúng URL công khai đã cấu hình trong ứng dụng.

## Chạy HTTP

Để trống `LEGO_DOMAIN` nếu chạy local, mạng nội bộ hoặc đã kết thúc TLS ở reverse proxy khác. Trong mô hình reverse proxy ngoài, proxy phải truyền đúng `Host` và `X-Forwarded-Proto` để cookie bảo mật và URL callback được tạo đúng.

## Lỗi thường gặp

| Hiện tượng | Kiểm tra |
|---|---|
| Không xin được chứng chỉ | DNS, cổng 80, firewall, NAT và log nginx |
| Domain đúng nhưng vào nhầm dịch vụ | Service khác đang giữ cổng 80/443 hoặc proxy trỏ sai origin |
| OAuth quay về HTTP | Reverse proxy chưa gửi `X-Forwarded-Proto: https` |
| Sửa `.env` nhưng nginx vẫn dùng domain cũ | Container chưa được tạo lại |
| Chứng chỉ không gia hạn | Container nginx không chạy liên tục, volume chứng chỉ bị thay hoặc HTTP-01 bị chặn |

Volume chứng chỉ phải được giữ qua các lần tạo lại container. Không xóa volume `lego_certs` trong lúc xử lý lỗi nếu chưa có lý do và bản sao lưu phù hợp.
