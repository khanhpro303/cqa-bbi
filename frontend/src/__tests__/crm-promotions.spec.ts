// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import { createI18n } from 'vue-i18n'
import CRMPromotions from '../components/crm/CRMPromotions.vue'
import en from '../i18n/en'
import viMessages from '../i18n/vi'

const { get, post, put } = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn() }))
vi.mock('../api', () => ({ default: { get, post, put } }))

const input = (type: 'text' | 'checkbox') => defineComponent({
  props: ['modelValue', 'label', 'disabled'],
  emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('input', {
    type,
    'aria-label': props.label,
    disabled: props.disabled,
    ...(type === 'checkbox' ? { checked: props.modelValue } : { value: props.modelValue }),
    onInput: (event: Event) => {
      const target = event.target as HTMLInputElement
      emit('update:modelValue', type === 'checkbox' ? target.checked : target.value)
    },
  }),
})

const stubs = {
  VAlert: true, VCard: true, VCardActions: true, VCardTitle: true, VCardText: true, VChip: true,
  VDivider: true, VIcon: true, VSheet: true, VSkeletonLoader: true, VSpacer: true,
  VBtn: defineComponent({
    props: ['value', 'disabled', 'loading', 'icon'],
    emits: ['click'],
    setup: (props, { attrs, emit, slots }) => () => h('button', {
      ...attrs,
      value: props.value,
      disabled: props.disabled,
      onClick: (event: MouseEvent) => emit('click', event),
    }, slots.default?.()),
  }),
  VBtnToggle: defineComponent({
    props: ['modelValue'],
    emits: ['update:modelValue'],
    setup: (_, { emit, slots }) => () => h('div', {
      role: 'group',
      onClick: (event: Event) => {
        const btn = (event.target as HTMLElement).closest('button')
        const value = btn?.getAttribute('value')
        if (value) emit('update:modelValue', value)
      },
    }, slots.default?.()),
  }),
  VForm: defineComponent({ setup: (_, { slots }) => () => h('form', slots.default?.()) }),
  VTooltip: defineComponent({
    setup: (_, { slots }) => () => [slots.activator?.({ props: {} }), h('div', { role: 'tooltip' }, slots.default?.())],
  }),
  VDialog: defineComponent({
    props: { modelValue: Boolean },
    setup: (props, { slots }) => () => props.modelValue ? h('div', { role: 'dialog' }, slots.default?.()) : null,
  }),
  VTextField: input('text'),
  VCombobox: input('text'),
  VCheckbox: input('checkbox'),
  VSwitch: input('checkbox'),
}

const endpoint = '/tenants/tenant-a/crm/promotions'
const catalog = {
  state: 'current',
  last_success_at: '2026-12-02T01:00:00Z',
  job: { id: 'job-a', is_active: true },
  programs: [{
    program_code: 'B2B-5',
    program_name: 'Mua mũ kèm kính',
    starts_at: '2026-12-02T00:00:00Z',
    ends_at: '2026-12-31T00:00:00Z',
    audience: { all_customers: false, customer_codes: ['S001', 'S002'] },
    conditions: [{ buy_quantity: 5, buy_skus: ['A-01', 'A-02'], buy_quantity_pooled: true, gift_quantity: 1, gift_skus: ['B-01'] }],
  }],
}
const pending = {
  ...catalog.programs[0],
  program_code: 'NEW-5',
  program_name: 'CTKM mới từ CDP',
  audience: undefined,
}

let wrapper: VueWrapper
const button = (label: string) => wrapper.findAll('button').find(item => item.text() === label)

beforeEach(() => vi.resetAllMocks())
afterEach(() => wrapper?.unmount())

async function render(canManage: boolean, canViewJobs = true, initialSource: 'mini_app' | 'web_dealer' = 'mini_app') {
  wrapper = mount(CRMPromotions, {
    props: { tenantId: 'tenant-a', customerCodes: ['S001', 'S002'], canManage, canViewJobs, initialSource },
    global: {
      plugins: [createI18n({ legacy: false, locale: 'vi', messages: { vi: viMessages, en } })],
      renderStubDefaultSlot: true,
      stubs,
    },
  })
  await flushPromises()
}

