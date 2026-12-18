export const orderNoticeKinds = [
  { value: 'created', title: 'Đơn mới', badgeTitle: 'đơn mới' },
  { value: 'order_approved', title: 'Đã duyệt, bắt đầu soạn', badgeTitle: 'đã duyệt' },
  { value: 'order_packed', title: 'Đã đóng gói', badgeTitle: 'đã đóng gói' },
  { value: 'status_changed', title: 'Đổi trạng thái', badgeTitle: 'đổi trạng thái' },
  { value: 'updated', title: 'Đơn được sửa', badgeTitle: 'sửa đơn' },
]

export const deliveryNoticeKinds = [
  { value: 'delivery_started', title: 'Đơn lên bảng kê (đang giao)', badgeTitle: 'đang giao' },
  { value: 'delivery_carrier', title: 'ĐVVC đã lấy hàng (đơn không có bảng kê)', badgeTitle: 'ĐVVC lấy hàng' },
  { value: 'delivery_completed', title: 'Bảng kê hoàn thành (đã giao)', badgeTitle: 'đã giao' },
  { value: 'delivery_status', title: 'Đổi trạng thái giao', badgeTitle: 'đổi trạng thái giao' },
]
