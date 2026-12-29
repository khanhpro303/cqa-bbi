/**
 * The notices of "Báo đơn qua Zalo" as rows of the settings dialog: which
 * setting holds the words (field), which milestone sends them (kind), and how
 * the row looks. The kinds themselves live in cloudifyOrderWatchKinds.ts.
 */
interface NoticeRow {
  title: string
  label: string
  step?: string
  icon?: string
  placeholder?: string
  hint?: string
  testid?: string
}

export interface CloudifyNotice { field: string; row: NoticeRow }
export interface CloudifyMilestoneNotice extends CloudifyNotice { kind: string }

export const orderNotices: CloudifyMilestoneNotice[] = [
  { kind: 'created', field: 'template_created',
    row: { icon: 'mdi-cart-plus', title: 'Đơn mới', label: 'Mẫu tin: đơn mới' } },
  { kind: 'order_approved', field: 'template_order_approved',
    row: { step: 'TB1', title: 'Đơn đã duyệt, bắt đầu soạn', label: 'Thông báo 1 · Đơn đã duyệt, bắt đầu soạn', testid: 'template-order-approved' } },
  { kind: 'order_packed', field: 'template_order_packed',
    row: { step: 'TB2', title: 'Đã đóng gói, sẵn sàng giao', label: 'Thông báo 2 · Đã đóng gói, sẵn sàng giao', testid: 'template-order-packed' } },
  { kind: 'status_changed', field: 'template_status_changed',
    row: { icon: 'mdi-swap-horizontal', title: 'Đổi trạng thái', label: 'Mẫu tin: đổi trạng thái' } },
  { kind: 'updated', field: 'template_updated',
    row: { icon: 'mdi-pencil-outline', title: 'Đơn được sửa', label: 'Mẫu tin: đơn được sửa' } },
]

export const deliveryNotices: CloudifyMilestoneNotice[] = [
  { kind: 'delivery_started', field: 'template_delivery_started',
    row: { step: 'TB3.1', title: 'Đơn lên bảng kê, hàng đang giao', label: 'Thông báo 3.1 · Đơn lên bảng kê, hàng đang giao', testid: 'delivery-template-started',
      placeholder: 'Dạ đơn hàng {ma_don} của anh/chị đang được giao ạ.' } },
  { kind: 'delivery_carrier', field: 'template_delivery_carrier',
    row: { step: 'TB3.2', title: 'Đơn không có bảng kê, ĐVVC đã lấy hàng', label: 'Thông báo 3.2 · Đơn không có bảng kê, ĐVVC đã lấy hàng', testid: 'delivery-template-carrier',
      placeholder: 'GIAO HÀNG {ma_don}\nĐơn hàng {ma_don} của anh/chị đang trên đường vận chuyển.\nAnh/chị theo dõi Mã vận đơn: {ma_van_don} của ĐVVC: {nha_van_chuyen} để nắm thông tin ngày nhận hàng.',
      hint: 'Có thêm biến {ma_van_don} (mã vận đơn của hãng) và {link_theo_doi}; {nha_van_chuyen} là tên ĐVVC.' } },
  { kind: 'delivery_completed', field: 'template_delivery_completed',
    row: { step: 'TB4', title: 'Bảng kê hoàn thành, đơn đã được giao', label: 'Thông báo 4 · Bảng kê hoàn thành, đơn đã được giao', testid: 'delivery-template-completed',
      placeholder: 'Dạ đơn hàng {ma_don} của anh/chị đã được giao ạ.' } },
  { kind: 'delivery_status', field: 'template_delivery_status',
    row: { icon: 'mdi-swap-horizontal', title: 'Đổi trạng thái giao', label: 'Câu báo khách: đổi trạng thái giao' } },
]

export const ownerNotices: { title: string; notices: CloudifyNotice[] }[] = [
  { title: 'Trong nhóm, không giá', notices: [
    { field: 'template_group_created',
      row: { icon: 'mdi-cart-plus', title: 'Đơn mới', label: 'Trong nhóm (không giá): đơn mới', testid: 'template-group-created' } },
    { field: 'template_group_updated',
      row: { icon: 'mdi-pencil-outline', title: 'Đơn được sửa', label: 'Trong nhóm (không giá): đơn được sửa' } },
  ] },
  { title: 'Tin riêng cho chủ nhóm, có giá', notices: [
    { field: 'template_owner_created',
      row: { icon: 'mdi-cart-plus', title: 'Đơn mới', label: 'Tin riêng cho chủ nhóm (có giá): đơn mới', testid: 'template-owner-created' } },
    { field: 'template_owner_updated',
      row: { icon: 'mdi-pencil-outline', title: 'Đơn được sửa', label: 'Tin riêng cho chủ nhóm (có giá): đơn được sửa' } },
  ] },
]
