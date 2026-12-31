// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import { reactive } from 'vue'
import ActivityLogs from '../views/ActivityLogs.vue'
import LogActor from '../components/activity-logs/LogActor.vue'
import { AREA_GROUPS, areaOf, eventTitle, eventTone, type ActivityLog } from '../components/activity-logs/events'
import { tellStory } from '../components/activity-logs/story'
import viMessages from '../i18n/vi'
import enMessages from '../i18n/en'

const api = vi.hoisted(() => ({ get: vi.fn() }))
const store = vi.hoisted(() => ({ value: undefined as unknown as { users: unknown[]; fetchUsers: (id: string) => Promise<void> } }))
vi.mock('../api', () => ({ default: api }))
vi.mock('vue-router', () => ({ useRoute: () => ({ params: { tenantId: 't1' } }) }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ tenantPerms: { role: 'member' } }) }))
vi.mock('../stores/users', () => ({ useUserStore: () => store.value }))

const lan = { user_id: '11111111-1111-4111-8111-111111111111', email: 'lan@bbi.vn', name: 'Nguyễn Thị Lan', role: 'admin', permissions: '', avatar: '' }
const i18n = createI18n({ legacy: false, locale: 'vi', messages: { vi: viMessages, en: enMessages } })
const { t, te } = i18n.global as unknown as { t: (key: string, params?: Record<string, unknown>) => string; te: (key: string) => boolean }
const teller = { t, te, locale: 'vi', person: (id: string) => id === lan.user_id ? lan.name : '' }
const entry = (action: string, detail = '', error_message = ''): ActivityLog => ({ id: '1', created_at: '2026-12-25T00:27:44Z', action, detail, error_message })
const tell = (action: string, detail = '', error = '') => tellStory(entry(action, detail, error), teller)

