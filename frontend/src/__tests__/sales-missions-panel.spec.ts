// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import SalesMissionsPanel from '../components/ai-agents/SalesMissionsPanel.vue'
import viMessages from '../i18n/ai-agents-vi'
import enMessages from '../i18n/ai-agents-en'

const mocks = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn() }))
const eventRefresh = vi.hoisted(() => vi.fn())
vi.mock('../api', () => ({ default: mocks }))
vi.mock('../composables/useTenantEvents', () => ({ useTenantEventRefresh: eventRefresh }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) => params ? `${key}:${JSON.stringify(params)}` : key,
    te: (key: string) => key in viMessages,
  }),
}))

const mission = {
  id: 'm1', title: 'Xả lô FF800 2205', customer_code: 'S062', customer_name: 'Minh Anh', sku: 'FF800-2205', product_name: 'LS2 FF800',
  unit: 'Cái', quantity: 100, whole_lot: true, list_price: 2030000, opening_price: 1700000, floor_price: 1500000, max_step: 70000,
  brief: '', agent_key: '', close_mode: 'customer_confirm', alert_group_id: '', status: 'active', deadline: null, current_offer: 1650000,
  customer_bid: 1400000, offers: 2, agreed_price: 0, agreed_quantity: 0, order_code: '', outcome: '',
}

const facts = {
  sku: 'FF800-2205', name: 'LS2 FF800', unit: 'Cái', list_price: 2050000, purchase_price: 1450000, synced_at: '2026-12-06T01:00:00Z',
  live: true, copy_sku: 'FF800-2205_DK', stock: 42, customer_last: { price: 1750000, quantity: 20, date: '2026-11-01T00:00:00Z', order_ref: 'SO-9' },
}

function routeGet(options: Record<string, unknown>) {
  return async (url: string) => {
    if (url === '/tenants/t1/sales-missions') return { data: { missions: [mission] } }
    if (url === '/tenants/t1/sales-missions/options') return { data: options }
    if (url === '/tenants/t1/sales-missions/product') return { data: { product: facts } }
    if (url === '/tenants/t1/sales-missions/m1') return { data: { mission: { ...mission, bot_brief: 'Giá chào (mục tiêu): 1.700.000 đ' }, events: [] } }
    throw new Error(`unexpected GET ${url}`)
  }
}

const stubs = { global: { mocks: { $t: (key: string, p?: unknown) => p ? `${key}:${JSON.stringify(p)}` : key }, renderStubDefaultSlot: true } }