it('shows Web Dealer as a distinct source with readonly audiences and complete rule details', async () => {
  get.mockResolvedValue({ data: {
    ...catalog,
    state: 'not_ready',
    programs: [{
      ...catalog.programs[0],
      source: 'web_dealer',
      starts_at: undefined,
      ends_at: undefined,
      audience_unmapped: true,
      audience: { all_customers: false, customer_codes: [] },
      conditions: [{
        kind: 'combo_buy_discount',
        buy_slots: [['A-01', 'A-02'], ['B-01']],
        discount_percent_by_sku: { 'C-01': 25 },
        gift_stock_state: 'unknown',
      }],
    }],
    pending_programs: [],
    incomplete_count: 1,
  } })
  await render(true, true, 'web_dealer')

  expect(get).toHaveBeenCalledWith(endpoint, expect.objectContaining({ params: expect.objectContaining({ source: 'web_dealer' }) }))
  expect(wrapper.text()).toContain('Nguồn Web Dealer')
  expect(wrapper.text()).toContain('Nguồn chưa sẵn sàng')
  expect(wrapper.text()).toContain('Web Dealer · lần đồng bộ gần nhất')
  expect(wrapper.text()).toContain('không giới hạn đầu')
  expect(wrapper.text()).toContain('Không có đại lý đủ điều kiện')
  expect(wrapper.text()).toContain('Chưa ánh xạ được mã khách hàng từ Web Dealer')
  expect(wrapper.text()).toContain('1 chương trình có thể lệ thiếu hoặc không hợp lệ')
  expect(wrapper.text()).toContain('Mua đủ bộ theo nhóm')
  expect(wrapper.get('[aria-label="Sản phẩm mua nhóm 1"]').findAll('.promo-product-sku').map(item => item.text())).toEqual(['A-01', 'A-02'])
  expect(wrapper.get('[aria-label="Sản phẩm mua nhóm 2"]').get('.promo-product-sku').text()).toBe('B-01')
  expect(wrapper.get('[aria-label="Sản phẩm giảm giá"]').get('.promo-product-discount').text()).toBe('−25%')
  expect(wrapper.text()).toContain('Chưa xác minh tồn quà')
  expect(wrapper.text()).not.toContain('0001')
  expect(wrapper.text()).not.toContain('Chờ duyệt đại lý')
  expect(wrapper.find('button[aria-label="Sửa phạm vi B2B-5"]').exists()).toBe(false)
})

it('configures the Web Dealer scheduler without exposing approval controls', async () => {
  get.mockResolvedValueOnce({ data: { ...catalog, programs: [], pending_programs: [] } })
    .mockResolvedValueOnce({ data: { configured: true, approvals: [], job: { id: 'wp-job', is_active: false } } })
    .mockResolvedValue({ data: { ...catalog, programs: [], pending_programs: [] } })
  put.mockResolvedValue({ data: {} })
  await render(true, true, 'web_dealer')

  await button('Cấu hình')!.trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain('Cấu hình nguồn Web Dealer')
  expect(wrapper.text()).not.toContain('Mã khách hàng áp dụng')
  await wrapper.get('input[aria-label="Tự động đồng bộ mỗi 10 phút"]').setValue(true)
  await button('Lưu cấu hình')!.trigger('click')
  await flushPromises()
  expect(put).toHaveBeenCalledWith(`${endpoint}/config`, { approvals: [], schedule_enabled: true }, { params: { source: 'web_dealer' } })
})

