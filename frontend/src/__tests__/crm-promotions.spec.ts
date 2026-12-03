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

async function render(canManage: boolean, canViewJobs = true) {
  wrapper = mount(CRMPromotions, {
    props: { tenantId: 'tenant-a', customerCodes: ['S001', 'S002'], canManage, canViewJobs },
    global: {
      plugins: [createI18n({ legacy: false, locale: 'vi', messages: { vi: viMessages, en } })],
      renderStubDefaultSlot: true,
      stubs,
    },
  })
  await flushPromises()
}

it('shows conditions and history to a CRM reader and scopes the catalog by customer code', async () => {
  get.mockResolvedValueOnce({ data: catalog }).mockResolvedValueOnce({ data: catalog })
  await render(false)

  expect(wrapper.text()).toContain('Mua 5 món trong nhóm A-01, A-02')
  expect(wrapper.text()).toContain('Tặng 1 × B-01')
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

  expect(wrapper.text()).toContain('Quà tặng Kính đen (B-01), Kính xám (B-02)')
  expect(wrapper.text()).toContain('Ngưỡng mua 5 món · SKU theo thể lệ A-01, A-02')
  expect(wrapper.text()).toContain('Cần xác nhận')
  expect(wrapper.text()).not.toContain('Tặng 1 ×')
})

it('preselects a discovered program and saves its explicit audience and gift rules', async () => {
  const approved = { program_code: 'B2B-5', all_customers: true, customer_codes: [], pool_buy_skus: false, repeat_gifts: false }
  get.mockResolvedValueOnce({ data: { ...catalog, pending_programs: [pending] } })
    .mockResolvedValueOnce({ data: { configured: true, approvals: [approved], approval_revision: 0, job: catalog.job } })
    .mockResolvedValue({ data: catalog })
  put.mockResolvedValue({ data: {} })
  await render(true)

  expect(wrapper.get('ul[aria-label="Chờ duyệt"]').text()).toContain('CTKM mới từ CDP')
  expect(wrapper.get('ul[aria-label="Chờ duyệt"]').text()).toContain('Tặng 1 × B-01')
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

it('saves promotion access independently for each bot mode and restores only a failed switch', async () => {
  get.mockResolvedValueOnce({ data: catalog })
    .mockResolvedValueOnce({ data: {
      configured: true,
      approvals: [],
      job: catalog.job,
      bot_access: { zalo_oa: true, personal_zalo: true, internbot: true },
    } })
  put.mockResolvedValueOnce({ data: { mode: 'personal_zalo', enabled: false } })
    .mockRejectedValueOnce(new Error('network'))
  await render(true)

  await button('Cấu hình')!.trigger('click')
  await flushPromises()
  const schedule = wrapper.get<HTMLInputElement>('input[aria-label="Tự động đồng bộ mỗi 10 phút"]')
  const personal = wrapper.get<HTMLInputElement>('input[aria-label="Zalo cá nhân"]')
  const internbot = wrapper.get<HTMLInputElement>('input[aria-label="Internbot"]')

  await personal.setValue(false)
  await flushPromises()
  expect(put).toHaveBeenNthCalledWith(1, `${endpoint}/bot-access/personal_zalo`, { enabled: false })
  expect(personal.element.checked).toBe(false)
  expect(schedule.element.checked).toBe(true)

  await internbot.setValue(false)
  await flushPromises()
  expect(put).toHaveBeenNthCalledWith(2, `${endpoint}/bot-access/internbot`, { enabled: false })
  expect(internbot.element.checked).toBe(true)
  expect(personal.element.checked).toBe(false)
  expect(schedule.element.checked).toBe(true)
  expect(wrapper.text()).toContain('Trạng thái trước đó đã được giữ lại')
})

it('keeps the configuration dialog locked while a bot access update is pending', async () => {
  let finishUpdate: ((value: { data: { mode: string; enabled: boolean } }) => void) | undefined
  get.mockResolvedValueOnce({ data: catalog })
    .mockResolvedValueOnce({ data: {
      configured: true,
      approvals: [],
      job: catalog.job,
      bot_access: { zalo_oa: true, personal_zalo: true, internbot: true },
    } })
  put.mockReturnValueOnce(new Promise(resolve => { finishUpdate = resolve }))
  await render(true)

  await button('Cấu hình')!.trigger('click')
  await flushPromises()
  await wrapper.get<HTMLInputElement>('input[aria-label="Zalo OA"]').setValue(false)
  await flushPromises()

  expect(button('Đóng')?.attributes('disabled')).toBeDefined()
  expect(button('Lưu cấu hình')?.attributes('disabled')).toBeDefined()
  finishUpdate?.({ data: { mode: 'zalo_oa', enabled: false } })
  await flushPromises()
  expect(button('Đóng')?.attributes('disabled')).toBeUndefined()
  expect(button('Lưu cấu hình')?.attributes('disabled')).toBeUndefined()
})

it('disables bot access switches while the approval configuration is being saved', async () => {
  get.mockResolvedValueOnce({ data: catalog })
    .mockResolvedValueOnce({ data: {
      configured: true,
      approvals: [],
      job: catalog.job,
      bot_access: { zalo_oa: true, personal_zalo: true, internbot: true },
    } })
  put.mockReturnValueOnce(new Promise(() => {}))
  await render(true)

  await button('Cấu hình')!.trigger('click')
  await flushPromises()
  await button('Lưu cấu hình')!.trigger('click')
  await flushPromises()

  expect(wrapper.get('input[aria-label="Zalo OA"]').attributes('disabled')).toBeDefined()
  expect(wrapper.get('input[aria-label="Zalo cá nhân"]').attributes('disabled')).toBeDefined()
  expect(wrapper.get('input[aria-label="Internbot"]').attributes('disabled')).toBeDefined()
  expect(put).toHaveBeenCalledTimes(1)
  expect(put).toHaveBeenCalledWith(`${endpoint}/config`, { approvals: [] })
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