describe('SalesMissionsPanel', () => {
  beforeEach(() => {
    eventRefresh.mockReset()
    mocks.get.mockReset()
    mocks.post.mockReset()
    mocks.put.mockReset()
  })

  it('refreshes the mission list after a mission is created from Zalo', async () => {
    mocks.get.mockImplementation(routeGet({ agents_enabled: true, agents: [], alert_groups: [] }))
    shallowMount(SalesMissionsPanel, { props: { tenantId: 't1', canEdit: true }, ...stubs })
    await flushPromises()
    const [tenant, event, refresh] = eventRefresh.mock.calls[0]
    expect(tenant()).toBe('t1')
    expect(event).toBe('sales_missions_updated')
    await refresh()
    expect(mocks.get.mock.calls.filter(call => call[0] === '/tenants/t1/sales-missions')).toHaveLength(2)
  })

  it('keeps a newer realtime snapshot when an older load finishes late', async () => {
    let releaseOld!: (value: unknown) => void
    let listCalls = 0
    mocks.get.mockImplementation(async (url: string) => {
      if (url === '/tenants/t1/sales-missions/options') return { data: { agents_enabled: true, agents: [], alert_groups: [] } }
      if (url === '/tenants/t1/sales-templates') return { data: { templates: [] } }
      if (url === '/tenants/t1/sales-missions') {
        listCalls++
        if (listCalls === 1) return new Promise(resolve => { releaseOld = resolve })
        return { data: { missions: [{ ...mission, id: 'newer', title: 'Nhiệm vụ mới từ Zalo' }] } }
      }
      throw new Error(`unexpected GET ${url}`)
    })
    const wrapper = shallowMount(SalesMissionsPanel, { props: { tenantId: 't1', canEdit: true }, ...stubs })
    await Promise.resolve()
    await (wrapper.vm as any).load()
    releaseOld({ data: { missions: [{ ...mission, id: 'older', title: 'Dữ liệu cũ' }] } })
    await flushPromises()
    expect((wrapper.vm as any).missions.map((item: any) => item.id)).toEqual(['newer'])
  })

  it('lists missions with the floor price for managers and warns when no agent can run them', async () => {
    mocks.get.mockImplementation(routeGet({ agents_enabled: true, agents: [], alert_groups: [] }))
    const wrapper = shallowMount(SalesMissionsPanel, { props: { tenantId: 't1', canEdit: true }, ...stubs })
    await flushPromises()
    const html = wrapper.html()
    expect(html).toContain('Xả lô FF800 2205')
    expect(html).toContain('1.500.000')
    expect(html).toContain('1.650.000')
    expect(wrapper.find('[data-testid="sm-warn-no-agent"]').exists()).toBe(true)
  })

  it('warns when Agents AI is off', async () => {
    mocks.get.mockImplementation(routeGet({ agents_enabled: false, agents: [{ key: 'sale', name: 'Sale', is_active: true }], alert_groups: [] }))
    const wrapper = shallowMount(SalesMissionsPanel, { props: { tenantId: 't1', canEdit: true }, ...stubs })
    await flushPromises()
    expect(wrapper.find('[data-testid="sm-warn-agents-off"]').exists()).toBe(true)
  })

  it('saves a new mission and shows a field error from the server next to the field', async () => {
    mocks.get.mockImplementation(routeGet({ agents_enabled: true, agents: [{ key: 'sale', name: 'Sale', is_active: true }], alert_groups: [] }))
    const wrapper = shallowMount(SalesMissionsPanel, { props: { tenantId: 't1', canEdit: true }, ...stubs })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.openEditor(null)
    Object.assign(vm.draft, { customer_code: 'S062', sku: 'FF800-2205', quantity: 100, opening_price: 1700000, floor_price: 1500000, brief: 'sàn 1tr5' })
    mocks.post.mockRejectedValueOnce({ response: { data: { field: 'brief', message: 'ghi chú cho bot đang có giá sàn' } } })
    await vm.save()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/t1/sales-missions', expect.objectContaining({
      customer_code: 'S062', sku: 'FF800-2205', quantity: 100, opening_price: 1700000, floor_price: 1500000, whole_lot: true, close_mode: 'customer_confirm',
    }))
    expect(vm.errors).toEqual({ brief: 'ghi chú cho bot đang có giá sàn' })
    mocks.post.mockResolvedValueOnce({ data: { mission } })
    vm.draft.brief = ''
    await vm.save()
    expect(vm.errors).toEqual({})
  })

  it('takes the list price from the ERP and warns against purchase price, stock and the last price', async () => {
    mocks.get.mockImplementation(routeGet({ agents_enabled: true, agents: [{ key: 'sale', name: 'Sale', is_active: true }], alert_groups: [] }))
    // The product facts sit in the shared lot fields' SKU slot.
    const wrapper = shallowMount(SalesMissionsPanel, {
      props: { tenantId: 't1', canEdit: true },
      global: { ...stubs.global, stubs: { SalesLotFields: { template: '<div><slot name="sku-facts" /></div>' } } },
    })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.openEditor(null)
    Object.assign(vm.draft, { customer_code: 'S062', sku: 'FF800-2205', list_price: 999 })
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/t1/sales-missions/product', { params: { sku: 'FF800-2205', customer: 'S062' } })
    expect(vm.draft.list_price).toBe(2050000)
    expect(wrapper.find('[data-testid="sm-facts-stock"]').text()).toContain('42')
    expect(wrapper.find('[data-testid="sm-facts-purchase"]').text()).toContain('1.450.000')
    expect(wrapper.find('[data-testid="sm-facts-customer-last"]').text()).toContain('1.750.000')

    Object.assign(vm.draft, { quantity: 50, opening_price: 2100000, floor_price: 1400000 })
    await flushPromises()
    expect(vm.priceWarnings.map((w: any) => w.key)).toEqual(['floor-purchase', 'opening-list', 'stock', 'customer-last'])
    Object.assign(vm.draft, { quantity: 40, opening_price: 1700000, floor_price: 1500000 })
    await flushPromises()
    expect(vm.priceWarnings).toEqual([])

    // "Giá khác" keeps the typed price; unticking goes back to the ERP price.
    vm.draft.list_price_custom = true
    vm.draft.list_price = 2100000
    mocks.post.mockResolvedValueOnce({ data: { mission } })
    await vm.save()
    expect(mocks.post).toHaveBeenLastCalledWith('/tenants/t1/sales-missions', expect.objectContaining({ list_price: 2100000, list_price_custom: true }))
  })
})