it('shows conditions and history to a CRM reader and scopes the catalog by customer code', async () => {
  get.mockResolvedValueOnce({ data: catalog }).mockResolvedValueOnce({ data: catalog })
  await render(false)

  expect(wrapper.text()).toContain('Mua 5 món trong nhóm')
  expect(wrapper.get('[aria-label="Sản phẩm mua"]').findAll('.promo-product')).toHaveLength(2)
  expect(wrapper.text()).toContain('Tặng 1 món')
  expect(wrapper.get('[aria-label="Quà tặng"]').get('.promo-product-sku').text()).toBe('B-01')
  expect(wrapper.text()).toContain('08:00')
  expect(wrapper.text()).toContain('Đại lý S001, S002')
  expect(button('Lịch sử đồng bộ')).toBeDefined()
  expect(button('Cấu hình')).toBeUndefined()
  expect(button('Đồng bộ ngay')).toBeUndefined()

  await wrapper.get('input[aria-label="Tên chương trình, sản phẩm hoặc SKU"]').setValue(' A-01 ')
  await wrapper.get('input[aria-label="Mã khách hàng"]').setValue(' S001 ')
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  expect(get).toHaveBeenCalledTimes(2)
  expect(get).toHaveBeenLastCalledWith(endpoint, expect.objectContaining({ params: { search: 'A-01', customer_code: 'S001' } }))
  expect(wrapper.text()).toContain('Mua mũ kèm kính')
  expect(wrapper.text()).not.toContain('S002')
})

it('distinguishes a stale snapshot from a successfully synced empty catalog', async () => {
  get.mockResolvedValueOnce({ data: { ...catalog, state: 'stale' } })
    .mockResolvedValueOnce({ data: { ...catalog, programs: [] } })
  await render(false, false)

  expect(wrapper.text()).toContain('Cần xác nhận với nhân viên trước khi áp dụng')
  expect(wrapper.text()).toContain('Mua mũ kèm kính')
  expect(wrapper.find('ul[aria-label="Đã duyệt · lần đồng bộ gần nhất"]').exists()).toBe(true)
  expect(button('Lịch sử đồng bộ')).toBeUndefined()

  await wrapper.get('button[aria-label="Tải lại khuyến mãi B2B"]').trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain('Chưa có chương trình phù hợp')
  expect(wrapper.text()).not.toContain('Dữ liệu cũ')
})

it('uses product names and flags gift allocation that needs staff confirmation', async () => {
  get.mockResolvedValue({ data: { ...catalog, programs: [{
    ...catalog.programs[0],
    sku_names: { 'B-01': 'Kính đen', 'B-02': 'Kính xám' },
    conditions: [{ buy_quantity: 5, buy_skus: ['A-01', 'A-02'], gift_quantity: 1, gift_skus: ['B-01', 'B-02'], requires_confirmation: true }],
  }] } })
  await render(false)

  const gifts = wrapper.get('[aria-label="Quà tặng"]')
  expect(gifts.find('button[aria-label="Kính đen, SKU B-01, giá lẻ chưa có"]').exists()).toBe(true)
  expect(gifts.find('button[aria-label="Kính xám, SKU B-02, giá lẻ chưa có"]').exists()).toBe(true)
  expect(wrapper.text()).toContain('Quà tặng · Số lượng theo thể lệ 1')
  expect(wrapper.text()).toContain('Ngưỡng mua 5 món · SKU theo thể lệ')
  expect(wrapper.text()).toContain('Cần xác nhận')
  expect(wrapper.text()).not.toContain('Tặng 1 món')
})

