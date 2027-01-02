// Member permission groups and job-title presets. Keys must match
// backend/db/models/permissions.go. Values: '' (none), 'r' (view), 'rw' (view + edit).

import { ZALO_LOGO_URL } from './channel'

/** How the groups are laid out on screen, in this order. */
export const PERMISSION_AREAS = ['customers', 'sales', 'operations', 'system', 'ai'] as const

export interface PermissionGroup {
  key: string
  label: string
  hint: string
  icon: string
  /** The mark of the provider it is about, in place of the icon. */
  logo?: string
  area: (typeof PERMISSION_AREAS)[number]
  protected?: boolean
}

export const PERMISSION_GROUPS: PermissionGroup[] = [
  { key: 'channels', label: 'Kênh chat', icon: 'mdi-message-processing-outline', area: 'operations', hint: 'Danh sách kênh, kết nối, đồng bộ' },
  { key: 'messages', label: 'Hội thoại', icon: 'mdi-forum-outline', area: 'customers', hint: 'Tin nhắn, hồ sơ và phiên chat (sửa = trả lời khách từ CQA bằng Zalo của chính mình và các kênh ngoài Zalo, kể cả nhờ bot Zalo gửi hoặc hẹn giờ, xuất hội thoại, duyệt tin agent soạn để trả lời khách)' },
  { key: 'company_zalo', label: 'Nhắn bằng Zalo công ty', icon: 'mdi-message-reply-text-outline', logo: ZALO_LOGO_URL, area: 'customers', hint: 'Tự nhắn khách bằng bot Zalo và Zalo OA của công ty từ trang Tin nhắn, Hỏi CQA hay khi nhờ bot Zalo gửi, kể cả tin agent soạn mà mình duyệt (cần Sửa ở đây và ở Hội thoại). Zalo của chính mình không cần quyền này. Chiến dịch và nhiệm vụ bán hàng theo quyền riêng.' },
  { key: 'service_quality', label: 'Chất lượng CSKH', icon: 'mdi-star-check-outline', area: 'customers', hint: 'Báo cáo, đánh giá và hàng chờ Messenger. Sửa để đánh dấu đã xử lý và đồng bộ nhãn.' },
  { key: 'cases', label: 'Khiếu nại', icon: 'mdi-alert-circle-outline', area: 'customers', hint: 'Ca khiếu nại trong Quản trị (sửa = xử lý ca, duyệt khiếu nại do trợ lý riêng soạn)' },
  { key: 'reports', label: 'Báo cáo vận hành', icon: 'mdi-chart-box-outline', area: 'operations', hint: 'Xem báo cáo vận hành hằng ngày' },
  { key: 'jobs', label: 'Công việc', icon: 'mdi-briefcase-outline', area: 'operations', hint: 'Jobs phân tích, kết quả, xuất file' },
  { key: 'crm', label: 'CRM', icon: 'mdi-account-heart-outline', area: 'customers', hint: 'Nhóm, khách Zalo/Cloudify, chiến dịch (sửa = duyệt khách, gửi chiến dịch, duyệt tin cho khách do trợ lý riêng soạn)' },
  { key: 'orders', label: 'Đơn hàng', icon: 'mdi-package-variant-closed', area: 'sales', hint: 'Theo dõi đơn, bằng chứng xác nhận (sửa = tải bằng chứng, duyệt đơn do trợ lý riêng soạn)' },
  { key: 'dropship', label: 'Giao hàng Dropship', icon: 'mdi-truck-fast-outline', area: 'sales', hint: 'Vận đơn và hành trình (sửa = tạo vận đơn, xem giá, gán khách cho vận đơn). Kết nối hãng và thu phí vẫn do Owner, Admin.' },
  { key: 'knowledge', label: 'Knowledge', icon: 'mdi-book-open-variant', area: 'operations', hint: 'Tài liệu bot, tư vấn sản phẩm' },
  { key: 'ai_agents', label: 'Gợi ý sản phẩm', icon: 'mdi-lightbulb-on-outline', area: 'sales', hint: 'Cấu hình, theo dõi và làm mới gợi ý sản phẩm' },
  { key: 'sales_missions', label: 'Nhiệm vụ bán hàng', icon: 'mdi-bullseye-arrow', area: 'sales', hint: 'Giao nhiệm vụ bán hàng cho bot (sửa = giao, dừng, thử tư vấn)' },
  { key: 'work_suggestions', label: 'Đề xuất hôm nay', icon: 'mdi-calendar-star', area: 'operations', hint: 'Trong Hỏi CQA: mỗi ngày AI xem app bằng đúng quyền của người đó rồi đề xuất việc nên làm cho riêng họ (đọc nhóm nội bộ cần thêm Xem ở Hội thoại). Sửa = nhờ app làm, đánh dấu đã làm hoặc không cần. Mỗi người được cấp là thêm một lượt AI xem, có tốn chi phí AI. Cài đặt vẫn do Owner, Admin.' },
  { key: 'logs', label: 'Nhật ký', icon: 'mdi-history', area: 'system', hint: 'Nhật ký hoạt động, chi phí AI, thông báo' },
  { key: 'settings', label: 'Cài đặt hệ thống', icon: 'mdi-cog-outline', area: 'system', hint: 'Cài đặt chung, lịch làm việc, địa bàn, thông báo, danh sách người dùng và kết nối AI ngoài (MCP)' },
  { key: 'ai_engines', label: 'AI Engines', icon: 'mdi-engine-outline', area: 'ai', hint: 'Sức khoẻ chatbot, prompt tác vụ, bộ nhớ, tích hợp ERP, KiotViet và SePay MCP', protected: true },
  { key: 'ai_agent_management', label: 'AI Agents', icon: 'mdi-robot-outline', area: 'ai', hint: 'Agent, bộ điều phối, gán kênh và công cụ của bot', protected: true },
  { key: 'ai_configuration', label: 'Cấu hình AI', icon: 'mdi-tune-variant', area: 'ai', hint: 'Kết nối và tình trạng nhà cung cấp (gồm cảnh báo khi đang lỗi), model, định tuyến dự phòng và chế độ phân tích', protected: true },
  { key: 'sales_agent_management', label: 'Sales agent', icon: 'mdi-robot-happy-outline', area: 'ai', hint: 'Agent và bộ điều phối bán hàng', protected: true },
  { key: 'personal_assistants', label: 'Trợ lý cá nhân', icon: 'mdi-account-star-outline', area: 'ai', hint: 'Trang Trợ lý của tôi: tự tạo trợ lý AI riêng và giao việc (sửa = tạo, giao việc, gửi file cho trợ lý đọc). Có tốn chi phí AI.', protected: true },
  { key: 'app_chat_telegram', label: 'Hỏi CQA qua Telegram', icon: 'mdi-send-circle-outline', area: 'ai', hint: 'Tự kết nối bot Telegram riêng để chat với Hỏi CQA (cần Sửa). Trả lời theo đúng quyền của người đó, nhưng nội dung đi qua Telegram.', protected: true },
  { key: 'second_brain', label: 'Train second brain', icon: 'mdi-brain', area: 'ai', hint: 'Nhắn Hỏi CQA hoặc chatbot Zalo để thêm, sửa ghi chú trong kho Google Drive của công ty, kể cả nạp từ file (cần Sửa). Đọc được AGENTS, MEMORY và phần mục lục người đó được xem. Bot chỉ ghi khi người đó xác nhận.', protected: true },
]

