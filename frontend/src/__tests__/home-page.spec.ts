// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, shallowMount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { defineComponent, h } from 'vue'
import Dashboard from '../views/Dashboard.vue'
import AgentSwitchCard from '../components/dashboard/AgentSwitchCard.vue'
import AiCostCard from '../components/dashboard/AiCostCard.vue'
import BannerCarousel from '../components/dashboard/BannerCarousel.vue'
import HomeFigures from '../components/dashboard/HomeFigures.vue'
import SePayCashflowCard from '../components/dashboard/SePayCashflowCard.vue'
import ServiceStatusCard from '../components/dashboard/ServiceStatusCard.vue'
import { useAuthStore } from '../stores/auth'

const mocks = vi.hoisted(() => ({ get: vi.fn(), push: vi.fn() }))
vi.mock('../api', () => ({ default: { get: mocks.get } }))
vi.mock('vue-router', () => ({ useRoute: () => ({ params: { tenantId: 'tenant-a' } }), useRouter: () => ({ push: mocks.push }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key, locale: { value: 'vi' } }) }))
vi.mock('vue-chartjs', () => ({ Line: { template: '<div />' }, Bar: { template: '<div />' } }))

const Slot = defineComponent({ setup: (_, { slots }) => () => h('div', slots.default?.()) })
const VSwitch = defineComponent({
  props: { modelValue: Boolean, disabled: Boolean },
  emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('input', { type: 'checkbox', checked: props.modelValue, disabled: props.disabled, onChange: () => emit('update:modelValue', !props.modelValue) }),
})
const global = { mocks: { $t: (key: string) => key }, stubs: { VCard: Slot, VIcon: true, VBtn: { template: '<button><slot /></button>' }, VSwitch } }

const recent = {
  qc_alerts: [{ id: 'q1', severity: 'NGHIEM_TRONG', evidence: 'Chậm phản hồi', conversation_id: 'c1', created_at: '2026-12-25T03:00:00Z' }],
  classification_recent: [
    { id: 'k1', customer_name: 'Khách A', rule_name: 'Bảo hành', conversation_id: 'c2', created_at: '2026-12-25T02:00:00Z' },
    { id: 'k2', customer_name: 'Khách B', rule_name: 'Khác', conversation_id: '', created_at: '2026-12-25T01:00:00Z' },
  ],
}

async function openHome(role: string, permissions: Record<string, string> = {}) {
  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role, permissions }
  const wrapper = shallowMount(Dashboard, { global: { plugins: [pinia], mocks: global.mocks, renderStubDefaultSlot: true } })
  await flushPromises()
  return wrapper
}

const homeCalls = () => mocks.get.mock.calls.filter(([url]) => url === '/tenants/tenant-a/dashboard')

beforeEach(() => {
  vi.stubGlobal('localStorage', { getItem: () => null, setItem: () => {}, removeItem: () => {} })
  mocks.push.mockReset()
  mocks.get.mockReset().mockImplementation(async (url: string) => ({
    data: url.endsWith('/dashboard') ? recent : url.endsWith('/demo/status') ? { has_data: true, is_demo: true } : {},
  }))
})

describe('home page', () => {
  it.each([
    ['owner', {}, { bots: true, costs: true, cash: true, cashSetup: true, reset: true, banner: true }],
    ['admin', {}, { bots: false, costs: true, cash: true, cashSetup: true, reset: false, banner: true }],
    ['admin', { ai_engines: 'r' }, { bots: true, costs: true, cash: true, cashSetup: true, reset: false, banner: true }],
    ['member', {}, { bots: false, costs: false, cash: false, cashSetup: false, reset: false, banner: false }],
    ['member', { ai_engines: 'r', logs: 'r', jobs: 'r' }, { bots: true, costs: true, cash: true, cashSetup: false, reset: false, banner: false }],
    ['member', { jobs: 'r', settings: 'r' }, { bots: false, costs: false, cash: true, cashSetup: true, reset: false, banner: false }],
  ])('shows a %s with %o only their parts', async (role, permissions, shown) => {
    const wrapper = await openHome(role as string, permissions as Record<string, string>)
    expect(wrapper.findComponent(AgentSwitchCard).exists()).toBe(shown.bots)
    expect(wrapper.get('.home-top').classes('home-top--split')).toBe(shown.bots)
    expect(wrapper.findComponent(AiCostCard).exists()).toBe(shown.costs)
    expect(wrapper.get('.home-charts').classes('home-charts--pair')).toBe(shown.costs)
    const cash = wrapper.findComponent(SePayCashflowCard)
    expect(cash.exists()).toBe(shown.cash)
    if (shown.cash) expect(cash.props('canConfigure')).toBe(shown.cashSetup)
    expect(wrapper.getComponent(BannerCarousel).props('canEdit')).toBe(shown.banner)
    expect(wrapper.text().includes('Xóa dữ liệu demo')).toBe(shown.reset)
    // For everyone: the numbers, the activity, the cost summary and the services.
    expect(wrapper.findComponent(HomeFigures).exists()).toBe(true)
    expect(wrapper.get('[data-testid="customers-only"]').text()).toBe('dashboard_customers_only')
    const status = wrapper.getComponent(ServiceStatusCard)
    expect(status.props('canViewAiEngines')).toBe(role === 'owner' || !!(permissions as Record<string, string>).ai_engines)
    for (const text of ['recent_activity', 'cost_today', 'cost_this_month', 'messages_by_day']) {
      expect(wrapper.text()).toContain(text)
    }
    wrapper.unmount()
  })

  it('opens the conversation behind a row on the tab the row is about; such a row is a real button', async () => {
    const wrapper = await openHome('member')
    const rows = wrapper.findAll('.activity-row')
    expect(rows.map(row => row.element.tagName)).toEqual(['BUTTON', 'BUTTON', 'DIV'])
    await rows[0].trigger('click')
    await rows[1].trigger('click')
    await rows[2].trigger('click')
    expect(mocks.push.mock.calls.map(([to]) => to)).toEqual([
      { path: '/tenant-a/messages', query: { conv: 'c1', tab: 'evaluation' } },
      { path: '/tenant-a/messages', query: { conv: 'c2', tab: 'classification' } },
    ])
    wrapper.unmount()
  })

  it('reloads for a chosen range and drops the choice once a day is typed', async () => {
    const wrapper = await openHome('member')
    const ranges = wrapper.getComponent({ name: 'ViewModeToggle' })
    expect(ranges.props('modelValue')).toBe('28days')
    ranges.vm.$emit('update:modelValue', 'month')
    await flushPromises()
    expect(ranges.props('modelValue')).toBe('month')
    expect(homeCalls()).toHaveLength(2)
    expect(homeCalls()[1][1].params.from).toMatch(/-01$/)
    ;(wrapper.vm as any).applyCustomDates()
    await flushPromises()
    expect(ranges.props('modelValue')).toBe('')
    expect(homeCalls()).toHaveLength(3)
    wrapper.unmount()
  })
})

