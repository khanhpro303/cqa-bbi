// Member permission groups and job-title presets. Keys must match
// backend/db/models/permissions.go. Values: '' (none), 'r' (view), 'rw' (view + edit).

export interface PermissionGroup {
  key: string
  label: string
  hint: string
  protected?: boolean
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
  { key: 'ai_agents', label: 'Gợi ý sản phẩm', hint: 'Cấu hình, theo dõi và làm mới gợi ý sản phẩm' },
  { key: 'sales_missions', label: 'Nhiệm vụ bán hàng', hint: 'Giao nhiệm vụ bán hàng cho bot (sửa = giao, dừng, thử tư vấn)' },
  { key: 'logs', label: 'Nhật ký', hint: 'Nhật ký hoạt động, chi phí AI, thông báo' },
  { key: 'settings', label: 'Cài đặt hệ thống', hint: 'Cài đặt chung, lịch làm việc, địa bàn, thông báo, danh sách người dùng và kết nối AI ngoài (MCP)' },
  { key: 'ai_engines', label: 'AI Engines', hint: 'Langflow, prompt hệ thống, tích hợp ERP, KiotViet và SePay MCP', protected: true },
  { key: 'ai_agent_management', label: 'AI Agents', hint: 'Agent, bộ điều phối, gán kênh và công cụ của bot', protected: true },
  { key: 'ai_configuration', label: 'Cấu hình AI', hint: 'Kết nối nhà cung cấp, model, định tuyến dự phòng và chế độ phân tích', protected: true },
  { key: 'sales_agent_management', label: 'Sales agent', hint: 'Agent và bộ điều phối bán hàng', protected: true },
  { key: 'personal_assistants', label: 'Trợ lý cá nhân', hint: 'Trang Trợ lý của tôi: tự tạo trợ lý AI riêng và giao việc (sửa = tạo, giao việc, gửi file cho trợ lý đọc). Có tốn chi phí AI.', protected: true },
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
  return Object.fromEntries(PERMISSION_GROUPS.map(g => [g.key, typeof partial[g.key] === 'string' ? partial[g.key] : '']))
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
