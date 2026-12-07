// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import PersonalZaloSalesAssignmentSettings from '../components/channels/PersonalZaloSalesAssignmentSettings.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), patch: vi.fn() }))
vi.mock('../api', () => ({ default: api }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const available = {
  available: true,
  sales_agent: { id: 'agent-1', name: 'Sales Miền Nam' },
  enabled: true,
  trigger_phrase: 'Bạn ơi, thời sales tới rồi',
  session_timeout_minutes: 30,
}

const global = { mocks: { $t: (key: string, params?: { name?: string }) => params?.name ? `${key}:${params.name}` : key } }

describe('PersonalZaloSalesAssignmentSettings', () => {
  beforeEach(() => {
    api.get.mockReset().mockResolvedValue({ data: available })
    api.patch.mockReset().mockResolvedValue({ data: available })
  })

  it('hides the card when the channel is not a Sales agent frontier', async () => {
    api.get.mockResolvedValue({ data: { ...available, available: false, sales_agent: undefined } })
    const wrapper = shallowMount(PersonalZaloSalesAssignmentSettings, { props: { tenantId: 't1', channelId: 'pz1' }, global })
    await flushPromises()
    expect(api.get).toHaveBeenCalledWith('/tenants/t1/channels/pz1/sales-assignment-session')
    expect(wrapper.find('[data-testid="sales-assignment-session-settings"]').exists()).toBe(false)
  })

  it('loads the assigned agent and saves the session controls', async () => {
    const wrapper = shallowMount(PersonalZaloSalesAssignmentSettings, {
      props: { tenantId: 't1', channelId: 'pz1' },
      global,
    })
    await flushPromises()
    expect(wrapper.text()).toContain('personal_zalo_sales_assignment_agent:Sales Miền Nam')
    const vm = wrapper.vm as any
    vm.draft.trigger_phrase = '  Bắt đầu giao việc  '
    vm.draft.session_timeout_minutes = 45
    await vm.save()
    expect(api.patch).toHaveBeenCalledWith('/tenants/t1/channels/pz1/sales-assignment-session', {
      enabled: true,
      trigger_phrase: 'Bắt đầu giao việc',
      session_timeout_minutes: 45,
    })
  })

  it('does not write through a read-only view', async () => {
    const wrapper = shallowMount(PersonalZaloSalesAssignmentSettings, { props: { tenantId: 't1', channelId: 'pz1', readonly: true }, global })
    await flushPromises()
    await (wrapper.vm as any).save()
    expect(api.patch).not.toHaveBeenCalled()
  })

  it('validates saved values even while the workflow is disabled', async () => {
    const wrapper = shallowMount(PersonalZaloSalesAssignmentSettings, { props: { tenantId: 't1', channelId: 'pz1' }, global })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.draft.enabled = false
    vm.draft.trigger_phrase = 'x'
    await vm.save()
    expect(api.patch).not.toHaveBeenCalled()
  })
})
