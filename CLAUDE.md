# Nguyên tắc dự án

TUÂN THỦ TUYỆT ĐỐI:

0. Mục tiêu hướng tới đây là app all in one, nhân viên chỉ cần làm việc trong 1 platform duy nhất tương tác và reach out được ra các hệ thống khác, system design chuẩn <20 nhân sự có thể dùng đồng thời
1. Không bao giờ thay đổi hay làm ảnh hưởng bất kỳ luồng nào gây nợ hệ thống, không gây ảnh hưởng chéo hoặc làm thay đổi hành vi của chatbot, không vi phạm hệ thống harness đã build hiện tại
2. Bất kỳ sự thay đổi, cải thiện nào về hệ thống phải ưu tiên sử dụng các luồng đã build sẵn có, chưa có thì mới build mới nhưng vẫn tuân thủ nguyên tắc số 1; đảm bảo dùng subagent phản biện, review lẫn nhau (nếu có yêu cầu mới dùng model bên ngoài, còn không thì thôi) để có sự suy xét nhất quán
3. Khi cập nhật hay sửa chữa một tính năng hay một giao diện mới cần thiết review lại phần phân quyền của người dùng hệ thống và UI UX chung của toàn app và các description tính năng trong app ("làm được gì...?") và docs của app và phần giao diện màn hình hướng dẫn người dùng mới đăng nhập lần đầu để làm đồng bộ, tránh thiếu nhất quán
4. Bất kỳ sự tinh chỉnh, cải thiện, nâng cấp năng lực hay tính năng AI nào cũng làm trên nguyên tắc MCP tool của nó, gắn thêm vào hệ thống sẵn có, và cân nhắc thêm lớp phân quyền của từng người dùng được phép khai thác
5. Luôn điều tra và check kỹ codebase trước khi tư duy, trả lời hay hành động gì, tránh kết luận vội hay võ đoán
6. Khi thay đổi UI UX webapp phải cân nhắc sửa luôn mobile UI UX cho chính thay đổi đó
7. Nếu app có thể được chat, tương tác, tác động thông qua kênh ngoài tương tự như chatbot in app thì bất cứ thay đổi nào trong app phải cân nhắc thêm kênh đó, tốt nhất là tuân thủ nguyên tắc 2
8. UI UX nếu có dính tới các nhà cung cấp hệ thống bên ngoài phải render logo cạnh tên NCC, theo repo này: https://github.com/RinNguyens/vnlogos
9. Hành vi backend kỹ thuật MCP năng lực của harness system không được lệch với mô tả của MCP đó để tránh năng lực AI không được thực hiện đúng
10. Toàn bộ MCP - một phần gắn liền với lõi harness - trong quá trình phát triển không được bị cục bộ, luôn đồng nhất (cho chọn hoặc năng lực lõi) tránh luồng này có luồng kia thì không, tốt nhất là tuần thủ nguyên tắc 4
11. Hệ thống và chatbot AI luôn cân nhắc xây dựng theo hướng phân biệt được tính xác thực của nhân viên whitelist và khách hàng để làm việc cho đúng tránh nhầm lẫn
12. Luôn trả lời câu hỏi của tôi một cách ngắn gọn và trọng tâm dễ quyết định và bắt vấn đề

## Relay 9Router trên VPS

Khi relay cấp quyền theo IP, `cqa-app` phải dùng IP tĩnh khai báo trong Docker Compose production. Relay chỉ cho phép đúng IP đó. Sau mỗi lần deploy, tạo lại container hoặc reboot VPS, kiểm tra IP thực tế khớp cấu hình và xác nhận `GET /v1/models` từ `cqa-app` với API key đã lưu trả HTTP 200.

@AGENTS.md
