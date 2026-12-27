// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { reactive } from 'vue'
import SalesTest from '../components/test-chat/SalesTest.vue'
import { useTestChatStore } from '../stores/testChat'
import viMessages from '../i18n/ai-agents-vi'
import enMessages from '../i18n/ai-agents-en'

const mocks = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn(), delete: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) => params ? `${key}:${JSON.stringify(params)}` : key,
    te: (key: string) => key in viMessages,
  }),
}))

const mission = {
  id: 'sb1', title: 'Bán 100 FF800', customer_code: 'S062', customer_name: 'Minh Anh', sku: 'FF800-2205', product_name: 'LS2 FF800',
  unit: 'Cái', quantity: 100, whole_lot: true, list_price: 2030000, opening_price: 1700000, floor_price: 1500000, max_step: 70000,
  brief: '', agent_key: 'sale', close_mode: 'customer_confirm', alert_group_id: '', status: 'active', deadline: null, current_offer: 1700000,
  customer_bid: 0, offers: 0, agreed_price: 0, agreed_quantity: 0, order_code: '', outcome: '', manager_price: 0, bot_brief: 'Giá chào: 1.700.000 đ',
}
const created = { id: 'e1', kind: 'created', price: 1700000, quantity: 100, text: '', created_at: '2026-12-05T10:00:00Z' }
const later = new Date(Date.now() + 3600_000).toISOString()

const stubs = { global: { stubs: { SalesSetup: false, SalesMissionState: false }, mocks: { $t: (key: string, p?: unknown) => p ? `${key}:${JSON.stringify(p)}` : key }, renderStubDefaultSlot: true } }

function openTest() {
  const wrapper = shallowMount(SalesTest, { props: { tenantId: 't1', skin: 'zalo', roomy: true }, ...stubs })
  return { wrapper, vm: reactive((wrapper.vm as any).test) as any }
}