it('uses exact cached products for thumbnails and retail prices and shows a placeholder if the photo fails', async () => {
  get.mockResolvedValue({ data: {
    ...catalog,
    products: {
      'A-01': { name: 'Mũ bảo hiểm', image_url: 'https://example.test/a.jpg', retail_price: 1200000 },
      'B-01': { name: 'Kính quà tặng', image_url: 'https://example.test/b.jpg' },
    },
    programs: [...catalog.programs, {
      ...catalog.programs[0],
      program_code: 'DISCOUNT',
      promotion_type: 'buy_discount',
      conditions: [{ buy_quantity: 1, buy_skus: ['A-01'], discount_type: 'percent', discount_value: 10, discount_quantity: 1, discount_skus: ['A-02'] }],
    }],
  } })
  await render(false, true, 'web_dealer')

  expect(wrapper.get('.promo-card--gift').text()).toContain('Mua hàng tặng hàng')
  const discounted = wrapper.get('.promo-card--discount')
  expect(discounted.text()).toContain('Giảm 10% cho tối đa 1 món')
  expect(discounted.get('[aria-label="Sản phẩm giảm giá"]').get('.promo-product-sku').text()).toBe('A-02')
  const [cached, missing] = wrapper.get('.promo-card--gift [aria-label="Sản phẩm mua"]').findAll('.promo-product')
  expect(cached!.get('img').attributes('src')).toBe('https://example.test/a.jpg')
  const formattedPrice = new Intl.NumberFormat('vi-VN', { style: 'currency', currency: 'VND' }).format(1200000)
  expect(cached!.attributes('aria-label')).toBe(`Mũ bảo hiểm, SKU A-01, giá lẻ ${formattedPrice}`)
  expect(missing!.find('img').exists()).toBe(false)
  const gift = wrapper.get('[aria-label="Quà tặng"] .promo-product')
  await gift.get('img').trigger('error')
  expect(gift.find('img').exists()).toBe(false)
  expect(gift.attributes('aria-label')).toContain('Kính quà tặng, SKU B-01')
  expect(wrapper.get('[aria-label="Tổng quan khuyến mãi"]').findAll('.promo-kpi-item')).toHaveLength(2)
})

it('keeps the current list mounted through window focus and polling refreshes', async () => {
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
  const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
  try {
    let finishRefresh!: (result: { data: typeof catalog }) => void
    let failRefresh!: (error: Error) => void
    get.mockResolvedValueOnce({ data: catalog })
      .mockReturnValueOnce(new Promise(resolve => { finishRefresh = resolve }))
      .mockReturnValueOnce(new Promise((_, reject) => { failRefresh = reject }))
    await render(false)
    const original = wrapper.get('.promo-card').element

    window.dispatchEvent(new Event('focus'))
    await flushPromises()
    expect(get).toHaveBeenCalledTimes(2)
    expect(wrapper.get('.promo-card').element).toBe(original)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(get).toHaveBeenCalledTimes(2)

    const updated = { ...catalog, programs: [{ ...catalog.programs[0], program_name: 'Chương trình đã cập nhật' }] }
    finishRefresh({ data: updated })
    await flushPromises()
    expect(wrapper.get('.promo-card').element).toBe(original)
    expect(wrapper.get('.promo-card').text()).toContain('Chương trình đã cập nhật')

    await vi.advanceTimersByTimeAsync(60_000)
    expect(get).toHaveBeenCalledTimes(3)
    expect(wrapper.get('.promo-card').element).toBe(original)
    failRefresh(new Error('Temporary connection error'))
    await flushPromises()
    expect(wrapper.get('.promo-card').element).toBe(original)
    expect(wrapper.text()).not.toContain('Không thể tải danh sách khuyến mãi B2B')
  } finally {
    visibility.mockRestore()
    vi.useRealTimers()
  }
})