describe('HomeFigures', () => {
  const stats = [
    { label: 'total_conversations', value: 12480, icon: 'a', color: 'primary' },
    { label: 'issues_today', value: 37, icon: 'b', color: 'error' },
    { label: 'active_jobs', value: 9, icon: 'c', color: 'success' },
    { label: 'active_channels', value: 6, icon: 'd', color: 'info' },
  ]
  const channels = [{ channel_type: 'facebook', count: 30 }, { channel_type: 'zalo_oa', count: 10 }, { channel_type: 'personal_zalo_import', count: 0 }]

  it('puts each number next to its name, and the channels under the conversations', () => {
    const wrapper = mount(HomeFigures, { props: { stats, channels, totalMessages: 98120, cost: '650.000đ', loading: false }, global })
    const pairs = wrapper.findAll('.figure').map(figure => [figure.get('.figure__label').text(), figure.get('.figure__value').text()])
    expect(pairs).toEqual([
      ['total_conversations', '12.480'], ['total_messages', '98.120'], ['issues_today', '37'],
      ['ai_cost', '650.000đ'], ['active_jobs', '9'], ['active_channels', '6'],
    ])
    expect(wrapper.findAll('.channel').map(row => row.text())).toEqual(['Facebook30', 'Zalo OA10', 'channel_personal_zalo0'])
    expect(wrapper.findAll('.channel__bar').map(bar => bar.attributes('style'))).toEqual(['--share: 0.75;', '--share: 0.25;', '--share: 0;'])
  })

  it('claims no number while it loads, and lists no channel when there is none', async () => {
    const wrapper = mount(HomeFigures, { props: { stats, channels: [], totalMessages: 0, cost: '0đ', loading: true }, global })
    expect(wrapper.text()).not.toMatch(/\d/)
    expect(wrapper.findAll('.dash-skel').length).toBeGreaterThan(6)
    await wrapper.setProps({ loading: false })
    expect(wrapper.find('.channels').exists()).toBe(false)
  })
})

describe('AgentSwitchCard', () => {
  const props = { active: true, loaded: true, loading: false, failed: false, busy: false, canToggle: true }

  it('says the state in words and asks its parent to change it', async () => {
    const wrapper = mount(AgentSwitchCard, { props, global })
    expect(wrapper.get('.cqa-pill').text()).toBe('chatbot_status_on')
    await wrapper.get('input').trigger('change')
    expect(wrapper.emitted('toggle')).toEqual([[false]])
    await wrapper.setProps({ canToggle: false })
    expect(wrapper.get('input').attributes('disabled')).toBeDefined()
  })

  it('claims neither on nor off before it knows, and offers another try after a failure', async () => {
    const wrapper = mount(AgentSwitchCard, { props: { ...props, active: false, loaded: false }, global })
    expect(wrapper.find('.cqa-pill').exists()).toBe(false)
    expect(wrapper.find('input').exists()).toBe(false)
    expect(wrapper.get('[role="status"]').attributes('aria-label')).toBe('loading')
    await wrapper.setProps({ failed: true })
    expect(wrapper.find('[role="status"]').exists()).toBe(false)
    await wrapper.get('button').trigger('click')
    expect(wrapper.emitted('retry')).toHaveLength(1)
    // A known state stays on screen when a refresh fails.
    await wrapper.setProps({ loaded: true })
    expect(wrapper.find('input').exists()).toBe(true)
    expect(wrapper.find('button').exists()).toBe(true)
  })
})