describe('trying a Sales agent', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    useTestChatStore().visible = true
    // Reduced motion: every message comes at once.
    vi.stubGlobal('matchMedia', () => ({ matches: true }))
    for (const m of Object.values(mocks)) m.mockReset()
    mocks.get.mockResolvedValue({ data: { agents: [{ key: 'sale', name: 'Sale tập sự', is_active: false }] } })
  })

  it('runs the whole loop: customer chat, the bot asking the person in charge, the answer and the follow-up', async () => {
    const { wrapper, vm } = openTest()
    await flushPromises()
    expect(vm.draft.agent_key).toBe('sale')
    Object.assign(vm.draft, { customer_code: 'S062', sku: 'FF800-2205', opening_price: 1700000, floor_price: 1500000, open_first: false })
    mocks.post.mockResolvedValueOnce({ data: { session_id: 's1', state: { mission, events: [created], questions: [] } } })
    await vm.start()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/t1/sales-console/sessions', expect.objectContaining({ agent_key: 'sale', customer_code: 'S062' }))

    // The customer asks for 1tr45; the bot asks the person in charge.
    const asked = { id: 'e2', kind: 'asked_manager', price: 1450000, quantity: 0, text: 'Khách trả 1tr45 cả lô, bán không?', created_at: '' }
    const report = { id: 'e3', kind: 'report_preview', price: 0, quantity: 0, text: 'Bot chào giá 1.650.000 đ', created_at: '' }
    mocks.post.mockResolvedValueOnce({ data: {
      reply: 'Dạ em xin ý kiến quản lý chút ạ', session_id: 's1', usage: { cost_usd: 0.001, model: 'm' },
      state: { mission, events: [created, asked, report], questions: [{ id: 'q1', code: 'NV4K7Q', status: 'pending', question: asked.text, price: 1450000, expires_at: later }] },
    } })
    vm.input = '1tr45 cả lô được không em'
    await vm.send()
    expect(mocks.post).toHaveBeenLastCalledWith('/tenants/t1/sales-console/sessions/sb1/message', expect.objectContaining({ message: '1tr45 cả lô được không em', history: [] }))
    expect(vm.messages.map((m: any) => m.from)).toEqual(['me', 'bot'])
    expect(vm.managerLog.map((m: any) => m.kind)).toEqual(['question', 'report'])
    expect(vm.pendingQuestion.code).toBe('NV4K7Q')
    expect(wrapper.find('[data-testid="sc-manager"]').exists()).toBe(true)

    // The tester answers as the person in charge; the bot follows up.
    const follow = { id: 'e4', kind: 'follow_up', price: 0, quantity: 0, text: 'Dạ quản lý đồng ý 1tr45 cho cả lô ạ', created_at: '' }
    mocks.post.mockResolvedValueOnce({ data: {
      answer: { ack: 'Đã nhận chỉ thị NV4K7Q', follow_up: follow.text },
      state: { mission: { ...mission, manager_price: 1450000 }, events: [created, asked, report, follow], questions: [{ id: 'q1', code: 'NV4K7Q', status: 'answered', question: asked.text, price: 1450000, expires_at: later }] },
    } })
    vm.answerText = 'ok bán 1tr45 nếu lấy cả lô'
    await vm.answer()
    expect(mocks.post).toHaveBeenLastCalledWith('/tenants/t1/sales-console/sessions/sb1/answer', { text: 'ok bán 1tr45 nếu lấy cả lô' })
    expect(vm.managerLog.map((m: any) => m.kind)).toEqual(['question', 'report', 'mine', 'ack'])
    expect(vm.messages.at(-1).text).toBe(follow.text)
    expect(vm.pendingQuestion).toBeNull()

    // The next turn sends the chat so far, follow-up included.
    mocks.post.mockResolvedValueOnce({ data: { reply: 'ok', state: { mission, events: [], questions: [] } } })
    vm.input = 'chốt'
    await vm.send()
    const sent = mocks.post.mock.calls.at(-1)![1]
    expect(sent.history.map((h: any) => h.role)).toEqual(['customer', 'bot', 'bot'])

    mocks.delete.mockResolvedValueOnce({ data: { ok: true } })
    await vm.end()
    expect(mocks.delete).toHaveBeenCalledWith('/tenants/t1/sales-console/sessions/sb1')
    expect(vm.state).toBeNull()
  })

  it('plays the customer inside a CRM group holding the code and shows the permissions and pre-loaded data', async () => {
    const group = { source: 'group', group_id: 'g1', name: 'Nhóm Shop Minh Anh', codes: ['S084'], groups: ['Nhóm Shop Minh Anh'], resources: ['orders', 'products'], erp_token: true }
    mocks.get.mockImplementation(async (url: string) => url.endsWith('/sales-console/roles')
      ? { data: { direct: { source: 'none', erp_token: true }, groups: [group] } }
      : { data: { agents: [{ key: 'sale', name: 'Sale', is_active: true }] } })
    const { wrapper, vm } = openTest()
    await flushPromises()
    vm.draft.customer_code = 'S084'
    vm.draft.open_first = false
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/t1/sales-console/roles', { params: { customer_code: 'S084' } })
    // No verified 1:1 customer: the group is picked, with what it can read.
    expect(vm.playGroupId).toBe('g1')
    expect(wrapper.find('[data-testid="sc-role-grant"]').text()).toContain('sc_grant_line')

    mocks.post.mockResolvedValueOnce({ data: { session_id: 's1', state: { mission: { ...mission, customer_code: 'S084' }, events: [created], questions: [] } } })
    await vm.start()
    // The opening is written with the group's profile too.
    mocks.post.mockResolvedValueOnce({ data: { reply: 'Dạ chào anh, đợt này anh sắp nhập lại FF800 rồi ạ', state: { mission, events: [], questions: [] }, preloaded: ['recommend_products'] } })
    await vm.openFirst()
    expect(mocks.post).toHaveBeenLastCalledWith('/tenants/t1/sales-console/sessions/sb1/opening', { group_id: 'g1' })
    expect(vm.preloaded).toEqual(['recommend_products'])
    mocks.post.mockResolvedValueOnce({ data: {
      reply: 'Dạ anh hay lấy FF800 ạ', state: { mission, events: [], questions: [] }, grant: group, preloaded: ['customer_purchase_history'],
    } })
    vm.input = 'giá sao em'
    await vm.send()
    expect(mocks.post).toHaveBeenLastCalledWith('/tenants/t1/sales-console/sessions/sb1/message', expect.objectContaining({ group_id: 'g1' }))
    expect(vm.preloaded).toEqual(['customer_purchase_history'])
    await wrapper.get('[data-testid="sc-details"]').trigger('click')
    expect(wrapper.find('[data-testid="sc-preloaded"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="sc-live-grant"]').text()).toContain('sc_grant_line')
  })

  it('shows the confirmation and the customer confirming', async () => {
    const { vm } = openTest()
    await flushPromises()
    vm.draft.open_first = false
    mocks.post.mockResolvedValueOnce({ data: { session_id: 's1', state: { mission, events: [created], questions: [] } } })
    await vm.start()
    const confirm = { id: 'e5', kind: 'confirm_preview', price: 1450000, quantity: 100, text: '📝 XÁC NHẬN ĐƠN HÀNG', created_at: '' }
    mocks.post.mockResolvedValueOnce({ data: { reply: 'Em gửi xác nhận đơn ạ', state: { mission: { ...mission, status: 'awaiting_confirm' }, events: [created, confirm], questions: [] } } })
    vm.input = 'ok chốt'
    await vm.send()
    expect(vm.messages.some((m: any) => m.text === confirm.text)).toBe(true)
    mocks.post.mockResolvedValueOnce({ data: { confirmed: true, state: { mission: { ...mission, status: 'won' }, events: [created, confirm], questions: [] } } })
    vm.input = 'XÁC NHẬN'
    await vm.send()
    expect(vm.messages.at(-1)).toMatchObject({ from: 'system', text: 'sc_confirmed' })
    expect(vm.state.mission.status).toBe('won')
  })

  it('tries a whole product line: colours, warehouses and the SKUs the check showed', async () => {
    const { wrapper, vm } = openTest()
    await flushPromises()
    Object.assign(vm.draft, { customer_code: 'S084', lot_mode: 'line', line_code: 'SP818', lot_colors: ['Đen nhám'], lot_warehouses: ['KHO-TONG', 'Kho HN'],
      whole_lot: false, opening_price: 1800000, floor_price: 1600000, open_first: false })
    await flushPromises()
    vm.lotCheck = { quantity: 32, variants: [{ sku: 'SP818-DN-M', quantity: 14 }, { sku: 'SP818-DN-L', quantity: 18 }] }

    // The server refuses a lot over the usable stock; the card shows why.
    mocks.post.mockRejectedValueOnce({ response: { data: { field: 'lot', message: 'Lô vượt tồn khả dụng' } } })
    await vm.start()
    // The shared lot fields show it under the lot check.
    const fields = wrapper.findComponent({ name: 'SalesLotFields' })
    expect(fields.props('errors')).toEqual({ lot: 'Lô vượt tồn khả dụng' })
    expect(fields.props('idPrefix')).toBe('sc')

    const lineMission = { ...mission, sku: 'SP818', quantity: 32, product_name: 'LS2 FF818 Storm III', lot_mode: 'line', line_code: 'SP818', lot_warehouses: ['KHO-TONG', 'Kho HN'],
      lot_items: [{ sku: 'SP818-DN-M', color: 'Đen nhám', size: 'M', quantity: 14 }, { sku: 'SP818-DN-L', color: 'Đen nhám', size: 'L', quantity: 18 }],
      agreed_items: [{ sku: 'SP818-DN-L', quantity: 18 }], agreed_price: 1750000, agreed_quantity: 18 }
    mocks.post.mockResolvedValueOnce({ data: { session_id: 's1', state: { mission: lineMission, events: [created], questions: [] } } })
    await vm.start()
    expect(mocks.post).toHaveBeenLastCalledWith('/tenants/t1/sales-console/sessions', expect.objectContaining({
      lot_mode: 'line', sku: '', line_code: 'SP818', lot_colors: ['Đen nhám'], lot_warehouses: ['KHO-TONG', 'Kho HN'], whole_lot: false, quantity: 32,
      lot_items: [{ sku: 'SP818-DN-M', quantity: 14 }, { sku: 'SP818-DN-L', quantity: 18 }],
    }))
    await flushPromises()
    await wrapper.get('[data-testid="sc-details"]').trigger('click')
    expect(wrapper.find('[data-testid="sc-state-warehouses"]').text()).toBe('KHO-TONG, Kho HN')
    const rows = wrapper.findAll('[data-testid="sc-state-items"] tbody tr').map(r => r.text())
    expect(rows).toHaveLength(2)
    expect(rows[1]).toContain('SP818-DN-L')
    expect(rows[1]).toContain('Đen nhám / L')
    expect(rows[0]).toContain('—')
  })

  it('greets the customer first, as a real mission does, and the bot sees its greeting in the chat', async () => {
    const { vm } = openTest()
    await flushPromises()
    expect(vm.draft.open_first).toBe(true)
    Object.assign(vm.draft, { customer_code: 'S062', sku: 'FF800-2205', opening_price: 1700000, floor_price: 1500000 })
    const greeting = 'Dạ chào anh Minh Anh, bên em có lô 100 mũ LS2 FF800 giá 1.700.000 đ ạ'
    const opened = { ...mission, opening_status: 'sent', opening_text: greeting }
    mocks.post
      .mockResolvedValueOnce({ data: { session_id: 's1', state: { mission, events: [created], questions: [] } } })
      .mockResolvedValueOnce({ data: { reply: greeting, state: { mission: opened, events: [created], questions: [] } } })
    await vm.start()
    await flushPromises()
    expect(mocks.post).toHaveBeenNthCalledWith(2, '/tenants/t1/sales-console/sessions/sb1/opening', { group_id: undefined })
    expect(vm.messages).toMatchObject([{ from: 'bot', label: 'sc_open_label', text: greeting }])

    // The customer's reply goes with the greeting as chat history.
    mocks.post.mockResolvedValueOnce({ data: { reply: 'Dạ', state: { mission: opened, events: [created], questions: [] } } })
    vm.input = 'giá còn bớt không em'
    await vm.send()
    expect(mocks.post).toHaveBeenLastCalledWith('/tenants/t1/sales-console/sessions/sb1/message', expect.objectContaining({
      history: [{ role: 'bot', text: greeting }],
    }))
  })

  it('says so when the bot could not open, and the tester can retry', async () => {
    const { vm } = openTest()
    await flushPromises()
    mocks.post
      .mockResolvedValueOnce({ data: { session_id: 's1', state: { mission, events: [created], questions: [] } } })
      .mockRejectedValueOnce({ response: { data: {} } })
    await vm.start()
    await flushPromises()
    expect(vm.chatError).toBe('sc_open_failed')
    expect(vm.messages).toEqual([])
  })

  it('sends a one-SKU lot without the line fields', async () => {
    const { wrapper, vm } = openTest()
    await flushPromises()
    Object.assign(vm.draft, { customer_code: 'S062', lot_mode: 'line', line_code: 'SP818', lot_colors: ['Trắng'] })
    await flushPromises()
    Object.assign(vm.draft, { lot_mode: 'sku', sku: 'FF800-2205', quantity: '40', opening_price: 1700000, floor_price: 1500000, open_first: false })
    mocks.post.mockResolvedValueOnce({ data: { session_id: 's1', state: { mission, events: [created], questions: [] } } })
    await vm.start()
    expect(mocks.post).toHaveBeenLastCalledWith('/tenants/t1/sales-console/sessions', expect.objectContaining({
      lot_mode: 'sku', sku: 'FF800-2205', quantity: 40, line_code: '', lot_colors: [], lot_items: null,
    }))
    await wrapper.get('[data-testid="sc-details"]').trigger('click')
    expect(wrapper.find('[data-testid="sc-state"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="sc-state-items"]').exists()).toBe(false)
  })
})

describe('sales console strings', () => {
  it('has every console string in both languages', () => {
    const vi_ = viMessages as Record<string, string>
    const en_ = enMessages as Record<string, string>
    expect(Object.keys(vi_).filter(k => (k.startsWith('sc_') || k.startsWith('ag_sales_') || k.startsWith('ag_kind_')) && !en_[k])).toEqual([])
    for (const e of ['asked_manager', 'manager_answer', 'follow_up', 'report_preview', 'confirm_preview']) {
      expect(vi_[`sm_event_${e}`] && en_[`sm_event_${e}`]).toBeTruthy()
    }
  })
})