describe('what an entry says', () => {
  it.each([
    ['job.run.completed', "Job 'Phân tích Messenger': 0 analyzed, 0 passed, 0 issues, 0 errors",
      { subject: 'Phân tích Messenger', text: 'Không có hội thoại nào được phân tích.', tone: 'quiet' }],
    ['job.run.completed', "Job 'CSKH': 12 analyzed, 8 passed, 5 issues, 1 errors",
      { subject: 'CSKH', text: 'Đã phân tích 12 hội thoại, ghi nhận 5 vấn đề hoặc nhãn, 1 hội thoại lỗi.', tone: 'warning' }],
    ['job.run.completed', "Job 'CSKH': 0 analyzed, 0 passed, 0 issues, 9 errors", { subject: 'CSKH', tone: 'error' }],
    ['job.run.completed', "Job 'SP': completed, Đã đồng bộ 90 sản phẩm từ ERP (cache AI: 80)", { subject: 'SP', text: 'Đã lấy 90 sản phẩm từ ERP, 80 sản phẩm sẵn sàng cho AI tra cứu.' }],
    ['job.run.completed', "Job 'Gợi ý': Gợi ý sản phẩm lỗi: mất kết nối", { subject: 'Gợi ý', text: 'Gợi ý sản phẩm lỗi: mất kết nối', tone: 'error' }],
    ['job.run.completed', "Job 'Báo cáo': Báo cáo ngày 2026-12-24: 8 hội thoại Zalo, 2 Fanpage, gửi 1/2 nơi nhận",
      { subject: 'Báo cáo', text: 'Báo cáo ngày 2026-12-24: 8 hội thoại Zalo, 2 Fanpage, gửi 1/2 nơi nhận', tone: 'warning' }],
    ['job.run.completed', "Job 'Báo cáo': Báo cáo ngày 2026-12-24: 8 hội thoại Zalo, 2 Fanpage, gửi 0/2 nơi nhận",
      { subject: 'Báo cáo', text: 'Báo cáo ngày 2026-12-24: 8 hội thoại Zalo, 2 Fanpage, gửi 0/2 nơi nhận', tone: 'error' }],
    ['job.run.completed', "Job 'Đối soát': Gửi đối soát tháng 11/2026: đã gửi 0/5 khách, 5 lỗi", { subject: 'Đối soát', text: 'Gửi đối soát tháng 11/2026: đã gửi 0/5 khách, 5 lỗi', tone: 'error' }],
    ['job.run.completed', "Job 'Đối soát': Kiểm tra file tháng 11/2026: 2/5 khách sẵn sàng", { subject: 'Đối soát', text: 'Kiểm tra file tháng 11/2026: 2/5 khách sẵn sàng', tone: 'warning' }],
    ['job.run.completed', "Job 'Đối soát': Gửi đối soát tháng 11/2026: đã gửi 9/9 khách", { subject: 'Đối soát', text: 'Gửi đối soát tháng 11/2026: đã gửi 9/9 khách' }],
    ['job.run.started', "Job 'Phân tích Messenger': started analysis (max=0, full=true)", { subject: 'Phân tích Messenger', text: 'Bắt đầu phân tích hội thoại.' }],
    ['job.run.started', "Job 'Thử': started analysis (max=5, full=false)", { subject: 'Thử', text: 'Bắt đầu phân tích, tối đa 5 hội thoại.' }],
    ['job.run.started', "Job 'Đối soát': bắt đầu gửi đối soát theo lịch", { subject: 'Đối soát', text: 'Bắt đầu gửi đối soát theo lịch' }],
    ['job.create', "Tạo job 'CSKH' (loại: qc_analysis, lịch: after_sync)", { subject: 'CSKH', text: 'Loại: Phân tích chất lượng CSKH. Lịch: Sau mỗi lần đồng bộ.' }],
    ['job.create', "Tạo job 'Tiền về' (loại: sepay_transfer_notify, lịch: event)", { subject: 'Tiền về', text: 'Loại: Báo tiền chuyển khoản. Lịch: Khi có sự kiện.' }],
    ['job.update', 'Cập nhật job, trường đổi: schedule_cron, name, schedule_type', { text: 'Đã lưu cài đặt của tác vụ.' }],
    ['recommend.schedule.updated', 'Lịch làm mới gợi ý sản phẩm: 30 1 * * *', { text: 'Hàng ngày lúc 01:30.' }],
    ['recommend.schedule.updated', 'Lịch làm mới gợi ý sản phẩm: 0 */6 * * *', { text: 'Lịch tuỳ chỉnh: 0 */6 * * *.' }],
    ['job.delete', 'Deleted job: CSKH cũ', { subject: 'CSKH cũ' }],
    ['job.debt_reminder_send', '{"customer_code":"KH01","status":"unconfirmed"}', { text: 'Zalo chưa xác nhận đã gửi cho khách KH01.', tone: 'warning' }],
    ['sync.completed', "Sync 'BBI Shop': 4 conversations, 20 messages (3 new)", { subject: 'BBI Shop', text: '4 hội thoại trong lượt này, 3 tin nhắn mới.' }],
    ['sync.completed', "Sync 'BBI Shop': 4 conversations, 20 messages (0 new) (Thủ công bởi a@b.vn)", { subject: 'BBI Shop', text: '4 hội thoại trong lượt này, không có tin nhắn mới.', tone: 'quiet' }],
    ['channel.create', "Tạo kênh 'BBI Shop' (loại: facebook)", { subject: 'BBI Shop', text: 'Facebook Fanpage.' }],
    ['channel.toggle_auto_reply', "Channel 'BBI Shop': auto_reply true→false", { subject: 'BBI Shop', text: 'Đã tắt chatbot.', tone: 'warning' }],
    ['channel.purge_conversations', 'Purged all conversations: BBI (cũ) (12 conversations, 3400 messages)', { subject: 'BBI (cũ)', text: 'Đã xoá 12 hội thoại và 3.400 tin nhắn.' }],
    ['campaign.status_changed', "Chiến dịch 'Tết': trạng thái draft→active", { subject: 'Tết', text: 'Từ Nháp sang Đang chạy.' }],
    ['campaign.send_now', 'Gửi chiến dịch ngay: 3 thành công, 0 lỗi', { text: 'Gửi chiến dịch ngay: 3 thành công, 0 lỗi' }],
    ['campaign.send_now', 'Gửi chiến dịch ngay: 3 thành công, 0 lỗi, 2 AI giữ lại', { text: 'Gửi chiến dịch ngay: 3 thành công, 0 lỗi, 2 AI giữ lại', tone: 'warning' }],
    ['campaign.auto_paused', "Chiến dịch 'Tết' tự chuyển sang tạm dừng: kênh gửi đã bị xoá", { subject: 'Tết', text: 'Kênh gửi đã bị xoá.' }],
    ['mcp.revoked', 'Thu hồi kết nối MCP: Claude của Lan', { subject: 'Claude của Lan' }],
    ['crm_group.create', "Tạo nhóm GMF 'Đại lý Huế' (zalo_group_id=g1, nội bộ=false, khách=KH01)", { subject: 'Đại lý Huế', text: 'Khách KH01.' }],
    ['crm_group.create', 'Liên kết nhóm Zalo cá nhân "Kho \\"A\\"" (zalo_group_id=g1, nội bộ=true, khách=)', { subject: 'Kho "A"', text: 'Nhóm nội bộ.' }],
    ['crm_group.delete', "Xoá vĩnh viễn nhóm 'Cũ' (zalo_group_id=g1, khách=KH02), đã giải tán nhóm Zalo", { subject: 'Cũ', text: 'Khách KH02. Đã giải tán nhóm trên Zalo.' }],
    ['crm_group.restore', "Khôi phục nhóm 'Cũ' (zalo_group_id=g1)", { subject: 'Cũ', text: '' }],
    ['erp.exclusion.imported', 'Imported exclusions: added=3 removed=1 skipped=2 cache_rows=900', { text: 'Thêm 3, bớt 1, bỏ qua 2.' }],
    ['erp.toggle_active', 'ERP public bot: →true', { text: 'Đã bật ERP cho chatbot khách hàng.' }],
    ['ai.model_changed', 'AI model: →gpt-5', { text: 'Từ chưa đặt sang gpt-5.' }],
    ['ai.agent_updated', 'sales tools=search_products,order_cart prompt=ab12', { subject: 'sales', text: 'Dùng 2 công cụ.' }],
    ['ai.task_prompt_rule_deleted', '"Xưng hô" (task=casual, disabled=false, position=1, hash=ab) → (rỗng)', { subject: 'Xưng hô' }],
    ['user.role_changed', `Đổi vai trò user ${lan.user_id}: member→admin`, { subject: 'Nguyễn Thị Lan', text: 'Từ Member sang Admin.' }],
    ['user.removed', 'Gỡ user 22222222-2222-4222-8222-222222222222 khỏi tenant', { subject: 'Một người dùng' }],
    ['user.login', 'Login from 1.2.3.4 | Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/140.0 Safari/537.36', { text: 'Bằng Chrome trên macOS, từ địa chỉ IP 1.2.3.4.' }],
    ['user.login_failed', 'Đăng nhập thất bại (wrong_password) từ IP 1.2.3.4', { text: 'Sai mật khẩu, từ địa chỉ IP 1.2.3.4.' }],
    ['knowledge.document_uploaded', 'Bảng giá (Tết) (public, 2097152 bytes)', { subject: 'Bảng giá (Tết)', text: '2.0 MB. Người đọc: Khách và nhân viên.' }],
    ['knowledge.document_updated', '[2025] Chính sách đổi trả', { text: '[2025] Chính sách đổi trả' }],
    ['knowledge.vector_index.error', 'Tự thử lại sau khoảng 30s: Bảng giá', { subject: 'Bảng giá', text: 'Sẽ tự thử lại sau khoảng 30 giây.' }],
    ['knowledge.vector_index.error', 'Tự thử lại sau khoảng 1h5m0s: Bảng giá', { subject: 'Bảng giá', text: 'Sẽ tự thử lại sau khoảng 65 phút.' }],
    ['agent_sessions.retention', '{"steps_days":14,"runs_days":90}', { text: 'Giữ từng bước 14 ngày, giữ phiên 90 ngày.' }],
    ['agent_sessions.retention', '{"steps_days":0,"runs_days":90}', { text: 'Đã lưu cài đặt mới.' }],
    ['agent_sessions.retention', '{"steps_days":0,"runs_days":0}', { text: 'Dùng thời gian lưu mặc định.' }],
    ['agent_sessions.delete', '{"count":2,"ids":["a","b"]}', { text: 'Đã xoá 2 phiên.' }],
    ['agent_tasks.limits', '{"max_depth":2}', { text: 'Đã lưu cài đặt mới.' }],
    ['activity_logs.clear', 'Cleared 20 activity logs (from="2026-12-01", to="")', { text: 'Đã xoá 20 bản ghi từ 01/12/2026 đến nay.' }],
    ['personal_zalo.staff_approved', lan.user_id, {}],
    ['customer_case.updated', 'Khách báo giao thiếu hàng', { text: 'Khách báo giao thiếu hàng' }],
    ['chat_memory.profile_deleted', '', {}],
  ])('%s: %s', (action, detail, story) => {
    expect(tell(action, detail)).toEqual(story)
  })

  it.each([
    ['sync.error', '3/50 conversations failed to sync; retrying them next run (x: 3)', '3/50 hội thoại chưa đồng bộ được. Lần chạy sau sẽ thử lại.'],
    ['sync.error', 'Zalo API quota reached (err -32); 7 conversation(s) wait for the next run; 1 failed (x)', 'Zalo tạm hết lượt đọc dữ liệu. 7 hội thoại chờ lần chạy sau.'],
    ['knowledge.drive.note_failed', 'drive_unavailable', 'Google Drive tạm thời không trả lời. Hãy thử lại sau.'],
    ['knowledge.drive.sync_failed', 'folder_not_found', 'Không thấy thư mục. Kiểm tra link và đã chia sẻ thư mục cho email của tài khoản dịch vụ chưa.'],
    ['notification.complaint_error', 'alert_group_not_configured', 'Chưa cấu hình nơi nhận cảnh báo.'],
    ['notification.error', 'smtp: connection refused', 'smtp: connection refused'],
  ])('explains the error of %s', (action, raw, words) => {
    expect(tell(action, '', raw)).toEqual({ error: words, tone: 'error' })
  })

  it('keeps a message Zalo did not confirm apart from one that failed', () => {
    const send = (status: string) => tell('job.debt_reminder_send', `{"customer_code":"KH01","status":"${status}"}`, 'timeout').tone
    expect([send('unconfirmed'), send('failed')]).toEqual(['warning', 'error'])
  })

  it('shows a broken or unknown detail instead of failing', () => {
    expect(tell('agent_sessions.review', '{"ids":')).toEqual({ text: '{"ids":' })
    expect(tell('agent_sessions.review', '{}')).toEqual({ text: 'Đã lưu cài đặt mới.' })
    expect(tell('future.event', 'Something new')).toEqual({ text: 'Something new' })
  })
})

