// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import RecommendationInsightsPanel from '../components/chat-memory/RecommendationInsightsPanel.vue'
import { orderItemCount, orderTotalAmount, orderTotalQuantity, safeProductImageUrl } from '../utils/recommend-job'

const mocks = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
}))

vi.mock('../api', () => ({ default: { get: mocks.get, post: mocks.post } }))

const Container = defineComponent({
  setup: (_, { slots, attrs }) => () => h('div', attrs, slots.default?.()),
})
const Table = defineComponent({
  setup: (_, { slots, attrs }) => () => h('table', attrs, slots.default?.()),
})
const Button = defineComponent({
  props: ['disabled', 'icon', 'to', 'loading'],
  setup: (props, { slots, attrs }) => () =>
    h('button', { ...attrs, disabled: props.disabled, 'data-icon': props.icon, 'data-to': props.to }, slots.default?.()),
})
const Field = defineComponent({
  props: ['modelValue', 'label', 'placeholder', 'type', 'disabled'],
  emits: ['update:modelValue'],
  setup: (props, { emit, attrs }) => () =>
    h('input', {
      ...attrs,
      value: Array.isArray(props.modelValue) ? props.modelValue.join(',') : props.modelValue ?? '',
      'aria-label': props.label || props.placeholder || 'input',
      type: props.type || 'text',
      disabled: props.disabled,
      onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value),
    }),
})
const Dialog = defineComponent({
  props: ['modelValue'],
  emits: ['update:modelValue'],
  setup: (props, { slots }) => () => (props.modelValue ? h('section', { role: 'dialog' }, slots.default?.()) : null),
})
const Tabs = defineComponent({
  props: ['modelValue'],
  emits: ['update:modelValue'],
  setup: (_, { slots, emit }) => () =>
    h('div', {
      onClick: (event: Event) => {
        const btn = (event.target as HTMLElement).closest('[value]')
        const value = btn?.getAttribute('value')
        if (value) emit('update:modelValue', value)
      },
    }, slots.default?.()),
})
const ProgressLinear = defineComponent({
  props: ['modelValue'],
  setup: (props) => () => h('div', { 'data-progress': props.modelValue }),
})

const wrappers: VueWrapper[] = []

