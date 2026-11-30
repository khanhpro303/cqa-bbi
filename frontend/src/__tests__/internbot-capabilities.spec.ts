// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import vi_ from '../i18n/vi'
import en from '../i18n/en'
import PersonalZaloInternbotCapabilities from '../components/channels/PersonalZaloInternbotCapabilities.vue'

const api = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../api', () => ({ default: api }))

const stubs = {
  VAlert: { template: '<div role="alert"><slot /><slot name="append" /></div>' },
  VBtn: { template: '<button type="button"><slot /></button>' },
  VIcon: true,
  VProgressCircular: true,
  ToolHelp: { props: ['name'], template: '<i :data-help="name" />' },
}

function mountCaps() {
  const i18n = createI18n({ legacy: false, locale: 'vi', messages: { vi: vi_, en } })
  return mount(PersonalZaloInternbotCapabilities, {
    props: { tenantId: 't1', channelId: 'c1' },
    global: { plugins: [createPinia(), i18n], stubs },
  })
}

describe('Internbot capabilities panel', () => {
  beforeEach(() => {
    api.get.mockReset()
  })

  it('toggles open and closed cleanly with accessible accordion attributes', async () => {
    api.get.mockResolvedValueOnce({ data: {
      agents_enabled: false,
      guest: { status: 'ready', tools: ['search_knowledge'], agents: [] },
      verified: { status: 'ready', tools: ['search_products'], agents: [] },
      blocked: [],
    } })
    const wrapper = mountCaps()
    await flushPromises()

    const root = wrapper.get('[data-testid="internbot-capabilities"]')
    const toggle = wrapper.get('[data-testid="internbot-caps-toggle"]')
    const panelId = toggle.attributes('aria-controls')
    expect(panelId).toBeTruthy()
    const body = wrapper.get(`#${panelId}`)

    expect(root.classes()).not.toContain('internbot-caps--open')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    expect(body.attributes('aria-hidden')).toBe('true')
    expect(body.attributes('inert')).toBeDefined()

    await toggle.trigger('click')
    expect(root.classes()).toContain('internbot-caps--open')
    expect(toggle.attributes('aria-expanded')).toBe('true')
    expect(body.attributes('aria-hidden')).toBe('false')
    expect(body.attributes('inert')).toBeUndefined()

    await toggle.trigger('click')
    expect(root.classes()).not.toContain('internbot-caps--open')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    expect(body.attributes('aria-hidden')).toBe('true')
  })

  it('lists what each audience can use, what is blocked, with the tool explanations', async () => {
    api.get.mockResolvedValueOnce({ data: {
      agents_enabled: false,
      guest: { status: 'ready', tools: ['search_knowledge'], agents: [] },
      verified: { status: 'ready', tools: ['search_products', 'lookup_order', 'search_knowledge'], agents: [] },
      crm_group: { status: 'ready', tools: ['lookup_debt', 'search_knowledge'], agents: [] },
      simulated: ['complaint_record'],
      blocked: [
        { name: 'order_cart_update', reason: 'personal_zalo' },
      ],
    } })
    const wrapper = mountCaps()
    await flushPromises()

    expect(api.get).toHaveBeenCalledWith('/tenants/t1/channels/c1/personal-zalo/internbot-capabilities')
    const guest = wrapper.get('[data-testid="internbot-caps-guest"]')
    expect(guest.text()).toContain('Tìm tài liệu')
    expect(guest.find('[data-testid="internbot-cap-guest-search_products"]').exists()).toBe(false)
    const verified = wrapper.get('[data-testid="internbot-caps-verified"]')
    expect(verified.text()).toContain('Tìm sản phẩm')
    expect(verified.text()).toContain('Tra đơn hàng')
    expect(verified.find('[data-help="lookup_order"]').exists()).toBe(true)
    const crmGroup = wrapper.get('[data-testid="internbot-caps-crm_group"]')
    expect(crmGroup.text()).toContain(vi_.internbot_caps_crm_group_title)
    expect(crmGroup.find('[data-testid="internbot-cap-crm_group-lookup_debt"]').exists()).toBe(true)
    const blocked = wrapper.get('[data-testid="internbot-caps-blocked"]')
    expect(blocked.text()).toContain('Thêm, sửa giỏ hàng')
    expect(blocked.text()).not.toContain('Ghi khiếu nại')
    // Complaints are simulated: same as the chatbot, nothing saved.
    const simulated = wrapper.get('[data-testid="internbot-caps-simulated"]')
    expect(simulated.text()).toContain('Ghi khiếu nại')
    expect(simulated.text()).toContain(vi_.internbot_caps_simulated_title)
    expect(simulated.find('[data-help="complaint_record"]').exists()).toBe(true)
    expect(wrapper.text()).toContain(vi_.internbot_caps_vs_chatbot_simulated)
    expect(wrapper.text()).not.toContain(vi_.internbot_caps_vs_chatbot_handover)
    expect(wrapper.find('[data-testid="internbot-caps-status"]').exists()).toBe(false)
  })

  it('explains why an audience gets less, and which agents answer', async () => {
    api.get.mockResolvedValueOnce({ data: {
      agents_enabled: true,
      guest: { status: 'no_document_agent', tools: [], agents: [] },
      verified: { status: 'erp_off', tools: ['search_knowledge'], agents: ['Tư vấn'] },
      crm_group: { status: 'erp_off', tools: ['search_knowledge'], agents: ['Tư vấn'] },
      blocked: [{ name: 'complaint_record', reason: 'complaints_off' }],
    } })
    const wrapper = mountCaps()
    await flushPromises()

    expect(wrapper.text()).toContain(vi_.internbot_caps_agents_on)
    expect(wrapper.get('[data-testid="internbot-caps-guest"]').text()).toContain(vi_.internbot_caps_status_no_document_agent)
    const verified = wrapper.get('[data-testid="internbot-caps-verified"]')
    expect(verified.text()).toContain(vi_.internbot_caps_status_erp_off)
    expect(verified.text()).toContain('Tư vấn')
    expect(wrapper.find('[data-testid="internbot-caps-simulated"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="internbot-caps-blocked"]').text()).toContain(vi_.internbot_caps_blocked_complaints_off)
    expect(wrapper.text()).toContain(vi_.internbot_caps_vs_chatbot_handover)
  })

  it('offers a retry when loading fails and reloads on click', async () => {
    api.get.mockRejectedValueOnce(new Error('offline'))
    api.get.mockResolvedValueOnce({ data: {
      agents_enabled: false,
      guest: { status: 'ready', tools: ['search_knowledge'], agents: [] },
      verified: { status: 'ready', tools: ['search_knowledge'], agents: [] },
      blocked: [],
    } })
    const wrapper = mountCaps()
    await flushPromises()
    const alert = wrapper.get('[role="alert"]')
    expect(alert.text()).toContain(vi_.internbot_caps_unavailable)

    await alert.get('button').trigger('click')
    await flushPromises()
    expect(api.get).toHaveBeenCalledTimes(2)
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="internbot-caps-guest"]').text()).toContain('Tìm tài liệu')
  })

  it('has a Vietnamese and English text for every audience status', () => {
    const statuses = ['chatbot_off', 'no_agent', 'no_document_agent', 'knowledge_not_configured', 'flow_not_configured', 'erp_off']
    for (const messages of [vi_, en] as Record<string, unknown>[]) {
      for (const s of statuses) expect(messages[`internbot_caps_status_${s}`]).toBeTruthy()
      for (const k of ['simulated_title', 'simulated_hint', 'vs_chatbot_simulated']) expect(messages[`internbot_caps_${k}`]).toBeTruthy()
      for (const r of ['personal_zalo', 'internbot_escalates', 'complaints_off']) expect(messages[`internbot_caps_blocked_${r}`]).toBeTruthy()
    }
  })
})