it('groups by parent in each rule and counts distinct program SKUs separately for buys, gifts and discounts', async () => {
  const helmet = { parent_code: 'HELMET', parent_web_name: 'Dòng mũ đồng bộ web' }
  get.mockResolvedValue({ data: {
    ...catalog,
    products: {
      'A-01': { ...helmet, name: 'Mũ đen' },
      'A-02': { ...helmet, image_url: 'https://example.test/a.jpg' },
      'A-03': helmet,
      'B-01': { parent_code: 'VISOR', parent_web_name: 'Dòng kính đồng bộ web' },
      'B-02': { parent_code: 'VISOR', parent_web_name: 'Dòng kính đồng bộ web' },
    },
    programs: [{
      ...catalog.programs[0],
      conditions: [
        { buy_slots: [['A-01', 'A-02', 'A-99'], ['A-03']], gift_quantity: 1, gift_skus: ['B-01'] },
        { buy_skus: ['A-01'], gift_quantity: 1, gift_skus: ['B-01', 'B-02'], discount_percent_by_sku: { 'A-01': 15 } },
      ],
    }],
  } })
  await render(false, true, 'web_dealer')
  await button('Theo mã cha')!.trigger('click')

  const slot = wrapper.get('[aria-label="Sản phẩm mua nhóm 1"]')
  const [parent, fallback] = slot.findAll('button.promo-parent-card')
  expect(parent!.get('.promo-parent-code').text()).toBe('Mã cha HELMET')
  expect(parent!.get('.promo-parent-name').text()).toBe('Dòng mũ đồng bộ web')
  expect(parent!.get('.promo-parent-count').text()).toContain('3 SKU trong CTKM')
  expect(parent!.get('img').attributes('src')).toBe('https://example.test/a.jpg')
  expect(fallback!.get('.promo-parent-code').text()).toBe('SKU A-99')
  expect(fallback!.get('.promo-parent-count').text()).toContain('1 SKU trong CTKM')
  expect(wrapper.get('[aria-label="Sản phẩm mua nhóm 2"] .promo-parent-count').text()).toContain('3 SKU trong CTKM')
  for (const gift of wrapper.findAll('[aria-label="Quà tặng"]')) {
    expect(gift.get('.promo-parent-name').text()).toBe('Dòng kính đồng bộ web')
    expect(gift.get('.promo-parent-count').text()).toContain('2 SKU trong CTKM')
  }

  await parent!.trigger('click')
  const variants = wrapper.get('[role="dialog"]')
  expect(variants.text()).toContain('2 SKU ở mục này')
  expect(variants.findAll('.promo-variant-copy code').map(item => item.text())).toEqual(['A-01', 'A-02'])
  expect(slot.find('.promo-variant-list').exists()).toBe(false)
  await variants.get('[aria-label="Đóng danh sách SKU"]').trigger('click')

  const discounted = wrapper.get('[aria-label="Sản phẩm giảm giá"] button')
  expect(discounted.get('.promo-parent-count').text()).toContain('1 SKU trong CTKM')
  await discounted.trigger('click')
  expect(wrapper.get('[role="dialog"] .promo-variant-discount').text()).toBe('−15%')
  await wrapper.get('[aria-label="Đóng danh sách SKU"]').trigger('click')

  await button('Theo SKU')!.trigger('click')
  expect(wrapper.get('[aria-label="Sản phẩm mua nhóm 1"]').findAll('.promo-product-sku').map(item => item.text())).toEqual(['A-01', 'A-02', 'A-99'])
  expect(get).toHaveBeenCalledTimes(1)
})

it('uses the synced discount type to distinguish 80 percent from 80 dong', async () => {
  const rule = { discount_value: 80, discount_quantity: 1, discount_skus: ['A-01'] }
  get.mockResolvedValue({ data: {
    ...catalog,
    programs: [{
      ...catalog.programs[0],
      program_code: 'KM2608',
      conditions: [
        { ...rule, condition_code: 'KM2608-01', discount_type: 'percent' },
        { ...rule, condition_code: 'FIXED-AMOUNT', discount_type: 'amount' },
      ],
    }],
  } })
  await render(false, true, 'web_dealer')

  const [percent, amount] = wrapper.findAll('.promo-condition-row')
  expect(percent!.text()).toContain('Giảm 80% cho tối đa 1 món')
  const dong = new Intl.NumberFormat('vi-VN', { style: 'currency', currency: 'VND' }).format(80)
  expect(amount!.text()).toContain(`Giảm ${dong} cho tối đa 1 món`)
})

