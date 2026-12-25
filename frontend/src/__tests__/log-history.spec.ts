// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import NotificationLogs from '../views/NotificationLogs.vue'
import ActivityLogs from '../views/ActivityLogs.vue'
import viMessages from '../i18n/vi'

const api = vi.hoisted(() => ({ get: vi.fn(), role: 'member' }))
vi.mock('../api', () => ({ default: api }))
vi.mock('vue-router', () => ({ useRoute: () => ({ params: { tenantId: 't1' } }) }))
vi.mock('../stores/users', () => ({ useUserStore: () => ({ users: [], fetchUsers: async () => {} }) }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ tenantPerms: { role: api.role } }) }))

const entry = { id: '1', sent_at: '2026-12-19T01:02:03Z', source: 'internal_work', channel_type: 'zalo_oa',
  status: 'failed', recipient: '01234567890123456789', body: 'Nội dung thử', error_message: 'Không thể gửi' }
const response = { data: { data: [entry], total: 41 } }
const global = {
  plugins: [createI18n({ legacy: false, locale: 'vi', messages: { vi: viMessages } })],
  stubs: {
    VCard: { template: '<div><slot /></div>' }, VIcon: true, VSnackbar: true, VProgressLinear: true,
    VBtn: { template: '<button><slot /></button>' },
    VSelect: { template: '<button class="source" @click="$emit(\'update:modelValue\', \'internal_work\')" />' },
    VPagination: { template: '<button class="next" @click="$emit(\'update:modelValue\', 2)" />' },
    VAlert: { template: '<div><slot /></div>' }, DeleteLogsDialog: true,
  },
}
beforeEach(() => {
  api.role = 'member'
  api.get.mockReset().mockResolvedValue(response)
})

it('expands once, filters across pages, and ignores stale results', async () => {
  const wrapper = mount(NotificationLogs, { global })
  await flushPromises()
  expect(wrapper.find('delete-logs-dialog-stub').exists()).toBe(false)
  expect(wrapper.text()).toContain(entry.recipient)
  expect(wrapper.text()).not.toContain(entry.body)
  await wrapper.get('tbody tr').trigger('click')
  expect(wrapper.text()).toContain(entry.body)
  expect(wrapper.text()).toContain(entry.error_message)
  await wrapper.get('[aria-expanded="true"]').trigger('click')
  expect(wrapper.text()).not.toContain(entry.body)
  await wrapper.get('.next').trigger('click')
  await flushPromises()
  let finish!: (result: typeof response) => void
  api.get.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
  await wrapper.get('.source').trigger('click')
  await wrapper.get('[data-status="failed"]').trigger('click')
  await flushPromises()
  expect(api.get).toHaveBeenLastCalledWith('/tenants/t1/notification-logs', {
    params: { page: 1, per_page: 20, source: 'internal_work', status: 'failed' },
  })
  finish({ data: { data: [], total: 0 } })
  await flushPromises()
  expect(wrapper.text()).toContain(entry.recipient)
  wrapper.unmount()
})

it('distinguishes failed loads from empty logs and shows untruncated activity details on retry', async () => {
  const detail = 'Đã cập nhật '.repeat(20) + 'cuối'
  api.get.mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce({
    data: { data: [{ id: '1', created_at: entry.sent_at, action: 'channel.update', detail }], total: 1 },
  })
  const wrapper = mount(ActivityLogs, { global })
  await flushPromises()
  await wrapper.get('.log-retry').trigger('click')
  await flushPromises()
  await wrapper.get('tbody tr').trigger('click')
  expect(wrapper.get('.log-expanded').text()).toContain(detail)
  wrapper.unmount()
})

it('limits activity-log deletion to owners and permits admins to manage notifications', async () => {
  api.role = 'admin'
  const activity = mount(ActivityLogs, { global })
  expect(activity.find('delete-logs-dialog-stub').exists()).toBe(false)
  activity.unmount()
  const notifications = mount(NotificationLogs, { global })
  await flushPromises()
  api.get.mockRejectedValueOnce(new Error('offline'))
  notifications.getComponent({ name: 'DeleteLogsDialog' }).vm.$emit('deleted', 1)
  await flushPromises()
  expect(notifications.find('.log-retry').exists()).toBe(true)
  expect(notifications.text()).not.toContain(entry.recipient)
  notifications.unmount()
})

it('returns to the last available page if another user deletes the current page', async () => {
  const wrapper = mount(NotificationLogs, { global })
  await flushPromises()
  api.get.mockResolvedValueOnce({ data: { data: [], total: 1 } })
    .mockResolvedValueOnce({ data: { data: [entry], total: 1 } })
  await wrapper.get('.next').trigger('click')
  await flushPromises()
  expect(api.get).toHaveBeenLastCalledWith('/tenants/t1/notification-logs', { params: { page: 1, per_page: 20 } })
  expect(wrapper.text()).toContain(entry.recipient)
  wrapper.unmount()
})

it('labels automatic guard and order confirmation notifications', async () => {
  const data = ['agent_memory_guard', 'order_confirm_debt'].map(source => ({ ...entry, source, id: source }))
  api.get.mockResolvedValueOnce({ data: { data, total: 2 } })
  const wrapper = mount(NotificationLogs, { global })
  await flushPromises()
  expect(wrapper.findAll('.delivery-source').map(cell => cell.text())).toEqual(['AI dừng tác vụ', 'Xác nhận đơn công nợ'])
  wrapper.unmount()
})
