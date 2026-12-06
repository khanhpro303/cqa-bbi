// Member permission groups and job-title presets. Keys must match
// backend/db/models/permissions.go. Values: '' (none), 'r' (view), 'rw' (view + edit).

export interface PermissionGroup {
  key: string
  label: string
  hint: string
}

export const PERMISSION_GROUPS: PermissionGroup[] = [
  { key: 'channels', label: 'Kênh chat', hint: 'Danh sách kênh, kết nối, đồng bộ' },
  { key: 'messages', label: 'Hội thoại', hint: 'Tin nhắn, hồ sơ và phiên chat' },
  { key: 'service_quality', label: 'Chất lượng CSKH', hint: 'Báo cáo, đánh giá và hàng chờ Messenger. Sửa để đánh dấu đã xử lý và đồng bộ nhãn.' },
  { key: 'cases', label: 'Khiếu nại', hint: 'Ca khiếu nại trong Insights khách' },
  { key: 'reports', label: 'Báo cáo vận hành', hint: 'Xem báo cáo vận hành hằng ngày' },
  { key: 'jobs', label: 'Công việc', hint: 'Jobs phân tích, kết quả, xuất file' },
  { key: 'crm', label: 'CRM', hint: 'Nhóm, khách Zalo/Cloudify, chiến dịch (sửa = duyệt khách, gửi chiến dịch)' },
  { key: 'orders', label: 'Đơn hàng', hint: 'Theo dõi đơn, bằng chứng xác nhận' },
  { key: 'knowledge', label: 'Knowledge', hint: 'Tài liệu bot, tư vấn sản phẩm' },
  { key: 'ai_agents', label: 'Agents AI', hint: 'Agents, bộ điều phối, prompt AI Engine' },
  { key: 'sales_agents', label: 'Sales agent', hint: 'Tạo, sửa Sales agent và Bộ điều phối bán hàng, thử tư vấn' },
  { key: 'sales_missions', label: 'Nhiệm vụ bán hàng', hint: 'Giao nhiệm vụ bán hàng cho bot (sửa = giao, dừng, thử tư vấn)' },
  { key: 'logs', label: 'Nhật ký', hint: 'Nhật ký hoạt động, chi phí AI, thông báo' },
  { key: 'settings', label: 'Cấu hình hệ thống', hint: 'AI Engine, Model tác vụ, ERP, nhãn, Cài đặt, xem Người dùng' },
]

export interface PermissionPreset {
  key: string
  label: string
  permissions: Record<string, string>
}

export const PERMISSION_PRESETS: PermissionPreset[] = [
  {
    key: 'sales_cs_head',
    label: 'Trưởng phòng Sales/CS',
    permissions: { channels: 'r', messages: 'rw', service_quality: 'rw', cases: 'rw', reports: 'r', jobs: 'r', crm: 'rw', orders: 'rw', knowledge: 'rw', ai_agents: 'r', logs: 'r' },
  },
  {
    key: 'cs_staff',
    label: 'Nhân viên CS',
    permissions: { messages: 'rw', service_quality: 'rw', cases: 'rw', crm: 'r', orders: 'r', knowledge: 'r' },
  },
  {
    key: 'sales_staff',
    label: 'Nhân viên Sales',
    permissions: { messages: 'r', service_quality: 'r', cases: 'r', crm: 'r', orders: 'r' },
  },
]

/** A full permission map: every group present, missing ones empty. */
export function completePermissions(partial: Record<string, string> = {}): Record<string, string> {
  return Object.fromEntries(PERMISSION_GROUPS.map(g => [g.key, partial[g.key] || '']))
}

export function parsePermissions(raw: string | null | undefined): Record<string, string> {
  if (!raw) return completePermissions()
  try {
    return completePermissions(JSON.parse(raw))
  } catch {
    return completePermissions()
  }
}

export function presetPermissions(key: string): Record<string, string> | null {
  const preset = PERMISSION_PRESETS.find(p => p.key === key)
  return preset ? completePermissions(preset.permissions) : null
}

/** The preset whose permissions equal these exactly, or '' (custom). */
export function matchingPreset(perms: Record<string, string>): string {
  const full = completePermissions(perms)
  const match = PERMISSION_PRESETS.find(p => {
    const preset = completePermissions(p.permissions)
    return PERMISSION_GROUPS.every(g => preset[g.key] === full[g.key])
  })
  return match?.key || ''
}

export const DEFAULT_MEMBER_PRESET = 'cs_staff'