it('paginates long parent groups and searches all variants without reloading the catalog', async () => {
  const skus = Array.from({ length: 61 }, (_, index) => 'A-' + String(index + 1).padStart(3, '0'))
  get.mockResolvedValue({ data: {
    ...catalog,
    programs: [{ ...catalog.programs[0], conditions: [{ buy_skus: skus }] }],
    products: Object.fromEntries(skus.map(sku => [sku, {
      parent_code: 'HELMET',
      parent_web_name: 'Dòng mũ đồng bộ web',
      name: sku === 'A-061' ? 'Mũ xanh ngọc' : 'Mũ đen',
    }])),
  } })
  await render(false)
  await button('Theo mã cha')!.trigger('click')

  const parent = wrapper.get('[aria-label="Sản phẩm mua"] button')
  await parent.trigger('click')
  const variants = wrapper.get('[role="dialog"]')
  expect(variants.findAll('.promo-variant-row')).toHaveLength(24)
  await variants.get('[aria-label="Trang SKU tiếp theo"]').trigger('click')
  expect(variants.get('.promo-variant-copy code').text()).toBe('A-025')

  const searchVariants = variants.get('input[aria-label="Tìm theo SKU hoặc tên sản phẩm"]')
  await searchVariants.setValue('XANH NGỌC')
  expect(variants.findAll('.promo-variant-row')).toHaveLength(1)
  expect(variants.get('.promo-variant-copy code').text()).toBe('A-061')
  await searchVariants.setValue('A-054')
  expect(variants.get('.promo-variant-copy code').text()).toBe('A-054')
  await searchVariants.setValue('SKU không tồn tại')
  expect(variants.get('[role="status"]').text()).toBe('Không tìm thấy SKU phù hợp.')

  await variants.get('[aria-label="Đóng danh sách SKU"]').trigger('click')
  expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
  await parent.trigger('click')
  expect(wrapper.get('.promo-variant-copy code').text()).toBe('A-001')
  expect(get).toHaveBeenCalledTimes(1)
})

it('preselects a discovered program and saves its explicit audience and gift rules', async () => {
  const approved = { program_code: 'B2B-5', all_customers: true, customer_codes: [], pool_buy_skus: false, repeat_gifts: false }
  get.mockResolvedValueOnce({ data: { ...catalog, pending_programs: [pending] } })
    .mockResolvedValueOnce({ data: { configured: true, approvals: [approved], approval_revision: 0, job: catalog.job } })
    .mockResolvedValue({ data: catalog })
  put.mockResolvedValue({ data: {} })
  await render(true)

  expect(wrapper.get('ul[aria-label="Chờ duyệt"]').text()).toContain('CTKM mới từ CDP')
  expect(wrapper.get('ul[aria-label="Chờ duyệt"]').text()).toContain('Tặng 1 món')
  expect(wrapper.get('ul[aria-label="Chờ duyệt"] [aria-label="Quà tặng"] .promo-product-sku').text()).toBe('B-01')
  await button('Duyệt cho đại lý')!.trigger('click')
  await flushPromises()
  const dialog = wrapper.get('[role="dialog"]')
  expect(dialog.text()).toContain('NEW-5')
  expect(dialog.text()).not.toContain('B2B-5')
  expect(dialog.find('input[aria-label="Mã chương trình CDP"]').exists()).toBe(false)
  await button('Lưu phê duyệt')!.trigger('click')
  expect(wrapper.text()).toContain('Chọn đối tượng áp dụng')
  expect(put).not.toHaveBeenCalled()

  await wrapper.get('input[aria-label="Mã khách hàng áp dụng"]').setValue('s001, S002, s001')
  await wrapper.get('input[aria-label="Cộng số lượng mua giữa các SKU đủ điều kiện"]').setValue(true)
  await wrapper.get('input[aria-label="Nhân số quà theo bội số lượng mua"]').setValue(true)
  await button('Lưu phê duyệt')!.trigger('click')
  await flushPromises()
  expect(put).toHaveBeenCalledWith(`${endpoint}/config`, {
    approvals: [approved, { program_code: 'NEW-5', all_customers: false, customer_codes: ['S001', 'S002'], pool_buy_skus: true, repeat_gifts: true }],
    approval_revision: 0,
  })
})