describe('the name and area of an event', () => {
  it('names an event in plain words, also one added later', () => {
    expect(eventTitle('job.run.completed', { t, te })).toBe('Chạy xong tác vụ')
    expect(eventTitle('future.revoked', { t, te })).toBe('Ngắt kết nối')
    expect(eventTitle('future.thing', { t, te })).toBe('Có hoạt động mới')
  })

  it('finds the area, and every area has a label', () => {
    expect(areaOf('job.run.completed').value).toBe('job')
    expect(areaOf('knowledge.drive.connected').value).toBe('knowledge.')
    expect(areaOf('crm.promotions.sync').value).toBe('crm.promotions')
    expect(areaOf('crm_group.create').value).toBe('crm_group')
    expect(areaOf('notification_logs.clear').value).toBe('notification')
    expect(areaOf('future.thing').label).toBe('al_area_other')
    const labels = AREA_GROUPS.flatMap(group => [group.label, ...group.areas.map(area => area.label)])
    expect(labels.filter(label => !te(label))).toEqual([])
  })

  it('every named event falls in an area', () => {
    const codes = Object.keys(viMessages).filter(key => key.startsWith('al_ev_')).map(key => key.slice('al_ev_'.length))
    const heads = AREA_GROUPS.flatMap(group => group.areas).map(area => area.value.replace(/\.$/, '').replaceAll('.', '_'))
    expect(codes.filter(code => !heads.some(head => code.startsWith(`${head}_`)))).toEqual([])
  })

  it('colors by what happened', () => {
    expect(eventTone(entry('user.login_failed'))).toBe('error')
    expect(eventTone(entry('job.run.completed', '', 'AI'))).toBe('error')
    expect(eventTone(entry('sepay.mcp_disconnected'))).toBe('warning')
    expect(eventTone(entry('channel.create'))).toBe('success')
    expect(eventTone(entry('job.update'))).toBe('info')
  })
})

