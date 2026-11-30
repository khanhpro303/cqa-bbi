// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { cronDailyTime, dailyTimeCron, describeSchedule, parseRunSummary, trendPoints } from '../utils/recommend-job'
import Recommendations from '../views/Recommendations.vue'
import RecommendationJob from '../components/RecommendationJob.vue'

const mocks = vi.hoisted(() => ({
  auth: {
    tenantPerms: { role: 'owner', permissions: { jobs: 'rwd', ai_agents: 'rw', orders: 'r' } },
    canEdit: vi.fn(() => true),
    canView: vi.fn(() => true),
  },
  get: vi.fn(),
  post: vi.fn(),
  put: vi.fn(),
  route: { params: { tenantId: 'tenant-a' } },
  router: { push: vi.fn(), replace: vi.fn() },
}))

vi.mock('../stores/auth', () => ({ useAuthStore: () => mocks.auth }))
vi.mock('../api', () => ({ default: { get: mocks.get, post: mocks.post, put: mocks.put } }))
vi.mock('vue-router', () => ({ useRoute: () => mocks.route, useRouter: () => mocks.router }))
vi.mock('vue-chartjs', () => ({
  Line: defineComponent({ name: 'LineChart', setup: () => () => h('div', { 'data-testid': 'trend-chart' }) }),
}))
vi.mock('vuetify', () => ({
  useTheme: () => ({ current: { value: { colors: { primary: '#d32f2f' } } } }),
}))

const Container = defineComponent({ setup: (_, { slots, attrs }) => () => h('div', attrs, slots.default?.()) })
const Table = defineComponent({ setup: (_, { slots, attrs }) => () => h('table', attrs, slots.default?.()) })
const Button = defineComponent({
  props: ['disabled', 'icon', 'to', 'loading'],
  setup: (props, { slots, attrs }) => () =>
    h('button', { ...attrs, disabled: props.disabled, 'data-icon': props.icon, 'data-to': props.to }, slots.default?.()),
})
const Field = defineComponent({
  props: ['modelValue', 'label', 'type', 'disabled'],
  emits: ['update:modelValue'],
  setup: (props, { emit }) => () =>
    h('input', {
      value: props.modelValue,
      'aria-label': props.label,
      type: props.type || 'text',
      disabled: props.disabled,
      onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value),
    }),
})
const Dialog = defineComponent({
  props: ['modelValue'],
  setup: (props, { slots }) => () => (props.modelValue ? h('section', { role: 'dialog' }, slots.default?.()) : null),
})
const Tabs = defineComponent({
  emits: ['update:modelValue'],
  setup: (_, { slots, emit }) => () =>
    h('div', {
      onClick: (event: Event) => {
        const value = (event.target as HTMLElement).getAttribute('value')
        if (value) emit('update:modelValue', value)
      },
    }, slots.default?.()),
})

const wrappers: VueWrapper[] = []

function mountView(component: any, props: Record<string, unknown> = {}) {
  const wrapper = mount(component, {
    props,
    global: {
      stubs: {
        VAlert: Container,
        VAutocomplete: Field,
        VBtn: Button,
        VBtnToggle: Container,
        VCard: Container,
        VCardActions: Container,
        VCardText: Container,
        VCardTitle: Container,
        VChip: Container,
        VChipGroup: Container,
        VCol: Container,
        VCombobox: Field,
        VDialog: Dialog,
        VDivider: Container,
        VIcon: Container,
        VRow: Container,
        VSelect: Field,
        VSlider: Field,
        VSnackbar: Dialog,
        VSpacer: Container,
        VSwitch: Field,
        VTab: Button,
        VTable: Table,
        VTabs: Tabs,
        VTextField: Field,
      },
    },
  })
  wrappers.push(wrapper)
  return wrapper
}

const sampleSettings = {
  settings: {
    history_months: 24,
    half_life_days: 90,
    recent_days: 3,
    user_weight: 0.4,
    candidates: 20,
    max_per_stream: 5,
    expand_top_groups: 3,
    expand_price_tolerance: 0.3,
    require_stock: true,
    excluded_groups: [],
    upsell_min_similarity: 0.85,
    upsell_min_price_uplift: 0.05,
    upsell_require_same_group: true,
    cycle_min_orders: 3,
    cycle_due_soon_ratio: 0.8,
    cycle_lapsed_ratio: 3,
    reminder_include_lapsed: false,
    cobuy_months: 6,
    cobuy_min_support: 3,
    cobuy_min_confidence: 0.05,
    cobuy_min_lift: 1.2,
    cobuy_max_basket_lines: 60,
    top_n: 8,
    weights: { basket: 0.35, vector: 0.25, urgency: 0.3, price: 0.1 },
  },
  defaults: { history_months: 24 },
  sales_tenant: 'bbi',
  sales_tenants_allowed: ['bbi', 'other'],
}

