// @vitest-environment happy-dom
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import PersonalZaloApprovals from '../components/channels/PersonalZaloApprovals.vue'
import en from '../i18n/en'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
const eventRefresh = vi.hoisted(() => vi.fn())
vi.mock('../api', () => ({ default: api }))
vi.mock('../composables/useTenantEvents', () => ({ useTenantEventRefresh: eventRefresh }))
enableAutoUnmount(afterEach)

const endpoint = '/tenants/tenant/channels/personal/personal-zalo/approvals'
const group = {
  thread_type: 'group', thread_id: '1234', status: 'pending',
  display_name: 'Khách BBI', first_seen_at: '2026-11-27T00:00:00Z',
}

function mountApprovals() {
  return mount(PersonalZaloApprovals, {
    props: { tenantId: 'tenant', channelId: 'personal' },
    global: {
      plugins: [createI18n({ legacy: false, locale: 'en', messages: { en } })],
      stubs: {
        VBtn: { template: '<button><slot /></button>' },
        VCard: { template: '<section><slot /></section>' },
        VTabs: { name: 'VTabs', template: '<div><slot /></div>' },
        VTab: { template: '<span><slot /></span>' },
        VAlert: { template: '<div role="alert"><slot /></div>' },
        VIcon: true,
        VProgressLinear: true,
        VPagination: { name: 'VPagination', template: '<nav />' },
      },
    },
  })
}

beforeEach(() => {
  vi.resetAllMocks()
  api.get.mockResolvedValue({ data: { items: [group], total: 1 } })
})

it('loads pending approvals, refreshes on SSE, and submits an explicit decision', async () => {
  const wrapper = mountApprovals()
  await flushPromises()
  expect(api.get).toHaveBeenCalledWith(endpoint, { params: { status: 'pending', limit: 10, offset: 0 } })
  expect(wrapper.text()).toContain(group.display_name)
  const [tenant, signal, refresh] = eventRefresh.mock.calls[0]!
  expect(tenant()).toBe('tenant')
  expect(signal).toBe('personal_zalo_approvals_updated')
  await refresh()
  expect(api.get).toHaveBeenCalledTimes(2)

  api.put.mockResolvedValue({ status: 204 })
  api.get.mockResolvedValue({ data: { items: [], total: 0 } })
  await wrapper.findAll('button').find((button) => button.text() === en.personal_zalo_approval_approve)!.trigger('click')
  await flushPromises()
  expect(api.put).toHaveBeenCalledWith(`${endpoint}/group/1234`, { status: 'approved', expected_status: 'pending' })
  expect(wrapper.text()).toContain(en.personal_zalo_approval_empty)
})

it('shows the Zalo ID immediately and uses the name from a later realtime refresh', async () => {
  api.get.mockResolvedValueOnce({ data: { items: [{ ...group, display_name: '' }], total: 1 } })
  const wrapper = mountApprovals()
  await flushPromises()
  expect(wrapper.text()).toContain(group.thread_id)
  expect(wrapper.text()).not.toContain(group.display_name)

  const [, , refresh] = eventRefresh.mock.calls[0]!
  await refresh()
  expect(wrapper.text()).toContain(group.display_name)
  expect(wrapper.findAll('button').some((button) => button.text() === en.personal_zalo_approval_approve)).toBe(true)
  expect(api.put).not.toHaveBeenCalled()
})

it('refreshes and keeps the conflict notice when another admin already made a decision', async () => {
  const wrapper = mountApprovals()
  await flushPromises()
  api.put.mockRejectedValue({ response: { status: 409 } })
  api.get.mockResolvedValue({ data: { items: [], total: 0 } })
  await wrapper.findAll('button').find((button) => button.text() === en.personal_zalo_approval_reject)!.trigger('click')
  await flushPromises()
  expect(api.get).toHaveBeenCalledTimes(2)
  expect(wrapper.get('[role=alert]').text()).toContain(en.personal_zalo_approval_stale)
})

it('focuses the review heading when opened from a notification', async () => {
  const wrapper = mountApprovals()
  const heading = wrapper.get('h2').element
  const focus = vi.spyOn(heading, 'focus')
  const scroll = vi.spyOn(heading, 'scrollIntoView')
  await wrapper.setProps({ focusReview: true })
  expect(focus).toHaveBeenCalledOnce()
  expect(scroll).toHaveBeenCalledWith({ block: 'center' })
  expect(wrapper.emitted('reviewFocused')).toHaveLength(1)
})