it('can request a first discovery before any program has been approved', async () => {
  get.mockResolvedValueOnce({ data: { ...catalog, state: 'pending', programs: [] } })
    .mockResolvedValueOnce({ data: { ...catalog, programs: [], pending_programs: [pending] } })
  post.mockResolvedValue({ data: { program_count: 1 } })
  await render(true)

  await button('Đồng bộ ngay')!.trigger('click')
  await flushPromises()
  expect(post).toHaveBeenCalledWith(`${endpoint}/sync`)
  expect(wrapper.text()).toContain('Đã đồng bộ 1 chương trình')
  expect(wrapper.get('ul[aria-label="Chờ duyệt"]').text()).toContain('CTKM mới từ CDP')
})

it('keeps pending programs out of the CRM reader view', async () => {
  get.mockResolvedValue({ data: { ...catalog, pending_programs: [pending] } })
  await render(false)

  expect(wrapper.get('ul[aria-label="Đã duyệt và đang áp dụng"]').text()).toContain('Mua mũ kèm kính')
  expect(wrapper.text()).not.toContain('CTKM mới từ CDP')
  expect(button('Duyệt cho đại lý')).toBeUndefined()
})

it('labels inactive and incomplete programs and prevents approval from a stale snapshot', async () => {
  get.mockResolvedValue({ data: {
    ...catalog, state: 'stale', pending_programs: [pending, { ...pending, program_code: 'DRAFT-2', source_status: 'inactive', conditions: [] }],
  } })
  await render(true)

  expect(wrapper.text()).toContain('Chưa bật trên CDP')
  expect(wrapper.text()).toContain('Chưa có thể lệ đủ để duyệt')
  const reviewButtons = wrapper.findAll('button').filter(item => item.text() === 'Duyệt cho đại lý')
  expect(reviewButtons).toHaveLength(1)
  expect(reviewButtons[0]?.attributes('disabled')).toBeDefined()
})

it('warns that a limited discovery is incomplete and keeps approved programs visible', async () => {
  get.mockResolvedValue({ data: { ...catalog, pending_programs: [], discovery_limited: true } })
  await render(true)

  expect(wrapper.text()).toContain('vượt giới hạn đồng bộ')
  expect(wrapper.text()).not.toContain('Chưa có chương trình mới cần duyệt')
  expect(wrapper.text()).toContain('Mua mũ kèm kính')
})

it('lets an admin reload the discovery list after an approval conflict', async () => {
  get.mockResolvedValueOnce({ data: { ...catalog, pending_programs: [pending] } })
    .mockResolvedValueOnce({ data: { configured: true, approvals: [], approval_revision: 3, job: catalog.job } })
    .mockResolvedValueOnce({ data: catalog })
  put.mockRejectedValueOnce({ isAxiosError: true, response: { status: 409, data: { error: 'approvals_changed' } } })
  await render(true)

  await button('Duyệt cho đại lý')!.trigger('click')
  await flushPromises()
  await wrapper.get('input[aria-label="Áp dụng cho tất cả đại lý đã xác minh"]').setValue(true)
  await button('Lưu phê duyệt')!.trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain('Phạm vi duyệt vừa thay đổi')
  await button('Tải lại danh sách')!.trigger('click')
  await flushPromises()

  expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
  expect(wrapper.text()).toContain('Chưa có chương trình mới cần duyệt')
})

it('lets an admin turn off an existing schedule after the source is removed', async () => {
  get.mockResolvedValueOnce({ data: { ...catalog, state: 'unconfigured', programs: [] } })
    .mockResolvedValueOnce({ data: { configured: false, approvals: [], job: catalog.job } })
    .mockResolvedValueOnce({ data: { ...catalog, state: 'unconfigured', programs: [] } })
  put.mockResolvedValue({ data: {} })
  await render(true)

  await button('Cấu hình')!.trigger('click')
  await flushPromises()
  const schedule = wrapper.get<HTMLInputElement>('input[aria-label="Tự động đồng bộ mỗi 10 phút"]')
  expect(schedule.element.checked).toBe(true)
  expect(schedule.element.disabled).toBe(false)
  await schedule.setValue(false)
  await button('Lưu cấu hình')!.trigger('click')
  expect(put).toHaveBeenCalledWith(`${endpoint}/config`, { approvals: [], schedule_enabled: false })
})