function mountPanel(props: Record<string, unknown> = {}) {
  const wrapper = mount(RecommendationInsightsPanel, {
    props: {
      tenantId: 'tenant-a',
      canViewJobs: true,
      canViewAgents: true,
      ...props,
    },
    global: {
      stubs: {
        VAlert: Container,
        VBtn: Button,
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
        VPagination: Container,
        VProgressLinear: ProgressLinear,
        VRow: Container,
        VSelect: Field,
        VSpacer: Container,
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

const sampleStatus = {
  status: {
    finished_at: '2026-11-30T00:06:50Z',
    ok: true,
    history_since: '2024-11-30',
    overdue_cycles: 3,
  },
  counts: {
    due_customers: 4,
    due_cycles: 7,
    cycles: 12,
    customers: 10,
    cobuy_rules: 8,
    profiles: 9,
    lines: 30,
    vector_lines: 28,
  },
  jobs: [{ id: 'rec-job-1' }],
}

const sampleInsights = {
  customers: [
    {
      customer_code: 'S096',
      name: 'Trần Minh Sáng',
      region: 'Miền Nam',
      has_vector: true,
      orders: 18,
      lines: 9,
      last_order_at: '2026-11-12T00:00:00Z',
      recency_days: 18,
      frequency: 12,
      monetary: 48500000,
      rfm: 'R5F5M4',
      rfm_segment: 'Khách VIP',
      top_groups: [{ group: 'Mũ Fullface', share: 0.54 }, { group: 'Găng tay', share: 0.28 }],
      cycles_count: 5,
      overdue_count: 2,
      due_soon_count: 1,
      lapsed_count: 0,
      due_lines: [{ line: 'Quần LS2 Vento Lady', status: 'overdue', next_due_at: '2026-11-20T00:00:00Z', avg_qty: 2 }],
    },
    {
      customer_code: 'S052',
      name: 'Hoàng An',
      region: 'Miền Bắc',
      has_vector: true,
      orders: 6,
      lines: 4,
      last_order_at: '2026-11-20T00:00:00Z',
      recency_days: 10,
      frequency: 5,
      monetary: 12000000,
      rfm: 'R4F3M3',
      rfm_segment: 'Khách trung thành',
      top_groups: [{ group: 'Mũ 3/4', share: 0.8 }],
      cycles_count: 2,
      overdue_count: 0,
      due_soon_count: 1,
      lapsed_count: 0,
      due_lines: [{ line: 'Găng LS2 Jet II Man', status: 'due_soon', next_due_at: '2026-12-03T00:00:00Z', avg_qty: 3 }],
    },
  ],
  total: 2,
  page: 1,
  per_page: 20,
  rfm_segments: [
    { segment: 'Khách VIP', customers: 4, due_customers: 2, vector_customers: 4, monetary: 120000000 },
    { segment: 'Khách trung thành', customers: 6, due_customers: 2, vector_customers: 5, monetary: 55000000 },
  ],
  cycle_summary: {
    overdue: { cycles: 3, customers: 2 },
    due_soon: { cycles: 4, customers: 3 },
    not_due: { cycles: 4, customers: 5 },
    lapsed: { cycles: 1, customers: 1 },
  },
}

const sampleDetailResponse = {
  status: 'success',
  based_on: 'customer',
  top: [
    {
      line: 'Quần LS2 Vento Lady',
      parent_code: 'QLS2',
      brand: 'LS2',
      groups: ['Quần bảo hộ'],
      price_from: 2100000,
      price_to: 2300000,
      stock: 14,
      suggested_qty: 2,
      qty_basis: 'customer_recent_orders',
      score: 0.89,
      score_parts: { basket: 0.4, vector: 0.8, urgency: 1, price: 0.6 },
      labels: ['Quá hạn nhập lại'],
      reason: 'Đã quá hạn 10 ngày theo chu kỳ 14 ngày',
    },
  ],
  reminder: [
    {
      line: 'Quần LS2 Vento Lady',
      parent_code: 'QLS2',
      brand: 'LS2',
      groups: ['Quần bảo hộ'],
      price_from: 2100000,
      price_to: 2300000,
      stock: 14,
      suggested_qty: 2,
      labels: ['Quá hạn nhập lại'],
      reason: 'Đã quá hạn 10 ngày',
      cycle: { next_due: '2026-11-20' },
    },
  ],
  cobuy: [],
  upsell: [],
  expand: [],
  similar: [],
  debug: {
    candidates: 20,
    dropped: { out_of_stock: 1 },
    stock_checked: true,
    cobuy_loaded: true,
    top_groups: [{ group: 'Mũ Fullface', share: 0.54 }],
    rfm: { score: 'R5F5M4', segment: 'Khách VIP', recency_days: 18, frequency: 12, monetary: 48500000 },
    cycles: [
      {
        line: 'Quần LS2 Vento Lady',
        interval_days: 14,
        orders: 5,
        avg_qty: 2,
        last_order: '2026-11-06',
        next_due: '2026-11-20',
        status: 'overdue',
      },
    ],
  },
  history: {
    orders: 12,
    quantity: 45,
    amount: 48500000,
    first_order: '2026-01-05',
    last_order: '2026-11-12',
    top_lines: [{ line: 'Quần LS2 Vento Lady', quantity: 10, orders: 5, last_order: '2026-11-06', amount: 22000000, still_sold: true }],
    recent_orders: [
      {
        date: '2026-11-12',
        order_refs: ['SO-1001'],
        amount: 4200000,
        quantity: 5,
        items: [
          { sku: 'SKU-1', name: 'Quần LS2 Vento Lady - M', quantity: 2, amount: 2400000, image_url: 'https://cdn.example/sku-1.jpg' },
          { sku: 'SKU-2', name: 'Găng Tay EGO EMG-1 - L', quantity: 3, amount: 1800000, image_url: '' },
        ],
      },
    ],
  },
}

beforeEach(() => {
  mocks.get.mockReset().mockImplementation(async (url: string, config?: any) => {
    if (url.endsWith('/recommendations/status')) return { data: structuredClone(sampleStatus) }
    if (url.endsWith('/recommendations/settings')) return { data: { sales_tenant: 'bbi', settings: { history_months: 24 } } }
    if (url.endsWith('/recommendations/customer-insights')) {
      const segment = config?.params?.segment
      const filtered = segment ? sampleInsights.customers.filter(c => c.rfm_segment === segment) : sampleInsights.customers
      return { data: { ...structuredClone(sampleInsights), customers: filtered, total: filtered.length } }
    }
    if (url.endsWith('/recommendations/cycles')) {
      return {
        data: {
          cycles: [
            {
              customer_code: 'S096',
              name: 'S096 - Trần Minh Sáng',
              line: 'Quần LS2 Vento Lady',
              interval_days: 14,
              variation: 0.2,
              orders: 5,
              avg_qty: 2,
              last_order_at: '2026-11-06T00:00:00Z',
              next_due_at: '2026-11-20T00:00:00Z',
              status: 'overdue',
            },
          ],
          counts: { overdue: 3, due_soon: 4, not_due: 4, lapsed: 1 },
          limit: 200,
        },
      }
    }
    if (url.endsWith('/recommendations/cobuy')) {
      return {
        data: {
          rules: [{ line_a: 'Mũ Fullface A', line_b: 'Kính chắn gió A', confidence: 0.7, lift: 2.1, pair_baskets: 12, a_baskets: 17, avg_qty_b: 2 }],
          limit: 200,
        },
      }
    }
    return { data: {} }
  })
  mocks.post.mockReset().mockResolvedValue({ data: structuredClone(sampleDetailResponse) })
})

afterEach(() => {
  wrappers.splice(0).forEach(w => w.unmount())
})

describe('RecommendationInsightsPanel', () => {
  it('renders KPI scorecards, RFM & cycle breakdowns, and customer insights list', async () => {
    const wrapper = mountPanel()
    await flushPromises()

    expect(wrapper.text()).toContain('Tổng hợp gợi ý sản phẩm theo khách hàng')
    expect(wrapper.text()).toContain('Nguồn: bbi')
    expect(wrapper.text()).toContain('Khách cần nhắc nhập')
    expect(wrapper.text()).toContain('Khách VIP')
    expect(wrapper.text()).toContain('S096')
    expect(wrapper.text()).toContain('Trần Minh Sáng')
    expect(wrapper.text()).toContain('Quần LS2 Vento Lady')
    expect(wrapper.text()).toContain('2 quá hạn')
  })

  it('filters customers when clicking an RFM segment and opens cycles when clicking cycle breakdown', async () => {
    const wrapper = mountPanel()
    await flushPromises()

    const vipBtn = wrapper.findAll('button.breakdown-row').find(b => b.text().includes('Khách VIP'))!
    await vipBtn.trigger('click')
    await flushPromises()

    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/tenant-a/recommendations/customer-insights', {
      params: expect.objectContaining({ segment: 'Khách VIP', page: 1 }),
    })
    expect(wrapper.findAll('table.customer-insights-table tbody tr')).toHaveLength(1)

    const overdueCycleBtn = wrapper.findAll('button.breakdown-row').find(b => b.text().includes('Quá hạn'))!
    await overdueCycleBtn.trigger('click')
    await flushPromises()

    expect((wrapper.vm as any).subTab).toBe('cycles')
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/tenant-a/recommendations/cycles', {
      params: { status: 'overdue', q: '' },
    })
  })

  it('opens customer recommendation detail dialog and loads top recommendations, streams, cycles, and history', async () => {
    const wrapper = mountPanel()
    await flushPromises()

    await wrapper.get('[data-testid="view-customer-S096"]').trigger('click')
    await flushPromises()

    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-a/recommendations/test', {
      customer_code: 'S096',
      products: [],
      goal: 'all',
      with_history: true,
    })

    const dialog = wrapper.get('section[role="dialog"]')
    expect(dialog.text()).toContain('S096 - Trần Minh Sáng')
    expect(dialog.text()).toContain('Quần LS2 Vento Lady')
    expect(dialog.text()).toContain('Đã quá hạn 10 ngày theo chu kỳ 14 ngày')
    expect(dialog.text()).toContain('tồn 14')

    await dialog.get('[data-testid="detail-tab-streams"]').trigger('click')
    await flushPromises()
    expect(dialog.text()).toContain('Nhắc nhập lại')

    await dialog.get('[data-testid="detail-tab-cycles"]').trigger('click')
    await flushPromises()
    expect(dialog.text()).toContain('14')

    await dialog.get('[data-testid="detail-tab-history"]').trigger('click')
    await flushPromises()

    const topLinesSection = dialog.get('[data-testid="history-top-lines-section"]')
    const recentOrdersSection = dialog.get('[data-testid="history-recent-orders-section"]')
    expect(topLinesSection.element.compareDocumentPosition(recentOrdersSection.element) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()

    const invoiceCard = dialog.get('[data-testid="recent-order-card-2026-11-12"]')
    expect(invoiceCard.text()).toContain('12/11/2026')
    expect(invoiceCard.text()).toContain('4.200.000đ')
    expect(invoiceCard.text()).toContain('2 mặt hàng · SL 5')
    expect(invoiceCard.text()).not.toContain('Quần LS2 Vento Lady - M')
    expect(invoiceCard.text()).not.toContain('SO-1001')

    await invoiceCard.trigger('click')
    await flushPromises()

    const mainCard = wrapper.get('[data-testid="customer-detail-card"]')
    expect(mainCard.classes()).toContain('main-window-disabled')
    expect(mainCard.attributes('inert')).toBeDefined()

    const sidePanel = wrapper.get('[data-testid="order-detail-side-panel"]')
    expect(sidePanel.text()).toContain('12/11/2026')
    expect(sidePanel.text()).toContain('SO-1001')
    expect(sidePanel.text()).toContain('Quần LS2 Vento Lady - M')
    expect(sidePanel.text()).toContain('SKU-1')
    expect(sidePanel.text()).toContain('Găng Tay EGO EMG-1 - L')
    expect(sidePanel.text()).toContain('SKU-2')
    expect(sidePanel.findAll('[data-testid="order-sku-item"]')).toHaveLength(2)

    const realImg = sidePanel.get('[data-testid="sku-real-image"]')
    expect(realImg.attributes('src')).toBe('https://cdn.example/sku-1.jpg')
    expect(sidePanel.findAll('[data-testid="sku-dummy-image"]')).toHaveLength(1)

    await realImg.trigger('error')
    await flushPromises()
    expect(sidePanel.findAll('[data-testid="sku-real-image"]')).toHaveLength(0)
    expect(sidePanel.findAll('[data-testid="sku-dummy-image"]')).toHaveLength(2)

    await sidePanel.get('[data-testid="close-order-side-panel"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-testid="order-detail-side-panel"]').exists()).toBe(false)
    expect(mainCard.classes()).not.toContain('main-window-disabled')
    expect(mainCard.attributes('inert')).toBeUndefined()
  })

  it('blocks dismissing main dialog while order side panel is open and validates order helper utilities', async () => {
    expect(orderItemCount({ date: '2026-11-12', items: [{ sku: 'A', name: 'A', quantity: 2 }, { sku: 'B', name: 'B', quantity: 3 }] })).toBe(2)
    expect(orderTotalQuantity({ date: '2026-11-12', items: [{ sku: 'A', name: 'A', quantity: 2 }, { sku: 'B', name: 'B', quantity: 3 }] })).toBe(5)
    expect(orderTotalAmount({ date: '2026-11-12', items: [{ sku: 'A', name: 'A', quantity: 2, amount: 1000 }, { sku: 'B', name: 'B', quantity: 1, amount: 500 }] })).toBe(1500)
    expect(orderTotalAmount({ date: '2026-11-12', amount: 0, items: [{ sku: 'A', name: 'A', quantity: 2, amount: 1000 }] })).toBe(0)
    expect(orderTotalAmount({ date: '2026-11-12', items: [{ sku: 'A', name: 'A', quantity: 2, amount: -1500 }, { sku: 'B', name: 'B', quantity: 1, amount: 500 }] })).toBe(-1000)
    expect(orderTotalAmount({ date: '2026-11-12', items: [{ sku: 'A', name: 'A', quantity: 2 }] })).toBeNull()
    expect(safeProductImageUrl('https://cdn.example/a.jpg')).toBe('https://cdn.example/a.jpg')
    expect(safeProductImageUrl('/api/v1/img.png')).toBe('/api/v1/img.png')
    expect(safeProductImageUrl('javascript:alert(1)')).toBe('')
    expect(safeProductImageUrl('//evil.example/x.png')).toBe('')

    const wrapper = mountPanel()
    await flushPromises()
    await wrapper.get('[data-testid="view-customer-S096"]').trigger('click')
    await flushPromises()

    const dialog = wrapper.get('section[role="dialog"]')
    await dialog.get('[data-testid="detail-tab-history"]').trigger('click')
    await flushPromises()
    await dialog.get('[data-testid="recent-order-card-2026-11-12"]').trigger('click')
    await flushPromises()

    const mainDialogComp = wrapper.findAllComponents(Dialog)[0]!
    mainDialogComp.vm.$emit('update:modelValue', false)
    await flushPromises()
    expect((wrapper.vm as any).detailOpen).toBe(true)
    expect(wrapper.find('[data-testid="order-detail-side-panel"]').exists()).toBe(true)

    const sideDialogComp = wrapper.findAllComponents(Dialog)[1]!
    sideDialogComp.vm.$emit('update:modelValue', false)
    await flushPromises()
    expect(wrapper.find('[data-testid="order-detail-side-panel"]').exists()).toBe(false)

    mainDialogComp.vm.$emit('update:modelValue', false)
    await flushPromises()
    expect((wrapper.vm as any).detailOpen).toBe(false)
  })

  it('switches to history tab gracefully when recommendation engine returns no_signal', async () => {
    mocks.post.mockResolvedValueOnce({
      data: {
        status: 'no_signal',
        message: 'Các dòng đã nhập không còn trong danh mục gợi ý.',
        repurchase_cycles: [],
        history: sampleDetailResponse.history,
      },
    })

    const wrapper = mountPanel({ customerRequest: { code: 'S096', name: 'Trần Minh Sáng', seq: 1 } })
    await flushPromises()

    const dialog = wrapper.get('section[role="dialog"]')
    expect(dialog.text()).toContain('Các dòng đã nhập không còn trong danh mục gợi ý.')
    expect(dialog.text()).toContain('4.200.000đ')
    expect(dialog.text()).toContain('2 mặt hàng · SL 5')
  })
})
