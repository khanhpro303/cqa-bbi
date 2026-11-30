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

describe('RecommendationJob tables formatting and layout', () => {
  const baseJob = {
    id: 'rec-job-1',
    name: 'Gợi ý sản phẩm: làm mới hằng đêm',
    is_active: true,
    schedule_cron: '30 1 * * *',
    last_run_at: '2026-11-30T00:06:50Z',
    last_run_status: 'success',
    created_at: '2026-11-29T00:00:00Z',
  }

  it('formats the cycle data and sorts by name, number of purchase days, and date', async () => {
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/recommendations/settings')) return { data: structuredClone(sampleSettings) }
      if (url.endsWith('/recommendations/status')) return { data: structuredClone(sampleStatus) }
      if (url.endsWith('/recommendations/cycles')) {
        return {
          data: {
            cycles: [
              {
                customer_code: 'S096',
                name: 'S096 - Trần Minh Sáng',
                line: 'Quần LS2 Vento Lady',
                interval_days: 148,
                variation: 0.72,
                orders: 3,
                avg_qty: 1.727,
                last_order_at: '2025-10-04T00:00:00+07:00',
                next_due_at: '2026-03-01T00:00:00+07:00',
                status: 'overdue',
              },
              {
                customer_code: 'S052',
                name: '',
                line: 'Găng LS2 Jet II Man',
                interval_days: 146,
                variation: 0.2,
                orders: 1200,
                avg_qty: 0.25,
                last_order_at: '2025-09-24T00:00:00+07:00',
                next_due_at: '2026-02-17T00:00:00+07:00',
                status: 'due_soon',
              },
            ],
            counts: { overdue: 968, due_soon: 196, lapsed: 1371, not_due: 1012 },
            limit: 200,
          },
        }
      }
      if (url.endsWith('/recommendations/cobuy')) return { data: { rules: [], limit: 200 } }
      if (url.endsWith('/runs')) return { data: [] }
      return { data: {} }
    })

    const wrapper = mountView(RecommendationJob, { job: baseJob, tenantId: 'tenant-a' })
    await flushPromises()

    expect(wrapper.text()).toContain('(1.164)')
    expect(wrapper.get('table.rec-table thead').text()).toContain('SL trung bình/ngày nhập')
    const rows = wrapper.findAll('table.rec-table tbody tr')
    expect(rows).toHaveLength(2)

    const r1 = rows[0]!.findAll('td')
    expect(r1[0]!.get('.cell-customer').text()).toBe('S096 · Trần Minh Sáng')
    expect(r1[0]!.get('.cell-customer').attributes('title')).toBe('S096 - Trần Minh Sáng')
    expect(r1[1]!.get('.cell-line').text()).toBe('Quần LS2 Vento Lady')
    expect(r1[2]!.text().replace(/\s+/g, ' ').trim()).toBe('~148 ngày')
    expect(r1[3]!.text()).toBe('3')
    expect(r1[4]!.text()).toBe('2')
    expect(r1[4]!.attributes('title')).toBe('1,727')
    expect(r1[5]!.text()).toBe('04/10/2025')
    expect(r1[6]!.text()).toBe('01/03/2026')
    expect(r1[7]!.text()).toBe('Quá hạn')

    const r2 = rows[1]!.findAll('td')
    expect(r2[0]!.get('.cell-customer').text()).toBe('S052')
    expect(r2[2]!.text().replace(/\s+/g, ' ').trim()).toBe('146 ngày')
    expect(r2[3]!.text()).toBe('1.200')
    expect(r2[4]!.text()).toBe('0')
    expect(r2[4]!.attributes('title')).toBe('0,25')
    expect(r2[5]!.text()).toBe('24/09/2025')
    expect(r2[6]!.text()).toBe('17/02/2026')

    const table = wrapper.get('table.cycle-table')
    const firstCustomer = () => table.get('tbody tr .cell-customer').text()
    const headers = table.findAll('th')
    const product = headers[1]!
    const orderDays = headers[3]!
    const lastOrder = headers[5]!
    expect(orderDays.text()).toContain('Số ngày có nhập')
    expect(r1[3]!.attributes('data-label')).toBe('Số ngày có nhập')

    await product.get('button').trigger('click')
    expect(product.attributes('aria-sort')).toBe('ascending')
    expect(firstCustomer()).toBe('S052')
    await product.get('button').trigger('click')
    expect(product.attributes('aria-sort')).toBe('descending')
    expect(firstCustomer()).toContain('S096')

    await orderDays.get('button').trigger('click')
    expect(product.attributes('aria-sort')).toBeUndefined()
    expect(firstCustomer()).toContain('S096')
    await orderDays.get('button').trigger('click')
    expect(firstCustomer()).toBe('S052')

    await lastOrder.get('button').trigger('click')
    expect(firstCustomer()).toBe('S052')
    await lastOrder.get('button').trigger('click')
    expect(firstCustomer()).toContain('S096')
    await lastOrder.get('button').trigger('click')
    await wrapper.findAll('button').find(button => button.text() === 'Bỏ sắp xếp')!.trigger('click')
    expect(lastOrder.attributes('aria-sort')).toBeUndefined()
    expect(firstCustomer()).toContain('S096')
  })

  it('formats cobuy rules and run history tables cleanly and guards zero timestamps', async () => {
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/recommendations/settings')) return { data: structuredClone(sampleSettings) }
      if (url.endsWith('/recommendations/status')) return { data: structuredClone(sampleStatus) }
      if (url.endsWith('/recommendations/cycles')) return { data: { cycles: [], counts: {}, limit: 200 } }
      if (url.endsWith('/recommendations/cobuy')) {
        return {
          data: {
            rules: [
              {
                line_a: 'Mũ Fullface LS2 FF800 Storm II',
                line_b: 'Kính chắn gió LS2 FF800',
                confidence: 0.684,
                lift: 2.333,
                pair_baskets: 1024,
                a_baskets: 1500,
                avg_qty_b: 1234.567,
              },
              {
                line_a: 'Quần LS2', line_b: 'Giày LS2', confidence: 0.41, lift: 1.6,
                pair_baskets: 11, a_baskets: 27, avg_qty_b: 2.49,
              },
              {
                line_a: 'Áo LS2', line_b: 'Găng LS2', confidence: 0.52, lift: 1.9,
                pair_baskets: 14, a_baskets: 27, avg_qty_b: 2.4,
              },
            ],
            limit: 200,
          },
        }
      }
      if (url.endsWith('/runs')) {
        return {
          data: [
            {
              id: 'run-2',
              started_at: '2026-11-30T00:00:00Z',
              finished_at: '2026-11-30T00:02:00Z',
              status: 'success',
              summary: JSON.stringify({ due_customers: 4, cycles: 12, cobuy_rules: 8, profiles: 9, purchases: 1200 }),
              error_message: '',
            },
            {
              id: 'run-1',
              started_at: '2026-11-29T00:00:00Z',
              finished_at: '0001-01-01T00:00:00Z',
              status: 'running',
              summary: '',
              error_message: '',
            },
          ],
        }
      }
      return { data: {} }
    })

    const wrapper = mountView(RecommendationJob, { job: baseJob, tenantId: 'tenant-a' })
    await flushPromises()

    await wrapper.get('button[value="cobuy"]').trigger('click')
    await flushPromises()
    const cobuyCells = wrapper.findAll('table.rec-table tbody tr')[0]!.findAll('td')
    expect(cobuyCells[0]!.get('.cell-line').attributes('title')).toBe('Mũ Fullface LS2 FF800 Storm II')
    expect(cobuyCells[2]!.text()).toBe('68%')
    expect(cobuyCells[3]!.text()).toBe('2,3×')
    expect(cobuyCells[4]!.text()).toBe('1.024')
    expect(cobuyCells[5]!.text()).toBe('1.500')
    expect(wrapper.get('table.rec-table thead').text()).toContain('SL B trung bình/lần mua kèm')
    expect(cobuyCells[6]!.text()).toBe('1.235')
    expect(cobuyCells[6]!.attributes('title')).toBe('1.234,567')
    const cobuy = wrapper.get('table.cobuy-table')
    const quantityHeader = cobuy.get('th:last-child button')
    await quantityHeader.trigger('click')
    expect(cobuy.findAll('tbody tr td:first-child').map(cell => cell.text())).toEqual(['Áo LS2', 'Quần LS2', 'Mũ Fullface LS2 FF800 Storm II'])
    expect(cobuy.findAll('tbody tr td:last-child').map(cell => cell.text())).toEqual(['2', '2', '1.235'])
    await quantityHeader.trigger('click')
    expect(cobuy.get('tbody tr td').text()).toBe('Mũ Fullface LS2 FF800 Storm II')

    await wrapper.get('button[value="history"]').trigger('click')
    await flushPromises()
    const histRows = wrapper.findAll('table.history-table tbody tr')
    expect(histRows).toHaveLength(2)
    expect(histRows[0]!.findAll('td')[2]!.text()).toBe('2 phút')
    expect(histRows[0]!.findAll('td')[3]!.text()).toContain('1.200 dòng lịch sử')
    expect(histRows[1]!.findAll('td')[2]!.text()).toBe('—')
    const history = wrapper.get('table.history-table')
    const startedHeader = history.get('th:first-child button')
    await startedHeader.trigger('click')
    expect(history.get('tbody tr td').text()).toContain('29/11/2026')
    await startedHeader.trigger('click')
    expect(history.get('tbody tr td').text()).toContain('30/11/2026')
  })

  it('hides customer and cobuy tabs when ai_agents view permission is missing', async () => {
    mocks.auth.canView.mockImplementation((perm?: string) => perm !== 'ai_agents')
    const wrapper = mountView(RecommendationJob, { job: baseJob, tenantId: 'tenant-a' })
    await flushPromises()

    const tabTexts = wrapper.findAll('button').map(b => b.text())
    expect(tabTexts).not.toContain('Khách cần nhắc nhập')
    expect(tabTexts).not.toContain('Hàng hay mua kèm')
    expect(tabTexts).toContain('Lịch sử chạy')
  })
})
