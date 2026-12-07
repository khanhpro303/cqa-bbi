// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import SalesOpeningFields from '../components/ai-agents/SalesOpeningFields.vue'
import SalesOpeningPanel from '../components/ai-agents/SalesOpeningPanel.vue'
import viMessages from '../i18n/ai-agents-vi'
import enMessages from '../i18n/ai-agents-en'

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) => params ? `${key}:${JSON.stringify(params)}` : key,
    te: (key: string) => key in viMessages,
  }),
}))

const stubs = { global: { mocks: { $t: (key: string, p?: unknown) => p ? `${key}:${JSON.stringify(p)}` : key }, renderStubDefaultSlot: true } }

const contacts = [
  { key: 'group:g1', kind: 'group', channel_name: 'BBI', channel_type: 'zalo_oa', name: 'S084 - Thuần', last_customer_at: new Date(Date.now() - 3 * 3600_000).toISOString(), usable: true },
  { key: 'personal:l1', kind: 'personal', channel_name: 'Sale Lan', channel_type: 'personal_zalo_import', name: '', last_customer_at: null, usable: true },
  { key: 'oa:c1', kind: 'oa', channel_name: 'BBI cũ', channel_type: 'zalo_oa', name: '', last_customer_at: null, usable: false, reason: 'Khách chưa nhắn OA này trong 7 ngày qua' },
]

describe('SalesOpeningFields', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    mocks.get.mockReset()
    mocks.post.mockReset()
  })

  it('lists the chats in the mission scope and drops a choice no longer reachable', async () => {
    mocks.get.mockResolvedValue({ data: { contacts } })
    const wrapper = shallowMount(SalesOpeningFields, {
      props: { tenantId: 't1', customer: 'S084', alertGroupId: 'a1', scope: 'private', openFirst: true, contact: 'oa:c1' }, ...stubs,
    })
    await vi.runAllTimersAsync()
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/t1/sales-missions/contacts', { params: { customer: 'S084', alert_group_id: 'a1', scope: 'private' } })
    expect(wrapper.emitted('update:contact')?.at(-1)).toEqual([''])
    expect(wrapper.findAll('[data-testid^="sm-open-contact-"]').map(b => b.attributes('data-testid')))
      .toEqual(['sm-open-contact-auto', 'sm-open-contact-group', 'sm-open-contact-personal', 'sm-open-contact-oa'])
    expect(wrapper.find('[data-testid="sm-open-contact-oa"]').attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('Khách chưa nhắn OA này trong 7 ngày qua')
    // Another scope asks again.
    await wrapper.setProps({ scope: 'group' })
    await vi.runAllTimersAsync()
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/t1/sales-missions/contacts', { params: { customer: 'S084', alert_group_id: 'a1', scope: 'group' } })
  })

  it('asks nothing while the switch is off', async () => {
    shallowMount(SalesOpeningFields, { props: { tenantId: 't1', customer: 'S084', openFirst: false }, ...stubs })
    await vi.runAllTimersAsync()
    expect(mocks.get).not.toHaveBeenCalled()
  })
})

describe('SalesOpeningPanel', () => {
  beforeEach(() => {
    vi.useRealTimers()
    mocks.get.mockReset()
    mocks.post.mockReset()
  })
  const mission = { id: 'm1', status: 'active', customer_code: 'S084', alert_group_id: 'a1', open_first: true, opening_contact: 'personal:l1' }

  it('says when a busy chat will be tried again and that the person in charge was asked', () => {
    const wrapper = shallowMount(SalesOpeningPanel, {
      props: { tenantId: 't1', canEdit: true, mission: { ...mission, opening_status: 'waiting', opening_via: 'Zalo OA BBI · nhóm S084', opening_next_at: '2026-12-07T05:15:00Z' },
        question: { code: 'NV4K7Q' } }, ...stubs,
    })
    expect(wrapper.find('[data-testid="sm-opening-busy"]').text()).toContain('Zalo OA BBI · nhóm S084')
    expect(wrapper.find('[data-testid="sm-opening-question"]').text()).toContain('NV4K7Q')
  })

  it('sends now from the mission chat with the manager text', async () => {
    mocks.get.mockResolvedValue({ data: { contacts } })
    const wrapper = shallowMount(SalesOpeningPanel, { props: { tenantId: 't1', canEdit: true, mission: { ...mission, opening_status: 'failed', opening_error: 'gửi không được' } }, ...stubs })
    expect(wrapper.find('[data-testid="sm-opening-error"]').text()).toBe('gửi không được')
    const vm = wrapper.vm as any
    await vm.openComposer()
    // Every chat of the customer, not only the mission scope.
    expect(mocks.get).toHaveBeenCalledWith('/tenants/t1/sales-missions/contacts', { params: { customer: 'S084', alert_group_id: 'a1' } })
    expect(vm.contact).toBe('personal:l1')
    vm.text = 'Anh Thuần ơi, lô FF800 về rồi'
    const sent = { ...mission, opening_status: 'sent', opening_text: vm.text }
    mocks.post.mockResolvedValueOnce({ data: { mission: sent } })
    await vm.send()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/t1/sales-missions/m1/opening', { contact: 'personal:l1', text: 'Anh Thuần ơi, lô FF800 về rồi' })
    expect(wrapper.emitted('changed')?.[0]).toEqual([sent])
  })

  it('shows the server reason when the send fails', async () => {
    mocks.get.mockResolvedValue({ data: { contacts } })
    const wrapper = shallowMount(SalesOpeningPanel, { props: { tenantId: 't1', canEdit: true, mission }, ...stubs })
    const vm = wrapper.vm as any
    await vm.openComposer()
    mocks.post.mockRejectedValueOnce({ response: { data: { message: 'tin nhắn đang có giá sàn', mission: { ...mission, opening_status: 'failed' } } } })
    await vm.send()
    expect(vm.error).toBe('tin nhắn đang có giá sàn')
    expect(wrapper.emitted('changed')).toHaveLength(1)
  })
})

describe('opening strings', () => {
  it('has every opening string in both languages', () => {
    const vi_ = viMessages as Record<string, string>
    const en_ = enMessages as Record<string, string>
    expect(Object.keys(vi_).filter(k => (k.startsWith('sm_open') || k.startsWith('sm_scope') || k.startsWith('sc_open')) && !en_[k])).toEqual([])
  })
})