describe('SalesMissionsPanel start time, chat scope and opening', () => {
  beforeEach(() => {
    mocks.get.mockReset()
    mocks.post.mockReset()
    mocks.put.mockReset()
  })

  it('saves when the mission starts, where the bot sells and whether it writes first', async () => {
    mocks.get.mockImplementation(routeGet({ agents_enabled: true, agents: [{ key: 'sale', name: 'Sale', is_active: true }], alert_groups: [] }))
    const wrapper = shallowMount(SalesMissionsPanel, { props: { tenantId: 't1', canEdit: true }, ...stubs })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.openEditor(null)
    expect(vm.draft).toMatchObject({ open_first: true, chat_scope: 'all', start_local: '', opening_contact: '' })
    Object.assign(vm.draft, { customer_code: 'S084', sku: 'FF800-2205', opening_price: 1700000, floor_price: 1500000,
      start_local: '2026-12-08T10:00', chat_scope: 'private', opening_contact: 'personal:l1' })
    await flushPromises()
    // The opening part asks for the chats in the mission's scope.
    const fields = wrapper.findComponent({ name: 'SalesOpeningFields' })
    expect(fields.props()).toMatchObject({ customer: 'S084', scope: 'private' })
    mocks.post.mockResolvedValueOnce({ data: { mission } })
    await vm.save()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/t1/sales-missions', expect.objectContaining({
      start_at: new Date('2026-12-08T10:00').toISOString(), chat_scope: 'private', open_first: true, opening_contact: 'personal:l1',
    }))
    // Off: no chat is kept.
    vm.openEditor(null)
    Object.assign(vm.draft, { customer_code: 'S084', open_first: false, opening_contact: 'personal:l1' })
    mocks.post.mockResolvedValueOnce({ data: { mission } })
    await vm.save()
    expect(mocks.post).toHaveBeenLastCalledWith('/tenants/t1/sales-missions', expect.objectContaining({ open_first: false, opening_contact: '', start_at: null }))
  })

  it('shows a mission waiting for its start time, starts it now, and shows the question about the opening', async () => {
    const scheduled = { ...mission, status: 'scheduled', start_at: '2026-12-08T03:00:00Z', chat_scope: 'group', open_first: true, opening_status: 'no_contact',
      opening_error: 'Zalo OA BBI · chat riêng không nhắn được' }
    const question = { id: 'q1', code: 'NV4K7Q', kind: 'opening', status: 'pending', question: 'Zalo OA BBI · chat riêng không nhắn được', price: 0, answer: '',
      sent_via: 'group', asked_at: '2026-12-07T05:00:00Z', options: [{ id: '1', key: 'group:g1', label: 'Nhắn ở Zalo OA BBI · nhóm S084' }, { id: '2', key: 'wait', label: 'Chờ khách nhắn' }] }
    mocks.get.mockImplementation(async (url: string) => {
      if (url === '/tenants/t1/sales-missions') return { data: { missions: [scheduled] } }
      if (url === '/tenants/t1/sales-missions/options') return { data: { agents_enabled: true, agents: [], alert_groups: [] } }
      if (url === '/tenants/t1/sales-missions/m1') return { data: { mission: scheduled, events: [], questions: [question] } }
      return { data: {} }
    })
    const wrapper = shallowMount(SalesMissionsPanel, { props: { tenantId: 't1', canEdit: true }, ...stubs })
    await flushPromises()
    expect(wrapper.text()).toContain('sm_starts_at')
    const vm = wrapper.vm as any
    await vm.openDetail('m1')
    await flushPromises()
    expect(wrapper.find('[data-testid="sm-detail-when"]').text()).toContain('sm_scope_group')
    const panel = wrapper.findComponent({ name: 'SalesOpeningPanel' })
    expect(panel.props('question')).toMatchObject({ code: 'NV4K7Q' })
    expect(wrapper.find('[data-testid="sm-questions"]').text()).toContain('Nhắn ở Zalo OA BBI · nhóm S084')
    mocks.post.mockResolvedValueOnce({ data: { mission: { ...scheduled, status: 'active' } } })
    await wrapper.find('[data-testid="sm-start-now"]').trigger('click')
    expect(mocks.post).toHaveBeenCalledWith('/tenants/t1/sales-missions/m1/status', { status: 'active' })
  })
})