const stubs = {
  VCard: { template: '<div><slot /></div>' }, VIcon: { template: '<i><slot /></i>' }, VSnackbar: true, VProgressLinear: true, VBtn: true,
  VSelect: { props: ['items'], emits: ['update:modelValue'], template: '<div />' }, VPagination: true, VAlert: true, DeleteLogsDialog: true, ModuleHero: true,
}
const global = { plugins: [i18n], stubs }

describe('who did it', () => {
  const actor = (userId: string, email: string) => mount(LogActor, { props: { userId, email, users: [lan] }, global }).text()

  it('names people, and the system when nobody did it', () => {
    expect(actor(lan.user_id, '')).toContain('Nguyễn Thị Lan')
    expect(actor('', lan.email)).toContain('Nguyễn Thị Lan')
    expect(actor('gone', 'old@bbi.vn')).toContain('old@bbi.vn')
    expect(actor('gone', '')).toContain('Không rõ người dùng')
    for (const [id, email] of [['', 'system'], ['system', ''], ['', '']]) expect(actor(id!, email!)).toMatch(/Hệ thống\s*Chạy tự động/)
  })
})

describe('the page', () => {
  beforeEach(() => {
    store.value = reactive({ users: [] as unknown[], fetchUsers: vi.fn(async () => {}) })
    api.get.mockReset().mockResolvedValue({ data: { total: 2227, data: [
      { ...entry('job.run.completed', "Job 'Phân tích Messenger': 0 analyzed, 0 passed, 0 issues, 0 errors"), user_email: 'system' },
      { ...entry('user.logout', 'Đăng xuất từ IP 1.2.3.4'), id: '2', user_id: lan.user_id, user_email: lan.email },
    ] } })
  })

  it('keeps codes out of the list and in the technical details, and counts below the table', async () => {
    const wrapper = mount(ActivityLogs, { global })
    await flushPromises()
    const table = wrapper.get('table')
    expect(table.text()).toContain('Chạy xong tác vụ')
    expect(table.text()).not.toMatch(/job\.run|analyzed|system/)
    expect(wrapper.get('.cqa-foot').text()).toContain('1–2 trong 2.227 bản ghi')
    await wrapper.get('tbody tr').trigger('click')
    expect(wrapper.get('.log-expanded').text()).toMatch(/job\.run\.completed.*0 analyzed/s)
    // A phone shows the name only, so the account is always here.
    await wrapper.findAll('.log-row')[1]!.trigger('click')
    expect(wrapper.get('.log-expanded').text()).toContain(lan.email)
    wrapper.unmount()
  })

  it('calls a failed run failed, though its code says completed', async () => {
    api.get.mockResolvedValue({ data: { total: 1, data: [
      entry('job.run.completed', "Job 'CSKH': 0 analyzed, 0 passed, 0 issues, 9 errors", 'AI errors: 9/9 conversations failed. First error: 429'),
    ] } })
    const wrapper = mount(ActivityLogs, { global })
    await flushPromises()
    expect(wrapper.get('.log-row').text()).toMatch(/Tác vụ chạy lỗi.*AI gặp lỗi ở 9\/9 hội thoại\./s)
    expect(wrapper.get('.log-row').text()).not.toContain('Chạy xong')
    wrapper.unmount()
  })

  it('shows the email until the names arrive, then the name', async () => {
    const wrapper = mount(ActivityLogs, { global })
    await flushPromises()
    expect(wrapper.text()).toContain(lan.email)
    expect(wrapper.text()).not.toContain(lan.name)
    store.value.users = [lan]
    await flushPromises()
    expect(wrapper.text()).toContain(lan.name)
    wrapper.unmount()
  })

  it('filters by an area, never by the heading above it', async () => {
    const wrapper = mount(ActivityLogs, { global })
    const select = wrapper.getComponent(stubs.VSelect)
    select.vm.$emit('update:modelValue', 'mcp.')
    await flushPromises()
    expect(api.get).toHaveBeenLastCalledWith('/tenants/t1/activity-logs', { params: { page: 1, per_page: 20, action: 'mcp.' } })
    select.vm.$emit('update:modelValue', 'al_group_admin')
    await flushPromises()
    expect(api.get).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('still lists the log when the names cannot be loaded', async () => {
    store.value.fetchUsers = vi.fn(async () => { throw new Error('offline') })
    const wrapper = mount(ActivityLogs, { global })
    await flushPromises()
    expect(wrapper.findAll('.log-row')).toHaveLength(2)
    wrapper.unmount()
  })
})