export interface PermissionPreset {
  key: string
  label: string
  icon: string
  permissions: Record<string, string>
}

export const PERMISSION_PRESETS: PermissionPreset[] = [
  {
    key: 'sales_cs_head',
    label: 'Trưởng phòng Sales/CS',
    icon: 'mdi-account-tie-outline',
    permissions: { channels: 'r', messages: 'rw', company_zalo: 'rw', service_quality: 'rw', cases: 'rw', reports: 'r', jobs: 'r', crm: 'rw', orders: 'rw', dropship: 'rw', knowledge: 'rw', ai_agents: 'r', logs: 'r' },
  },
  {
    key: 'cs_staff',
    label: 'Nhân viên CS',
    icon: 'mdi-headset',
    permissions: { messages: 'rw', company_zalo: 'rw', service_quality: 'rw', cases: 'rw', crm: 'r', orders: 'r', dropship: 'r', knowledge: 'r' },
  },
  {
    key: 'sales_staff',
    label: 'Nhân viên Sales',
    icon: 'mdi-shopping-outline',
    permissions: { messages: 'r', service_quality: 'r', cases: 'r', crm: 'r', orders: 'r', dropship: 'r' },
  },
  {
    key: 'warehouse_head',
    label: 'Trưởng kho',
    icon: 'mdi-warehouse',
    permissions: { dropship: 'rw' },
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

/** The preset whose permissions equal these, or '' (custom). What only the owner grants is in no preset and does not count. */
export function matchingPreset(perms: Record<string, string>): string {
  const full = completePermissions(perms)
  const match = PERMISSION_PRESETS.find(p => {
    const preset = completePermissions(p.permissions)
    return PERMISSION_GROUPS.every(g => g.protected || preset[g.key] === full[g.key])
  })
  return match?.key || ''
}

/** The groups one can edit for a user with this role; only an owner grants the protected ones. */
export function permissionFeatures(role: string | undefined, owner: boolean): PermissionGroup[] {
  if (role !== 'member' && role !== 'admin') return []
  return PERMISSION_GROUPS.filter(group => group.protected ? owner : role === 'member')
}

export const DEFAULT_MEMBER_PRESET = 'cs_staff'