it.each(['pending', 'approved', 'rejected'] as const)('requests and displays one %s page at a time', async (status) => {
  api.get.mockImplementation((_url, { params }) => Promise.resolve({
    data: {
      total: 25,
      items: Array.from({ length: Math.min(10, 25 - params.offset) }, (_, index) => ({
        ...group,
        status: params.status,
        thread_id: String(params.offset + index + 1),
        display_name: `${params.status} ${params.offset + index + 1}`,
      })),
    },
  }))
  const wrapper = mountApprovals()
  await flushPromises()
  const tabs = wrapper.getComponent({ name: 'VTabs' })
  tabs.vm.$emit('update:modelValue', status)
  await flushPromises()

  expect(api.get).toHaveBeenLastCalledWith(endpoint, { params: { status, limit: 10, offset: 0 } })
  expect(wrapper.findAll('.approval-list li')).toHaveLength(10)
  expect(wrapper.get('[role=status]').text()).toBe('Showing 1–10 of 25')
  wrapper.getComponent({ name: 'VPagination' }).vm.$emit('update:modelValue', 3)
  await flushPromises()

  expect(api.get).toHaveBeenLastCalledWith(endpoint, { params: { status, limit: 10, offset: 20 } })
  expect(wrapper.findAll('.approval-list li')).toHaveLength(5)
  expect(wrapper.get('[role=status]').text()).toBe('Showing 21–25 of 25')

  tabs.vm.$emit('update:modelValue', status === 'pending' ? 'approved' : 'pending')
  await flushPromises()
  expect(api.get).toHaveBeenLastCalledWith(endpoint, {
    params: { status: status === 'pending' ? 'approved' : 'pending', limit: 10, offset: 0 },
  })
})

it('returns to the last available page when a decision empties the current page', async () => {
  api.get.mockResolvedValue({ data: { items: [group], total: 11 } })
  const wrapper = mountApprovals()
  await flushPromises()
  wrapper.getComponent({ name: 'VPagination' }).vm.$emit('update:modelValue', 2)
  await flushPromises()

  api.put.mockResolvedValue({ status: 204 })
  api.get
    .mockResolvedValueOnce({ data: { items: [], total: 10 } })
    .mockResolvedValueOnce({ data: { items: [{ ...group, display_name: 'Remaining group' }], total: 10 } })
  await wrapper.findAll('button').find((button) => button.text() === en.personal_zalo_approval_approve)!.trigger('click')
  await flushPromises()

  expect(api.get).toHaveBeenNthCalledWith(3, endpoint, { params: { status: 'pending', limit: 10, offset: 10 } })
  expect(api.get).toHaveBeenNthCalledWith(4, endpoint, { params: { status: 'pending', limit: 10, offset: 0 } })
  expect(wrapper.text()).toContain('Remaining group')
  expect(wrapper.findComponent({ name: 'VPagination' }).exists()).toBe(false)
})

it('keeps the range consistent if the list includes a row added after the total was counted', async () => {
  api.get.mockResolvedValueOnce({ data: { items: [group], total: 11 } })
  const wrapper = mountApprovals()
  await flushPromises()

  api.get.mockResolvedValueOnce({
    data: {
      items: [group, { ...group, thread_id: '5678', display_name: 'New group' }],
      total: 11,
    },
  })
  wrapper.getComponent({ name: 'VPagination' }).vm.$emit('update:modelValue', 2)
  await flushPromises()

  expect(wrapper.findAll('.approval-list li')).toHaveLength(2)
  expect(wrapper.get('[role=status]').text()).toBe('Showing 11–12 of 12')
})

it('ignores late results from the previous tab and refreshes the current page', async () => {
  const wrapper = mountApprovals()
  await flushPromises()
  let finishApproved!: (response: { data: { items: typeof group[]; total: number } }) => void
  api.get.mockImplementationOnce(() => new Promise((resolve) => { finishApproved = resolve }))
  const tabs = wrapper.getComponent({ name: 'VTabs' })
  tabs.vm.$emit('update:modelValue', 'approved')
  await flushPromises()
  expect(wrapper.text()).not.toContain(group.display_name)

  api.get.mockResolvedValue({ data: { items: [{ ...group, status: 'rejected', display_name: 'Rejected group' }], total: 12 } })
  tabs.vm.$emit('update:modelValue', 'rejected')
  await flushPromises()
  wrapper.getComponent({ name: 'VPagination' }).vm.$emit('update:modelValue', 2)
  await flushPromises()

  finishApproved({ data: { items: [{ ...group, status: 'approved', display_name: 'Late approval' }], total: 1 } })
  await flushPromises()
  expect(wrapper.text()).not.toContain('Late approval')
  expect(wrapper.text()).toContain('Rejected group')

  const [, , refresh] = eventRefresh.mock.calls[0]!
  await refresh()
  expect(api.get).toHaveBeenLastCalledWith(endpoint, { params: { status: 'rejected', limit: 10, offset: 10 } })
})

it('shows the Zalo photo of a person or group, and initials when there is none', async () => {
  const avatar = 'https://s120.zadn.vn/group.jpg'
  api.get.mockResolvedValue({
    data: { items: [{ ...group, avatar }, { ...group, thread_id: '5678', display_name: 'Anh Nam' }], total: 2 },
  })
  const wrapper = mountApprovals()
  await flushPromises()
  const photos = wrapper.findAll('.approval-identity img')
  expect(photos.map((photo) => photo.attributes('src'))).toEqual([avatar])
  expect(photos[0]!.attributes('referrerpolicy')).toBe('no-referrer')
  expect(wrapper.findAll('.approval-identity .profile-avatar')[1]!.text()).toBe('AN')

  await photos[0]!.trigger('error')
  expect(wrapper.find('.approval-identity img').exists()).toBe(false)
})