const sampleStatus = {
  status: {
    finished_at: '2026-11-30T00:06:50Z',
    ok: true,
    history_since: '2024-11-30',
  },
  counts: { due_customers: 4, due_cycles: 7, cycles: 12, customers: 10, cobuy_rules: 8, profiles: 9, lines: 30, vector_lines: 28 },
  jobs: [{ id: 'rec-job-1' }],
}

beforeEach(() => {
  mocks.auth.tenantPerms.role = 'owner'
  mocks.auth.canEdit.mockReturnValue(true)
  mocks.auth.canView.mockReturnValue(true)
  mocks.get.mockReset().mockImplementation(async (url: string) => {
    if (url.endsWith('/recommendations/settings')) return { data: structuredClone(sampleSettings) }
    if (url.endsWith('/recommendations/status')) return { data: structuredClone(sampleStatus) }
    if (url.endsWith('/recommendations/cycles')) return { data: { cycles: [], counts: {}, limit: 200 } }
    if (url.endsWith('/recommendations/cobuy')) return { data: { rules: [] } }
    if (url.endsWith('/recommendations/customers')) return { data: { customers: [] } }
    if (url.endsWith('/runs')) return { data: [] }
    return { data: {} }
  })
  mocks.post.mockReset().mockResolvedValue({ data: {} })
  mocks.put.mockReset().mockImplementation(async (_url: string, body: any) => ({ data: { sales_tenant: body.sales_tenant?.trim() || '' } }))
})

afterEach(() => {
  wrappers.splice(0).forEach(w => w.unmount())
})

describe('recommend job helpers', () => {
  it('converts between a daily cron and a time', () => {
    expect(cronDailyTime('30 1 * * *')).toBe('01:30')
    expect(cronDailyTime('0 23 * * *')).toBe('23:00')
    expect(cronDailyTime('0 */6 * * *')).toBe('')
    expect(cronDailyTime('61 1 * * *')).toBe('')
    expect(dailyTimeCron('01:30')).toBe('30 1 * * *')
    expect(dailyTimeCron('24:00')).toBe('')
    expect(dailyTimeCron('')).toBe('')
  })

  it('describes the schedule in plain words', () => {
    expect(describeSchedule('30 1 * * *', true)).toBe('Hằng ngày lúc 01:30')
    expect(describeSchedule('0 */6 * * *', true)).toContain('0 */6 * * *')
    expect(describeSchedule('30 1 * * *', false)).toContain('Đang tắt')
  })

  it('charts one metric over successful runs, oldest first', () => {
    const run = (id: string, at: string, status: string, summary: object | string) => ({
      id, started_at: at, finished_at: at, status, error_message: '', summary: typeof summary === 'string' ? summary : JSON.stringify(summary),
    })
    const runs = [
      run('c', '2026-11-29T18:30:00Z', 'success', { due_customers: 12 }),
      run('b', '2026-11-28T18:30:00Z', 'error', { due_customers: 0 }),
      run('a', '2026-11-27T18:30:00Z', 'success', { due_customers: 9 }),
      run('old', '2026-11-26T18:30:00Z', 'success', { message: 'before the counts existed' }),
      run('bad', '2026-11-25T18:30:00Z', 'success', 'not json'),
    ]
    expect(trendPoints(runs, 'due_customers').map(p => p.value)).toEqual([9, 12])
    expect(trendPoints(runs, 'due_customers', 1).map(p => p.value)).toEqual([12])
    expect(parseRunSummary('not json')).toEqual({})
  })
})

