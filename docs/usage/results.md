# Kết quả phân tích

Mở **Tác vụ AI**, chọn một tác vụ QC hoặc phân loại. Trang chi tiết hiển thị thống kê, xu hướng, kết quả và lịch sử chạy.

## Số liệu tổng quan

Với QC, các thẻ cho biết số hội thoại đã đánh giá, tỷ lệ đạt, số vi phạm và điểm trung bình. Kết quả **Bỏ qua** không tham gia các phép tính này.

Với phân loại, các thẻ cho biết tổng hội thoại, số đã phân loại và số bị bỏ qua.

Mặc định trang gom kết quả mới nhất của từng hội thoại qua mọi lần chạy. Vì vậy, chạy lại một hội thoại sẽ thay bản cũ của hội thoại đó trong phần tổng quan.

## Tab Kết quả

::: details Ví dụ kết quả ở giao diện cũ
![Kết quả đánh giá QC](/screenshots/ket-qua-cong-viec-danh-gia.png)

![Kết quả phân loại](/screenshots/ket-qua-cong-viec-phan-loai.png)
:::

Bạn có thể đổi giữa dạng thẻ và bảng, sau đó lọc như sau.

- QC có Tất cả, Không đạt, Đạt và Bỏ qua.
- Phân loại có Đã phân loại, Tất cả, Bỏ qua và bộ lọc theo nhãn.

Mở một hội thoại để đọc diễn biến chat và đánh giá cạnh nhau. Phần QC hiển thị kết luận, điểm, từng vi phạm, mức độ, bằng chứng, giải thích và gợi ý nếu có. Phần phân loại hiển thị các nhãn cùng nội dung giải thích. Nút **Xem tại Tin nhắn** mở đúng hội thoại trong màn Tin nhắn.

::: tip Xem một lần chạy cụ thể
Vào tab **Lịch sử chạy** và bấm **Xem kết quả** ở một dòng. Khi đó tab Kết quả chỉ hiển thị dữ liệu của lần chạy đã chọn. Bấm **Xem tất cả kết quả** để quay về dữ liệu mới nhất của từng hội thoại.
:::

## Tab Lịch sử chạy

Mỗi dòng cho biết thời gian, trạng thái, số hội thoại đã phân tích, số đạt hoặc có nhãn, số vấn đề và lỗi nếu có.

Các trạng thái thường gặp gồm đang chạy, thành công, hoàn thành một phần, đã hủy và lỗi. Nếu không tìm thấy hội thoại phù hợp, trang hiện **Không có dữ liệu** cùng lý do thay vì coi đó là một lỗi phân tích.

## Xuất dữ liệu

Nút **CSV** và **Excel** tổng hợp kết quả của tác vụ theo từng hội thoại, vượt ngoài 10 dòng đang xem. Một hội thoại được phân tích nhiều lần vẫn có thể chỉ có một dòng trong tệp. File gồm thông tin hội thoại, thời điểm, kết quả, nhãn hoặc vi phạm và nội dung liên quan tùy loại tác vụ.

Không đưa file xuất chứa nội dung khách hàng lên nơi công khai. Phân quyền và xử lý file theo quy định dữ liệu của công ty.

## Hai thao tác xóa khác nhau

| Nút | Dữ liệu bị xóa | Dữ liệu được giữ |
| --- | --- | --- |
| Xóa tất cả kết quả | Kết quả đánh giá, chi phí AI và lịch sử thông báo của tác vụ | Lịch sử chạy |
| Xóa lịch sử chạy | Lịch sử chạy, kết quả, chi phí AI và lịch sử thông báo của tác vụ | Cấu hình tác vụ |

Cả hai đều cần quyền xóa Tác vụ AI và không thể hoàn tác. Xóa kết quả không xóa hội thoại gốc ở màn Tin nhắn.