it('can revoke a previously approved code after it disappears from the current catalog', async () => {
  get.mockResolvedValueOnce({ data: { ...catalog, programs: [] } })
    .mockResolvedValueOnce({ data: {
      configured: true,
      approvals: [{ program_code: 'EXPIRED-1', all_customers: true, customer_codes: [], repeat_gifts: false }],
      approval_revision: 7,
      job: catalog.job,
    } })
    .mockResolvedValueOnce({ data: { ...catalog, programs: [] } })
  put.mockResolvedValue({ data: {} })
  await render(true)

  await button('Cấu hình')!.trigger('click')
  await flushPromises()
  await wrapper.get('button[aria-label="Bỏ duyệt EXPIRED-1"]').trigger('click')
  await button('Lưu cấu hình')!.trigger('click')
  await flushPromises()

  expect(put).toHaveBeenCalledWith(`${endpoint}/config`, { approvals: [], approval_revision: 7 })
})

it('asks for a reload when a pending program was just approved elsewhere', async () => {
  get.mockResolvedValueOnce({ data: { ...catalog, pending_programs: [pending] } })
    .mockResolvedValueOnce({ data: {
      configured: true,
      approvals: [{ program_code: 'NEW-5', all_customers: true, customer_codes: [], repeat_gifts: false }],
      approval_revision: 4,
    } })
  await render(true)

  await button('Duyệt cho đại lý')!.trigger('click')
  await flushPromises()

  expect(wrapper.text()).toContain('Chương trình vừa được duyệt')
  expect(button('Tải lại danh sách')).toBeDefined()
  expect(button('Lưu phê duyệt')).toBeUndefined()
})

it('switches between pending and approved views, clears filters, and opens approved scope editor', async () => {
  get.mockResolvedValueOnce({ data: { ...catalog, pending_programs: [pending] } })
    .mockResolvedValueOnce({ data: catalog })
    .mockResolvedValueOnce({ data: catalog })
    .mockResolvedValueOnce({ data: {
      configured: true,
      approvals: [{ program_code: 'B2B-5', all_customers: false, customer_codes: ['S001', 'S002'], pool_buy_skus: true, repeat_gifts: false }],
      approval_revision: 2,
      job: catalog.job,
    } })
  await render(true)

  expect(wrapper.find('ul[aria-label="Chờ duyệt"]').exists()).toBe(true)
  expect(wrapper.find('ul[aria-label="Đã duyệt và đang áp dụng"]').exists()).toBe(true)

  await button('Chờ duyệt (1)')!.trigger('click')
  expect(wrapper.find('ul[aria-label="Chờ duyệt"]').exists()).toBe(true)
  expect(wrapper.find('ul[aria-label="Đã duyệt và đang áp dụng"]').exists()).toBe(false)

  await button('Đã duyệt (1)')!.trigger('click')
  expect(wrapper.find('ul[aria-label="Chờ duyệt"]').exists()).toBe(false)
  expect(wrapper.find('ul[aria-label="Đã duyệt và đang áp dụng"]').exists()).toBe(true)

  await wrapper.get('input[aria-label="Tên chương trình, sản phẩm hoặc SKU"]').setValue('B2B-5')
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(button('Xóa lọc')).toBeDefined()
  await button('Xóa lọc')!.trigger('click')
  await flushPromises()
  expect(get).toHaveBeenLastCalledWith(endpoint, expect.objectContaining({ params: { search: undefined, customer_code: undefined } }))

  await wrapper.get('button[aria-label="Sửa phạm vi B2B-5"]').trigger('click')
  await flushPromises()
  const dialog = wrapper.get('[role="dialog"]')
  expect(dialog.find('.promo-approval--focused').text()).toContain('B2B-5')
})