describe('SalesMissionsPanel line lots', () => {
  beforeEach(() => {
    mocks.get.mockReset()
    mocks.post.mockReset()
  })

  it('saves a whole-line lot with the quantities the check showed and warns on the purchase price', async () => {
    mocks.get.mockImplementation(routeGet({ agents_enabled: true, agents: [{ key: 'sale', name: 'Sale', is_active: true }], alert_groups: [] }))
    const wrapper = shallowMount(SalesMissionsPanel, { props: { tenantId: 't1', canEdit: true }, ...stubs })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.openEditor(null)
    Object.assign(vm.draft, { customer_code: 'S062', lot_mode: 'line', line_code: 'SP818', lot_colors: ['Đen nhám'], opening_price: 1800000, floor_price: 1500000 })
    await flushPromises()
    vm.lotCheck = {
      lot_mode: 'line', unit: 'Cái', list_price: 2000000, list_price_max: 2100000, purchase_price: 1550000, quantity: 19, usable: 19, stock_known: true,
      variants: [{ sku: 'FF818-DN-M', quantity: 10 }, { sku: 'FF818-DN-L', quantity: 9 }], issues: [], warehouses: [],
    }
    await flushPromises()
    expect(vm.draft.list_price).toBe(2000000)
    expect(vm.priceWarnings.map((w: any) => w.key)).toEqual(['floor-purchase'])
    mocks.post.mockResolvedValueOnce({ data: { mission } })
    vm.draft.floor_price = 1600000
    await vm.save()
    expect(mocks.post).toHaveBeenLastCalledWith('/tenants/t1/sales-missions', expect.objectContaining({
      lot_mode: 'line', line_code: 'SP818', sku: '', lot_colors: ['Đen nhám'], lot_warehouses: [], quantity: 19,
      lot_items: [{ sku: 'FF818-DN-M', quantity: 10 }, { sku: 'FF818-DN-L', quantity: 9 }],
    }))
  })

  it('opens a saved line mission with its lot and shows its SKUs in the detail', async () => {
    const lineMission = {
      ...mission, id: 'm2', lot_mode: 'line', line_code: 'SP818', sku: 'SP818', product_name: 'LS2 FF818 Storm III', lot_colors: ['Trắng'], lot_sizes: null,
      lot_warehouses: ['KHO-TONG', 'Kho HN'], lot_items: [{ sku: 'FF818-TR-L', color: 'Trắng', size: 'L', quantity: 8 }], agreed_items: [{ sku: 'FF818-TR-L', quantity: 5 }],
    }
    mocks.get.mockImplementation(async (url: string) => {
      if (url === '/tenants/t1/sales-missions/m2') return { data: { mission: { ...lineMission, bot_brief: '' }, events: [] } }
      return routeGet({ agents_enabled: true, agents: [], alert_groups: [] })(url)
    })
    const wrapper = shallowMount(SalesMissionsPanel, { props: { tenantId: 't1', canEdit: true }, ...stubs })
    await flushPromises()
    const vm = wrapper.vm as any
    await vm.openDetail('m2')
    await flushPromises()
    expect(wrapper.find('[data-testid="sm-detail-items"]').text()).toContain('FF818-TR-L')
    expect(wrapper.find('[data-testid="sm-detail-warehouses"]').text()).toContain('Kho HN')
    vm.openEditor(lineMission)
    expect(vm.draft).toMatchObject({ lot_mode: 'line', line_code: 'SP818', sku: '', lot_colors: ['Trắng'], lot_sizes: [], lot_warehouses: ['KHO-TONG', 'Kho HN'],
      lot_items: [{ sku: 'FF818-TR-L', quantity: 8 }] })
  })
})

describe('sales mission strings', () => {
  const vi_ = viMessages as Record<string, string>
  const en_ = enMessages as Record<string, string>
  it('has every status and event in both languages', () => {
    const keys = ['scheduled', 'active', 'paused', 'awaiting_confirm', 'won', 'lost', 'needs_manager', 'cancelled', 'expired'].map(s => `sm_status_${s}`)
      .concat(['created', 'edited', 'status', 'offer', 'offer_refused', 'customer_bid', 'agreed', 'close_refused', 'declined', 'needs_manager',
        'order_draft', 'order_written', 'order_failed', 'confirm_expired', 'expired', 'started', 'opening'].map(e => `sm_event_${e}`))
      .concat(['none', 'sending', 'sent', 'failed', 'no_contact', 'waiting', 'skipped'].map(s => `sm_open_status_${s}`))
      .concat(['all', 'private', 'group'].map(s => `sm_scope_${s}`))
    expect(keys.filter(k => !vi_[k] || !en_[k])).toEqual([])
    expect(Object.keys(vi_).filter(k => k.startsWith('sm_') && !en_[k])).toEqual([])
  })
})