describe('Recommendations page and RecommendationJob detail separation', () => {
  it('omits the automated task and data source card from Recommendations view', async () => {
    const wrapper = mountView(Recommendations)
    await flushPromises()

    expect(wrapper.text()).toContain('Thông số gợi ý')
    expect(wrapper.text()).not.toContain('Tác vụ chạy tự động')
    expect(wrapper.text()).not.toContain('Mở tác vụ')
    expect(wrapper.find('input[aria-label="Mã tenant trong DB bán hàng"]').exists()).toBe(false)
    expect(mocks.get.mock.calls.some(([url]) => String(url).endsWith('/recommendations/status'))).toBe(false)
  })

  it('renders full job info, last run fallback, and editable sales tenant source inside RecommendationJob', async () => {
    const job = {
      id: 'rec-job-1',
      name: 'Gợi ý sản phẩm: làm mới hằng đêm',
      is_active: false,
      schedule_cron: '30 1 * * *',
      last_run_at: null,
      last_run_status: '',
      created_at: '2026-11-29T00:00:00Z',
    }
    const wrapper = mountView(RecommendationJob, { job, tenantId: 'tenant-a' })
    await flushPromises()

    // Falls back to status.finished_at / status.ok when no JobRun record exists yet
    expect(wrapper.text()).toContain('Thành công')
    expect(wrapper.text()).toContain('Lịch sử bán hàng của mã bbi')
    expect(wrapper.text()).toContain('(bbi, other)')
    expect(wrapper.text()).toContain('Bot không tự tính lại mỗi lần chat')

    const input = wrapper.get('input[aria-label="Mã tenant trong DB bán hàng"]')
    expect((input.element as HTMLInputElement).disabled).toBe(false)
    await input.setValue('other')
    const saveBtn = wrapper.findAll('button').find(b => b.text() === 'Lưu')!
    await saveBtn.trigger('click')
    await flushPromises()

    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-a/recommendations/sales-source', { sales_tenant: 'other' })
    expect(wrapper.text()).toContain('Lịch sử bán hàng của mã other')
  })

  it('rounds average quantities in both tabs and shows Vietnamese decimals on hover', async () => {
    const defaultGet = mocks.get.getMockImplementation()!
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/recommendations/cycles')) {
        return { data: { cycles: [{
          customer_code: 'S084', line: 'LS2 OF603 Carbon', orders: 11, interval_days: 39.3,
          avg_qty: 1.727, last_order_at: '2026-09-01', next_due_at: '2026-10-11', status: 'overdue',
        }], counts: {}, limit: 200 } }
      }
      if (url.endsWith('/recommendations/cobuy')) {
        return { data: { rules: [{
          line_a: 'LS2 OF603 Carbon', line_b: 'Kính LS2', confidence: 0.7, lift: 1.5,
          pair_baskets: 7, a_baskets: 10, avg_qty_b: 1234.567,
        }] } }
      }
      return defaultGet(url)
    })

    const wrapper = mountView(RecommendationJob, { job: { id: 'rec-job-1' }, tenantId: 'tenant-a' })
    await flushPromises()

    expect(wrapper.get('thead').text()).toContain('SL trung bình/ngày nhập')
    const cycleQuantity = wrapper.get('tbody td:nth-child(5)')
    expect(cycleQuantity.text()).toBe('2')
    expect(cycleQuantity.attributes('title')).toBe('1,727')

    await wrapper.get('button[value="cobuy"]').trigger('click')
    await flushPromises()

    expect(wrapper.get('thead').text()).toContain('SL B trung bình/lần mua kèm')
    const cobuyQuantity = wrapper.get('tbody td:nth-child(7)')
    expect(cobuyQuantity.text()).toBe('1.235')
    expect(cobuyQuantity.attributes('title')).toBe('1.234,567')
  })

  it('disables sales tenant editing for non-owner roles in RecommendationJob', async () => {
    mocks.auth.tenantPerms.role = 'admin'
    const job = {
      id: 'rec-job-1',
      name: 'Gợi ý sản phẩm: làm mới hằng đêm',
      is_active: true,
      schedule_cron: '30 1 * * *',
      last_run_at: '2026-11-30T00:06:50Z',
      last_run_status: 'success',
      created_at: '2026-11-29T00:00:00Z',
    }
    const wrapper = mountView(RecommendationJob, { job, tenantId: 'tenant-a' })
    await flushPromises()

    const input = wrapper.get('input[aria-label="Mã tenant trong DB bán hàng"]')
    expect((input.element as HTMLInputElement).disabled).toBe(true)
    expect(wrapper.findAll('button').find(b => b.text() === 'Lưu')).toBeUndefined()
  })
})
