// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import CRMPromotions from '../components/crm/CRMPromotions.vue'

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
  VAlert: true, VCard: true, VCardActions: true, VCardTitle: true, VCardText: true, VChip: true, VSpacer: true,
  VBtn: defineComponent({ setup: (_, { attrs, slots }) => () => h('button', attrs, slots.default?.()) }),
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

let wrapper: VueWrapper
const button = (label: string) => wrapper.findAll('button').find(item => item.text() === label)

beforeEach(() => vi.resetAllMocks())
afterEach(() => wrapper?.unmount())

async function render(canManage: boolean, canViewJobs = true) {
  wrapper = mount(CRMPromotions, {
    props: { tenantId: 'tenant-a', customerCodes: ['S001', 'S002'], canManage, canViewJobs },
    global: { renderStubDefaultSlot: true, stubs },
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

it('saves an explicit audience and gift multiplier before allowing a manual sync', async () => {
  get.mockResolvedValueOnce({ data: { ...catalog, state: 'pending', programs: [] } })
    .mockResolvedValueOnce({ data: { configured: true, approvals: [] } })
    .mockResolvedValue({ data: catalog })
  put.mockResolvedValue({ data: {} })
  post.mockResolvedValue({ data: { program_count: 1 } })
  await render(true)

  await button('Cấu hình')!.trigger('click')
  await flushPromises()
  await button('Thêm mã chương trình')!.trigger('click')
  await wrapper.get('input[aria-label="Mã chương trình CDP"]').setValue(' b2b-5 ')
  await button('Lưu cấu hình')!.trigger('click')
  expect(wrapper.text()).toContain('chọn đối tượng áp dụng')
  expect(put).not.toHaveBeenCalled()

  await wrapper.get('input[aria-label="Mã khách hàng áp dụng"]').setValue('s001, S002, s001')
  await wrapper.get('input[aria-label="Cộng số lượng mua giữa các SKU đủ điều kiện"]').setValue(true)
  await wrapper.get('input[aria-label="Nhân số quà theo bội số lượng mua"]').setValue(true)
  await wrapper.get('input[aria-label="Tự động đồng bộ mỗi 10 phút"]').setValue(true)
  await button('Lưu cấu hình')!.trigger('click')
  await flushPromises()
  expect(put).toHaveBeenCalledWith(`${endpoint}/config`, {
    approvals: [{ program_code: 'B2B-5', all_customers: false, customer_codes: ['S001', 'S002'], pool_buy_skus: true, repeat_gifts: true }],
    schedule_enabled: true,
  })

  await button('Đồng bộ ngay')!.trigger('click')
  await flushPromises()
  expect(post).toHaveBeenCalledWith(`${endpoint}/sync`)
  expect(wrapper.text()).toContain('Đã đồng bộ 1 chương trình')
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
