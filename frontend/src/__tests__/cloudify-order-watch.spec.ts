// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import CloudifyOrderWatchCard from '../components/CloudifyOrderWatchCard.vue'
import { useAuthStore } from '../stores/auth'

const puts: any[] = []
const debtHoldPuts: any[] = []
const debtHoldTests: any[] = []
const previews: any[] = []
let debtHoldSettings = {
  mode: 'off', min_overdue_days: 1, min_overdue_amount: 0, exempt_customer_codes: [] as string[],
}
let debtHoldPreview: Record<string, any> = {
  mode: 'off', blocked: false, reason: 'not_configured', overdue_amount: 0, unknown_due_amount: 0,
  max_overdue_days: 0, oldest_due_date: '', closing_balance: 0, estimated: false,
}
const originalProfile = {
  id: 'legacy-receipt', name: 'Thanh toán đơn hàng', description: 'Dùng trên phiếu xác nhận.',
  bankBin: '970436', accountNo: '00123456789', accountName: 'Công Ty Bình Minh',
}
const payload = () => ({
  settings: {
    watch_enabled: true, notify_enabled: false, notify_kinds: ['created', 'status_changed'], window_days: 7, poll_seconds: 30,
    template_created: 'a', template_order_approved: 'Đơn {ma_don} bắt đầu được soạn.',
    template_order_packed: 'Đơn {ma_don} đã đóng gói theo phiếu {phieu_xuat}.', template_status_changed: 'b', template_updated: 'c',
    payment_profiles: [] as Array<typeof originalProfile>, receipt_payment_profile_id: '', payment_profiles_revision: 'rev-1',
    delivery_watch_enabled: true, delivery_notify_enabled: false, delivery_notify_kinds: ['delivery_started'],
    template_delivery_started: 'Dạ đơn hàng {ma_don} của anh/chị đang được giao ạ.',
    template_delivery_completed: 'Dạ đơn hàng {ma_don} của anh/chị đã được giao thành công ạ.',
    template_delivery_carrier: 'GIAO HÀNG {ma_don}\nTheo dõi mã vận đơn {ma_van_don} của {nha_van_chuyen}.',
    template_delivery_status: 'd', delivery_endpoint: '',
  },
  status: { seeded_at: '2026-11-18T06:00:00Z', last_poll_at: '2026-11-18T06:10:00Z', last_ok_at: '2026-11-18T06:10:00Z', last_error: '', last_count: 12 },
  delivery_status: { seeded_at: '2026-11-18T06:00:00Z', last_poll_at: '2026-11-18T06:10:00Z', last_ok_at: '2026-11-18T06:10:00Z', last_error: '', last_count: 31 },
  webhook: { has_secret: false, path: '/api/v1/webhooks/cloudify/tenant' },
  events: [
    { ID: 'e1', Kind: 'status_changed', OrderCode: 'ĐH1', CustomerCode: 'KH1', PrevStatus: '1', Status: '5', DeliveryStatus: 'skipped', DeliveryNote: 'notify_off', CreatedAt: '2026-11-18T06:10:00Z' },
    { ID: 'e2', Kind: 'created', OrderCode: 'ĐH2', CustomerCode: 'KH2', PrevStatus: '', Status: '1', DeliveryStatus: 'sent', DeliveryNote: '', PersonalZaloDeliveries: [{ route: 'chatbot', status: 'sent' }], CreatedAt: '2026-11-18T06:10:00Z' },
    { ID: 'e3', Kind: 'status_changed', OrderCode: 'ĐH3', CustomerCode: 'KH3', PrevStatus: '1', Status: '2', DeliveryStatus: 'sent', DeliveryNote: '', CreatedAt: '2026-11-18T06:10:00Z' },
    { ID: 'e4', Kind: 'status_changed', OrderCode: 'ĐH4', CustomerCode: 'KH4', PrevStatus: '0', Status: '4', DeliveryStatus: 'pending', DeliveryNote: '', CreatedAt: '2026-11-18T06:10:00Z' },
    { ID: 'e5', Kind: 'status_changed', OrderCode: 'ĐH5', CustomerCode: 'KH5', PrevStatus: '1', Status: '3', DeliveryStatus: 'failed', DeliveryNote: '', CreatedAt: '2026-11-18T06:10:00Z' },
    { ID: 'e6', Kind: 'updated', OrderCode: 'ĐH6', CustomerCode: 'KH6', PrevStatus: '1', Status: '1', DeliveryStatus: 'skipped', DeliveryNote: 'no_zalo_group', CreatedAt: '2026-11-18T06:10:00Z' },
    { ID: 'e7', Kind: 'order_approved', OrderCode: 'ĐH7', CustomerCode: 'KH7', PrevStatus: '', Status: '1', DeliveryStatus: 'sent', DeliveryNote: '', PersonalZaloDeliveries: [{ route: 'internbot', status: 'sent' }], CreatedAt: '2026-11-18T06:10:00Z' },
    { ID: 'e8', Kind: 'order_packed', OrderCode: 'ĐH8', CustomerCode: 'KH8', PrevStatus: '', Status: '1', DeliveryStatus: 'sent', DeliveryNote: '', ExportSlipCodes: 'PXK008', CreatedAt: '2026-11-18T06:10:00Z' },
  ] as Array<Record<string, unknown>>,
})
let snapshot: ReturnType<typeof payload>
let saveResponse: Promise<{ data: ReturnType<typeof payload> }> | undefined
const streams: { controller: ReadableStreamDefaultController<Uint8Array>; signal: AbortSignal }[] = []
vi.mock('../api', () => ({ default: {
  get: async (url: string) => ({ data: url.endsWith('/debt-hold') ? {
    settings: debtHoldSettings,
    health: { report_configured: false, report_issue: 'not_configured', unknown_due_last_24h: 2 },
  } : snapshot }),
  put: async (url: string, body: any) => {
    if (url.endsWith('/debt-hold')) {
      debtHoldPuts.push(body)
      debtHoldSettings = structuredClone(body)
      return { data: { settings: debtHoldSettings, health: { report_configured: true, unknown_due_last_24h: 0 } } }
    }
    puts.push(body)
    if (saveResponse) return saveResponse
    const data = structuredClone(snapshot)
    Object.assign(data.settings, body)
    snapshot = data
    return { data }
  },
  post: async (url: string, body: unknown) => {
    if (url.endsWith('/debt-hold/test')) {
      debtHoldTests.push(body)
      return { data: debtHoldPreview }
    }
    if (url.endsWith('/vietqr-preview')) {
      previews.push(body)
      return { data: new Blob(['<svg xmlns="http://www.w3.org/2000/svg"/>'], { type: 'image/svg+xml' }) }
    }
    return { data: { path: '/api/v1/webhooks/cloudify/tenant?secret=s' } }
  },
} }))

const Btn = defineComponent({ emits: ['click'], setup: (_, { slots, emit }) => () => h('button', { onClick: (event: MouseEvent) => emit('click', event) }, slots.default?.()) })
const Dialog = defineComponent({
  setup: (_, { slots }) => () => h('div', [
    slots.activator?.({ props: {} }),
    slots.default?.({ isActive: { value: true } }),
  ]),
})
const Tooltip = defineComponent({
  setup: (_, { slots }) => () => h('span', slots.activator?.({ props: {} })),
})
const Select = defineComponent({
  props: { modelValue: [String, Array], label: String, items: Array<{ title: string; value: string }> },
  emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('select', {
    'aria-label': props.label,
    value: props.modelValue,
    onChange: (event: Event) => emit('update:modelValue', (event.target as HTMLSelectElement).value),
  }, props.items?.map(item => h('option', { value: item.value }, item.title))),
})
const TextField = defineComponent({
  props: { modelValue: [Number, String], label: String },
  emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('input', {
    'aria-label': props.label,
    value: props.modelValue,
    onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value),
  }),
})
const Switch = defineComponent({
  props: { modelValue: Boolean },
  emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('input', {
    type: 'checkbox',
    checked: props.modelValue,
    onChange: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).checked),
  }),
})
const stubs = {
  ...Object.fromEntries(['VCard', 'VCardTitle', 'VCardText', 'VChip', 'VIcon', 'VSpacer', 'VAlert', 'VRow', 'VCol', 'VSheet', 'VDivider', 'VTable', 'VProgressCircular']
    .map(name => [name, true])),
  VBtn: Btn,
  VDialog: Dialog,
  VSelect: Select,
  VTooltip: Tooltip,
  VTextField: TextField,
  VTextarea: TextField,
  VSwitch: Switch,
}

let wrapper: VueWrapper | undefined
beforeEach(() => {
  vi.stubGlobal('localStorage', { getItem: () => null })
  setActivePinia(createPinia())
  useAuthStore().tenantPerms = { role: 'owner', permissions: {} }
  snapshot = payload()
  debtHoldSettings = { mode: 'off', min_overdue_days: 1, min_overdue_amount: 0, exempt_customer_codes: [] }
  debtHoldPreview = {
    mode: 'off', blocked: false, reason: 'not_configured', overdue_amount: 0, unknown_due_amount: 0,
    max_overdue_days: 0, oldest_due_date: '', closing_balance: 0, estimated: false,
  }
  vi.stubGlobal('fetch', vi.fn(async (_url: string, { signal }: { signal: AbortSignal }) => {
    const body = new ReadableStream<Uint8Array>({
      start(controller) { streams.push({ controller, signal }) },
    })
    return { ok: true, body }
  }))
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  streams.length = 0
  puts.length = 0
  debtHoldPuts.length = 0
  debtHoldTests.length = 0
  previews.length = 0
  vi.restoreAllMocks()
  saveResponse = undefined
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('Cloudify order watch card', () => {
  it('lets owners configure and diagnose overdue debt holds', async () => {
    wrapper = mount(CloudifyOrderWatchCard, { props: { tenantId: 'tenant' }, global: { stubs, renderStubDefaultSlot: true } })
    await flushPromises()
    const details = wrapper.findAll('button').find(button => button.text().includes('Cấu hình chi tiết'))
    expect(details).toBeTruthy()
    await details!.trigger('click')
    await flushPromises()

    expect(wrapper.get('[data-testid="debt-hold-settings"]').text()).toContain('bất kỳ khoản quá hạn nào')
    expect(wrapper.get('[data-testid="debt-hold-unknown-due-count"]').text()).toContain('2 lần kiểm tra')
    await wrapper.get('select[data-testid="debt-hold-mode"]').setValue('staff_only')
    await wrapper.get('input[aria-label="Cảnh báo từ số ngày quá hạn"]').setValue('7')
    await wrapper.get('input[aria-label="Cảnh báo từ số tiền quá hạn (theo loại tiền báo cáo)"]').setValue('1000000')
    await wrapper.get('input[aria-label="Mã KH miễn cảnh báo"]').setValue('S001, S002')
    await wrapper.get('[data-testid="save-debt-hold"]').trigger('click')
    await flushPromises()
    expect(debtHoldPuts).toEqual([{
      mode: 'staff_only', min_overdue_days: 7, min_overdue_amount: 1000000, exempt_customer_codes: ['S001', 'S002'],
    }])

    await wrapper.get('input[aria-label="Mã KH"]').setValue('S084')
    await wrapper.get('[data-testid="test-debt-hold"]').trigger('click')
    await flushPromises()
    expect(debtHoldTests.at(-1)).toMatchObject({ customer_code: 'S084', settings: { mode: 'staff_only' } })
    expect(wrapper.get('[data-testid="debt-hold-not-configured"]').text()).toContain('Báo cáo công nợ')

    debtHoldPreview = {
      mode: 'staff_only', blocked: false, reason: 'unknown_due', overdue_amount: 0, unknown_due_amount: 2500000,
      max_overdue_days: 0, oldest_due_date: '', closing_balance: 2500000, estimated: true,
    }
    await wrapper.get('[data-testid="test-debt-hold"]').trigger('click')
    await flushPromises()
    const result = wrapper.get('[data-testid="debt-hold-result"]').text()
    expect(result).toContain('chưa xác định được hạn thanh toán')
    expect(result).toContain('2.500.000')
    expect(result).toContain('đang được ước tính')
  })

  it('hides debt hold controls from members', async () => {
    useAuthStore().tenantPerms = { role: 'member', permissions: { settings: 'rw' } }
    wrapper = mount(CloudifyOrderWatchCard, { props: { tenantId: 'tenant' }, global: { stubs, renderStubDefaultSlot: true } })
    await flushPromises()
    expect(wrapper.find('[data-testid="debt-hold-settings"]').exists()).toBe(false)
  })

  it('shows status and recent changes, and saves the settings', async () => {
    wrapper = mount(CloudifyOrderWatchCard, { props: { tenantId: 'tenant' }, global: { stubs, renderStubDefaultSlot: true } })
    await flushPromises()
    expect(wrapper.get('[data-testid="watch-status"]').text()).toContain('12 đơn')
    const events = wrapper.get('[data-testid="watch-events"]').text()
    expect(events).toContain('Đang giao')
    expect(events).toContain('Hoàn thành')
    expect(events).toContain('Chờ giao')
    expect(events).toContain('Hủy bỏ')
    expect(wrapper.get('[data-testid="event-change"] [aria-label]').attributes('aria-label')).toBe('Đang thực hiện → Đang giao')
    expect(events).toContain('Đơn được sửa')
    expect(events).toContain('Đã duyệt')
    expect(events).toContain('Đã đóng gói')
    expect(wrapper.get('[data-testid="event-export-slips"]').text()).toBe('PXK008')
    const changeChips = wrapper.findAll('[data-testid="event-change"] v-chip-stub')
    expect(changeChips.map(chip => chip.attributes('color'))).toEqual(['teal', 'info', 'success', 'indigo', 'error', 'purple', 'primary', 'deep-purple'])
    expect(events).toContain('Tắt thông báo')
    expect(wrapper.get('[data-delivery-status="skipped"]').attributes('aria-label')).toContain('Chưa bật nhắn khách')
    expect(events).toContain('Đã gửi')
    expect(events).toContain('Không có nhóm OA')
    expect(wrapper.get('[data-personal-zalo-route="chatbot"]').text()).toBe('Chatbot · Đã gửi')
    expect(wrapper.get('[data-personal-zalo-route="internbot"]').text()).toBe('Internbot · Đã gửi')
    expect(wrapper.get('[data-testid="watch-event"]').find('[data-testid="event-personal"]').exists()).toBe(false)
    await wrapper.get('[data-testid="save-watch"]').trigger('click')
    await flushPromises()
    expect(puts).toHaveLength(1)
    expect(puts[0]).toMatchObject({ watch_enabled: true, notify_enabled: false, poll_seconds: 30, window_days: 7 })
  })

  it('shows the recorded reason for each channel and the event configured at send time', async () => {
    const event = { ...snapshot.events[0], DeliveryStatus: 'skipped' }
    snapshot.settings.delivery_notify_kinds = ['delivery_started', 'delivery_completed']
    snapshot.events = [
      { ...event, ID: 'tb4', Kind: 'delivery_completed', DeliveryNote: 'kind_off',
        PersonalZaloDeliveries: [{ route: 'personal_zalo', status: 'skipped', reasons: ['kind_off'] }] },
      { ...event, ID: 'tb4-legacy', Kind: 'delivery_completed', DeliveryNote: 'kind_off',
        PersonalZaloDeliveries: [{ route: 'personal_zalo', status: 'skipped', reasons: ['legacy_oa_kind_off'] }] },
      { ...event, ID: 'tb3', Kind: 'delivery_started', DeliveryNote: 'kind_off',
        PersonalZaloDeliveries: [{ route: 'chatbot', status: 'skipped', reasons: ['kind_off'] }] },
      { ...event, ID: 'split', DeliveryNote: 'no_zalo_group',
        PersonalZaloDeliveries: [
          { route: 'chatbot', status: 'skipped', reasons: ['personal_target_changed'] },
          { route: 'internbot', status: 'skipped', reasons: ['empty_template'] },
        ] },
      { ...event, ID: 'unknown', DeliveryNote: '',
        PersonalZaloDeliveries: [{ route: 'personal_zalo', status: 'skipped' }] },
    ]

    wrapper = mount(CloudifyOrderWatchCard, { props: { tenantId: 'tenant' }, global: { stubs, renderStubDefaultSlot: true } })
    await flushPromises()
    const [tb4, legacy, tb3, split, unknown] = wrapper.findAll('[data-testid="watch-event"]')
    expect(tb4!.get('[data-delivery-status]').text()).toBe('Chưa bật báo đã giao')
    const personal = tb4!.get('[data-personal-zalo-status]')
    expect(personal.text()).toBe('Chưa bật báo đã giao')
    expect(personal.attributes('aria-label')).toContain('mốc “Bảng kê hoàn thành (đã giao)” chưa được bật')
    expect(legacy!.get('[data-delivery-status]').text()).toBe('Chưa bật báo đã giao')
    const legacyPersonal = legacy!.get('[data-personal-zalo-status]')
    expect(legacyPersonal.text()).toBe('Bỏ qua')
    expect(legacyPersonal.attributes('aria-label')).toContain('Lịch sử Zalo cá nhân chưa ghi lý do. Khi xử lý qua OA')
    expect(personal.attributes('tabindex')).toBe('0')
    expect(personal.attributes('tag')).toBe('button')
    expect(tb3!.get('[data-delivery-status]').text()).toBe('Chưa bật báo đang giao')
    expect(tb3!.get('[data-personal-zalo-status]').text()).toBe('Chatbot · Chưa bật báo đang giao')
    expect(split!.get('[data-delivery-status]').text()).toBe('Không có nhóm OA')
    expect(split!.get('[data-personal-zalo-route="chatbot"]').text()).toBe('Chatbot · Nhóm nhận đã thay đổi')
    expect(split!.get('[data-personal-zalo-route="internbot"]').text()).toBe('Internbot · Mẫu tin trống')
    expect(unknown!.get('[data-delivery-status]').text()).toBe('Bỏ qua')
    expect(unknown!.get('[data-personal-zalo-status]').text()).toBe('Bỏ qua')
    expect(unknown!.get('[data-personal-zalo-status]').attributes('aria-label')).toBeUndefined()
  })

  it('uses full delivery codes for the count and reveals the remaining saved codes', async () => {
    const event = { ...snapshot.events[0], Kind: 'delivery_completed', DeliveryListCode: 'BKGH01220' }
    const saved = 'DH0566033, DH0566062, DH0566067, DH0566070, DH0566071, DH0566072'
    snapshot.events = [
      {
        ...event, ID: 'full', OrderCode: saved, OrderCodes: saved.split(', ').concat('DH0566088'),
        ExportSlipCodes: 'PXK001, PXK002',
      },
      { ...event, ID: 'legacy', OrderCode: saved },
    ]

    wrapper = mount(CloudifyOrderWatchCard, { props: { tenantId: 'tenant' }, global: { stubs, renderStubDefaultSlot: true } })
    await flushPromises()
    const [full, legacy] = wrapper.findAll('[data-testid="watch-event"]')
    const orders = full!.get('details[data-testid="event-orders"]')
    expect(orders.get('summary').text()).toContain('DH0566033')
    expect(orders.get('summary').text()).toContain('+6')
    expect(orders.get('summary').attributes('aria-label')).toContain('xem thêm 6 mã đơn hoặc phiếu xuất')
    expect(orders.attributes('open')).toBeUndefined()
    expect(orders.findAll('li').map(node => node.text())).toContain('DH0566088')
    const slips = full!.get('[data-testid="event-export-slips"]')
    expect(slips.get('summary').text()).toContain('+1')
    expect(slips.get('li').text()).toBe('PXK002')
    const savedOrders = legacy!.get('[data-testid="event-orders"]')
    expect(savedOrders.get('summary').text()).toContain('…')
    expect(savedOrders.get('summary').text()).not.toContain('+5')
    expect(savedOrders.text()).toContain('Lịch sử cũ có thể thiếu mã')
  })

  it('saves configurable approved and packed milestone notices', async () => {
    wrapper = mount(CloudifyOrderWatchCard, { props: { tenantId: 'tenant' }, global: { stubs, renderStubDefaultSlot: true } })
    await flushPromises()

    for (const kind of ['order_approved', 'order_packed']) {
      const chip = wrapper.get(`[data-testid="order-notify-kind-${kind}"]`)
      expect(chip.attributes('aria-pressed')).toBe('false')
      await chip.trigger('click')
      await flushPromises()
      expect(chip.attributes('aria-pressed')).toBe('true')
    }
    await wrapper.get('input[aria-label="Thông báo 1 · Đơn đã duyệt, bắt đầu soạn"]').setValue('Đơn {ma_don} đang được soạn ạ')
    await wrapper.get('input[aria-label="Thông báo 2 · Đã đóng gói, sẵn sàng giao"]').setValue('Đơn {ma_don} đã đóng gói theo {phieu_xuat}')
    await wrapper.get('[data-testid="save-watch"]').trigger('click')
    await flushPromises()

    expect(puts.at(-1)).toMatchObject({
      notify_kinds: ['created', 'status_changed', 'order_approved', 'order_packed'],
      template_order_approved: 'Đơn {ma_don} đang được soạn ạ',
      template_order_packed: 'Đơn {ma_don} đã đóng gói theo {phieu_xuat}',
    })
  })

  it('shows the delivery list watch and saves the customer notice', async () => {
    snapshot.settings.delivery_notify_kinds = ['delivery_started', 'delivery_carrier', 'delivery_completed']
    snapshot.events = [{
      ID: 'd0', Kind: 'delivery_carrier', OrderCode: 'DHWS060343', CustomerCode: 'S148', PrevStatus: '', Status: 'DANG_GIAO',
      DeliveryStatus: 'skipped', DeliveryNote: 'on_delivery_list', CreatedAt: '2026-11-18T06:05:00Z',
    }, {
      ID: 'd1', Kind: 'delivery_started', OrderCode: 'DHWS001234', CustomerCode: 'S148', PrevStatus: '', Status: 'CHO_GIAO',
      DeliveryStatus: 'skipped', DeliveryNote: 'notify_off', DeliveryListCode: 'BKGH01212', CreatedAt: '2026-11-18T06:10:00Z',
    }, {
      ID: 'd2', Kind: 'delivery_completed', OrderCode: 'DHWS001234', CustomerCode: 'S148', PrevStatus: 'DANG_GIAO', Status: 'HOAN_THANH',
      DeliveryStatus: 'sent', DeliveryNote: '', DeliveryListCode: 'BKGH01212', CreatedAt: '2026-11-18T06:20:00Z',
    }]
    wrapper = mount(CloudifyOrderWatchCard, { props: { tenantId: 'tenant' }, global: { stubs, renderStubDefaultSlot: true } })
    await flushPromises()
    expect(wrapper.get('[data-testid="delivery-status"]').text()).toContain('31 dòng bảng kê')
    expect(wrapper.get('[data-testid="delivery-template-preview"]').text()).toContain('đang')
    expect(wrapper.get('[data-testid="delivery-completed-preview"]').text()).toContain('đã được giao')
    expect(wrapper.get('[data-testid="delivery-carrier-preview"]').text()).toContain('{ma_van_don}')
    for (const kind of snapshot.settings.delivery_notify_kinds) {
      expect(wrapper.get<HTMLInputElement>(`input[data-testid="notice-switch-${kind}"]`).element.checked).toBe(true)
    }
    expect(wrapper.get<HTMLInputElement>('input[data-testid="notice-switch-delivery_status"]').element.checked).toBe(false)
    const events = wrapper.get('[data-testid="watch-events"]').text()
    expect(events).toContain('Lên bảng kê giao')
    expect(events).toContain('Đã giao')
    expect(events).toContain('ĐVVC đã lấy hàng')
    expect(events).toContain('Đã có bảng kê')
    expect(wrapper.findAll('[data-testid="event-delivery-list"]').at(-1)!.text()).toBe('BKGH01212')

    await wrapper.get('input[aria-label="Thông báo 3.1 · Đơn lên bảng kê, hàng đang giao"]').setValue('Đơn {ma_don} đang được giao hàng ạ')
    await wrapper.get('input[aria-label="Thông báo 3.2 · Đơn không có bảng kê, ĐVVC đã lấy hàng"]').setValue('Đơn {ma_don}: mã vận đơn {ma_van_don}')
    await wrapper.get('input[aria-label="Thông báo 4 · Bảng kê hoàn thành, đơn đã được giao"]').setValue('Đơn {ma_don} đã được giao ạ')
    await wrapper.get('input[data-testid="delivery-notify-switch"]').setValue(true)
    await flushPromises()
    expect(puts[0]).toMatchObject({
      delivery_watch_enabled: true, delivery_notify_enabled: true,
      delivery_notify_kinds: ['delivery_started', 'delivery_carrier', 'delivery_completed'],
      template_delivery_started: 'Đơn {ma_don} đang được giao hàng ạ',
      template_delivery_carrier: 'Đơn {ma_don}: mã vận đơn {ma_van_don}',
      template_delivery_completed: 'Đơn {ma_don} đã được giao ạ', delivery_endpoint: '',
    })
  })

  it('turns a milestone on beside its template and keeps it a draft until saved', async () => {
    wrapper = mount(CloudifyOrderWatchCard, { props: { tenantId: 'tenant' }, global: { stubs, renderStubDefaultSlot: true } })
    await flushPromises()
    const unsaved = () => wrapper!.get('[data-testid="unsaved-sections"]').text()
    expect(unsaved()).toBe('')

    await wrapper.get('input[data-testid="notice-switch-delivery_carrier"]').setValue(true)
    await wrapper.get('input[aria-label="Mẫu tin: đơn mới"]').setValue('Đơn {ma_don} đã được tạo')
    await wrapper.get('input[aria-label="Tin riêng cho chủ nhóm (có giá): đơn mới"]').setValue('Đơn {ma_don} của nhóm {nhom}')
    await wrapper.get('input[aria-label="API bảng kê (không bắt buộc)"]').setValue('giao_hang_bang_ke/search')
    expect(puts).toHaveLength(0)
    expect(unsaved()).toBe('Chưa lưu: Đơn hàng, Giao hàng, Nhóm có chủ nhóm, Quét và webhook')
    expect(wrapper.get('[data-testid="cloudify-section-delivery"]').text()).toContain('2/4')

    await wrapper.get('[data-testid="save-watch"]').trigger('click')
    await flushPromises()
    expect(puts).toHaveLength(1)
    expect(puts[0]).toMatchObject({
      notify_kinds: ['created', 'status_changed'],
      delivery_notify_kinds: ['delivery_started', 'delivery_carrier'],
      template_created: 'Đơn {ma_don} đã được tạo',
      template_owner_created: 'Đơn {ma_don} của nhóm {nhom}',
      delivery_endpoint: 'giao_hang_bang_ke/search',
    })
    expect(unsaved()).toBe('')

    // Off and on again is the same choice, whatever the order it was picked in.
    await wrapper.get('input[data-testid="notice-switch-created"]').setValue(false)
    expect(unsaved()).toBe('Chưa lưu: Đơn hàng')
    await wrapper.get('input[data-testid="notice-switch-created"]').setValue(true)
    expect(unsaved()).toBe('')
  })

  it('shows one section at a time and saves the debt hold with its own button', async () => {
    wrapper = mount(CloudifyOrderWatchCard, { props: { tenantId: 'tenant' }, global: { stubs, renderStubDefaultSlot: true } })
    await flushPromises()
    await wrapper.findAll('button').find(button => button.text().includes('Cấu hình chi tiết'))!.trigger('click')
    await flushPromises()
    const shown = () => wrapper!.findAll<HTMLElement>('.settings-section').filter(node => node.element.style.display !== 'none').map(node => node.get('h3').text())
    const visible = (id: string) => wrapper!.get<HTMLElement>(`[data-testid="${id}"]`).element.style.display !== 'none'
    expect(shown()).toEqual(['Báo tiến độ đơn hàng'])

    const titles: Record<string, string> = {
      delivery: 'Báo tiến độ giao hàng', owners: 'Nhóm có chủ nhóm', payment: 'VietQR thanh toán',
      connection: 'Chu kỳ và phạm vi quét', events: 'Thay đổi gần đây', debt: 'Giữ đơn khi nợ quá hạn',
    }
    for (const [key, title] of Object.entries(titles)) {
      await wrapper.get(`[data-testid="cloudify-section-${key}"]`).trigger('click')
      expect(shown()).toEqual([title])
      expect(wrapper.get(`[data-testid="cloudify-section-${key}"]`).attributes('aria-current')).toBe('true')
    }
    expect(visible('save-debt-hold')).toBe(true)
    expect(visible('save-watch')).toBe(false)
    await wrapper.get('input[aria-label="Mã KH miễn cảnh báo"]').setValue('S001')
    expect(wrapper.get('[data-testid="unsaved-sections"]').text()).toBe('Chưa lưu: Giữ đơn khi nợ quá hạn')
    await wrapper.get('[data-testid="save-debt-hold"]').trigger('click')
    await flushPromises()
    expect(debtHoldPuts).toHaveLength(1)
    expect(puts).toHaveLength(0)
    expect(wrapper.get('[data-testid="unsaved-sections"]').text()).toBe('')

    await wrapper.get('select[data-testid="cloudify-section-select"]').setValue('delivery')
    expect(shown()).toEqual(['Báo tiến độ giao hàng'])
    expect(visible('save-watch')).toBe(true)
  })

  it('says which switch outside the dialog holds the notices back', async () => {
    const texts = async (settings: Record<string, boolean>) => {
      wrapper?.unmount()
      snapshot = payload()
      Object.assign(snapshot.settings, { watch_enabled: true, notify_enabled: true, owner_notify_enabled: true, delivery_watch_enabled: true, delivery_notify_enabled: true }, settings)
      wrapper = mount(CloudifyOrderWatchCard, { props: { tenantId: 'tenant' }, global: { stubs, renderStubDefaultSlot: true } })
      await flushPromises()
      return ['orders', 'delivery', 'owners'].map(key => {
        const alert = wrapper!.find(`[data-testid="${key}-off"]`)
        return alert.exists() ? alert.text() : ''
      })
    }
    expect(await texts({})).toEqual(['', '', ''])
    const [orders, delivery, owners] = await texts({ notify_enabled: false, delivery_watch_enabled: false })
    expect(orders).toContain('“Nhắn Zalo cho khách khi có thay đổi”')
    expect(orders).toContain('Chủ nhóm vẫn nhận tin riêng khi có đơn mới')
    expect(delivery).toContain('“Theo dõi bảng kê giao hàng”')
    expect(owners).toContain('chỉ gửi tin riêng cho chủ nhóm khi có đơn mới')
    const both = await texts({ notify_enabled: false, owner_notify_enabled: false, delivery_notify_enabled: false })
    expect(both[0]).not.toContain('Chủ nhóm vẫn nhận')
    expect(both[1]).toContain('“Nhắn khách theo tiến độ bảng kê”')
    expect(both[2]).toContain('“Gửi đơn có giá riêng cho chủ nhóm”')
    const watchOff = await texts({ watch_enabled: false })
    expect(watchOff[0]).toContain('“Theo dõi đơn hàng Cloudify”')
    expect(watchOff[2]).toContain('“Theo dõi đơn hàng Cloudify”')
  })

  it('lets a person without edit rights read every section and change nothing', async () => {
    useAuthStore().tenantPerms = { role: 'member', permissions: { settings: 'r' } }
    wrapper = mount(CloudifyOrderWatchCard, { props: { tenantId: 'tenant', readonly: true }, global: { stubs, renderStubDefaultSlot: true } })
    await flushPromises()
    for (const id of ['save-watch', 'save-debt-hold', 'cloudify-section-debt', 'debt-hold-settings']) {
      expect(wrapper.find(`[data-testid="${id}"]`).exists()).toBe(false)
    }
    const switches = wrapper.findAll<HTMLInputElement>('input[data-testid^="notice-switch-"]')
    expect(switches).toHaveLength(9)
    expect(switches.every(node => node.attributes('disabled') !== undefined)).toBe(true)
    expect(wrapper.findAll('[data-testid="notice-row"] input[aria-label]').filter(node => node.attributes('type') !== 'checkbox'))
      .toHaveLength(13)
    expect(wrapper.find('button[data-testid="cloudify-section-connection"]').exists()).toBe(true)
    expect(wrapper.findAll('[data-testid^="order-notify-kind-"]').every(chip => chip.attributes('disabled') === 'true')).toBe(true)
  })

  it('previews unsaved account details and saves named profiles with a receipt choice', async () => {
    snapshot.settings.payment_profiles = [originalProfile]
    snapshot.settings.receipt_payment_profile_id = originalProfile.id
    const objectUrl = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:fixture-qr')
    const revokeUrl = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
    wrapper = mount(CloudifyOrderWatchCard, { props: { tenantId: 'tenant' }, global: { stubs, renderStubDefaultSlot: true } })
    await flushPromises()

    const original = wrapper.get('[data-testid="vietqr-profile"]')
    expect(original.text()).toContain('Thanh toán đơn hàng')
    await original.get('button[aria-expanded]').trigger('click')
    const account = original.get<HTMLInputElement>('input[aria-label="Số tài khoản hoặc bí danh"]')
    expect(account.element.value).toBe('00123456789')
    await account.setValue('001BBI')

    await original.get('[data-testid="preview-vietqr-profile"]').trigger('click')
    await flushPromises()
    expect(previews[0]).toEqual({ bankBin: '970436', accountNo: '001BBI', accountName: 'Công Ty Bình Minh', memo: '' })
    expect(objectUrl).toHaveBeenCalledOnce()
    expect(wrapper.get('img[alt="Mã VietQR xem trước"]').attributes('src')).toBe('blob:fixture-qr')
    expect(puts).toHaveLength(0)

    const preview = wrapper.get('[data-testid="vietqr-preview"]')
    await preview.get('input[aria-label="Số tiền mẫu (₫)"]').setValue('30000')
    await preview.get('input[aria-label="Nội dung mẫu"]').setValue('KH001')
    expect(wrapper.find('img[alt="Mã VietQR xem trước"]').exists()).toBe(false)
    expect(revokeUrl).toHaveBeenCalledWith('blob:fixture-qr')
    await preview.get('form').trigger('submit')
    await flushPromises()
    expect(previews[1]).toMatchObject({ amount: 30000, memo: 'KH001' })
    await preview.get('button[aria-label="Đóng xem trước VietQR"]').trigger('click')

    await wrapper.get('input[data-testid="notify-switch"]').setValue(true)
    await flushPromises()
    expect(puts[0]).toMatchObject({ notify_enabled: true })
    expect(puts[0]).not.toHaveProperty('payment_profiles')
    expect(account.element.value).toBe('001BBI')

    await wrapper.get('[data-testid="add-vietqr-profile"]').trigger('click')
    const fee = wrapper.findAll('[data-testid="vietqr-profile"]')[1]!
    await fee.get('input[aria-label="Tên mã"]').setValue('Phí vận chuyển')
    await fee.get('input[aria-label="Mô tả ngữ cảnh sử dụng"]').setValue('Dùng khi khách cần trả thêm phí vận chuyển.')
    await fee.get('input[aria-label="Mã BIN ngân hàng"]').setValue('970422')
    await fee.get('input[aria-label="Số tài khoản hoặc bí danh"]').setValue('123456789')
    await fee.get('input[aria-label="Tên chủ tài khoản"]').setValue('Công Ty Cầu Vồng')

    await wrapper.get('[data-testid="save-watch"]').trigger('click')
    await flushPromises()
    expect(puts[1]).toMatchObject({
      payment_profiles_revision: 'rev-1', receipt_payment_profile_id: originalProfile.id,
      payment_profiles: [
        { ...originalProfile, accountNo: '001BBI' },
        { name: 'Phí vận chuyển', description: 'Dùng khi khách cần trả thêm phí vận chuyển.', bankBin: '970422' },
      ],
    })
    expect(puts[1].payment_profiles[1].id).toBeTruthy()

    await original.get('[data-testid="remove-vietqr-profile"]').trigger('click')
    await wrapper.get('[data-testid="save-watch"]').trigger('click')
    await flushPromises()
    expect(puts[2]).toMatchObject({ receipt_payment_profile_id: '', payment_profiles: [{ name: 'Phí vận chuyển' }] })
  })

  it('saves a separate VietQR account for dropship shipping fees', async () => {
    const fee = { ...originalProfile, id: 'dropship-fee', name: 'Phí giao hàng chi hộ', accountNo: '2220022' }
    snapshot.settings.payment_profiles = [originalProfile, fee]
    snapshot.settings.receipt_payment_profile_id = originalProfile.id
    wrapper = mount(CloudifyOrderWatchCard, { props: { tenantId: 'tenant' }, global: { stubs, renderStubDefaultSlot: true } })
    await flushPromises()

    const purpose = wrapper.get('select[aria-label="Dùng cho phí giao hàng chi hộ (dropship)"]')
    expect(purpose.text()).toContain('Giống mã của phiếu xác nhận')
    expect(wrapper.find('[data-testid="dropship-profile-chip"]').exists()).toBe(false)
    await purpose.setValue('dropship-fee')
    expect(wrapper.findAll('[data-testid="vietqr-profile"]')[1]!.find('[data-testid="dropship-profile-chip"]').exists()).toBe(true)

    await wrapper.get('[data-testid="save-watch"]').trigger('click')
    await flushPromises()
    expect(puts[0]).toMatchObject({ receipt_payment_profile_id: originalProfile.id, dropship_payment_profile_id: 'dropship-fee' })

    await wrapper.findAll('[data-testid="vietqr-profile"]')[1]!.get('[data-testid="remove-vietqr-profile"]').trigger('click')
    await wrapper.get('[data-testid="save-watch"]').trigger('click')
    await flushPromises()
    expect(puts[1]).toMatchObject({ dropship_payment_profile_id: '', payment_profiles: [{ id: originalProfile.id }] })
  })

  it('preserves another editor’s profiles when saving unrelated settings', async () => {
    snapshot.settings.payment_profiles = [originalProfile]
    snapshot.settings.receipt_payment_profile_id = originalProfile.id
    wrapper = mount(CloudifyOrderWatchCard, { props: { tenantId: 'tenant' }, global: { stubs, renderStubDefaultSlot: true } })
    await flushPromises()
    await wrapper.get('input[aria-label="Chu kỳ quét (giây)"]').setValue('45')

    snapshot = payload()
    snapshot.settings.payment_profiles = [{ ...originalProfile, bankBin: '970422' }]
    snapshot.settings.receipt_payment_profile_id = originalProfile.id
    snapshot.settings.payment_profiles_revision = 'rev-2'
    streams[0]!.controller.enqueue(new TextEncoder().encode('event: cloudify_orders_updated\ndata: {}\n\n'))
    await flushPromises()

    await wrapper.get('[data-testid="save-watch"]').trigger('click')
    await flushPromises()
    expect(puts[0]).toMatchObject({ poll_seconds: 45 })
    expect(puts[0]).not.toHaveProperty('payment_profiles')
    expect(wrapper.get<HTMLInputElement>('input[aria-label="Mã BIN ngân hàng"]').element.value).toBe('970422')
  })

  it('updates from the scan event, preserves an edit, and resyncs after the stream reconnects', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    wrapper = mount(CloudifyOrderWatchCard, { props: { tenantId: 'tenant' }, global: { stubs, renderStubDefaultSlot: true } })
    await flushPromises()
    expect(streams).toHaveLength(1)
    const original = streams[0]!
    await wrapper.get('input[aria-label="Chu kỳ quét (giây)"]').setValue('45')

    snapshot = payload()
    snapshot.status.last_count = 16
    snapshot.status.last_error = 'Cloudify báo lỗi'
    snapshot.settings.poll_seconds = 60
    original.controller.enqueue(new TextEncoder().encode('event: cloudify_orders_updated\ndata: {}\n\n'))
    await flushPromises()
    expect(wrapper.get('[data-testid="watch-status"]').text()).toContain('16 đơn')
    expect(wrapper.get('[data-testid="watch-error"]').text()).toContain('Cloudify báo lỗi')

    original.controller.close()
    await flushPromises()
    snapshot = payload()
    snapshot.status.last_count = 21
    snapshot.settings.poll_seconds = 90
    await vi.advanceTimersByTimeAsync(1000)
    await flushPromises()
    expect(streams).toHaveLength(2)
    expect(wrapper.get('[data-testid="watch-status"]').text()).toContain('21 đơn')
    expect(wrapper.find('[data-testid="watch-error"]').exists()).toBe(false)

    await wrapper.get('[data-testid="save-watch"]').trigger('click')
    await flushPromises()
    expect(puts[0]).toMatchObject({ poll_seconds: 45 })
  })

  it('keeps the latest scan when a settings save returns an older snapshot', async () => {
    let finishSave!: (result: { data: ReturnType<typeof payload> }) => void
    saveResponse = new Promise(resolve => { finishSave = resolve })
    wrapper = mount(CloudifyOrderWatchCard, { props: { tenantId: 'tenant' }, global: { stubs, renderStubDefaultSlot: true } })
    await flushPromises()
    await wrapper.get('[data-testid="save-watch"]').trigger('click')

    snapshot = payload()
    snapshot.status.last_count = 23
    streams[0]!.controller.enqueue(new TextEncoder().encode('event: cloudify_orders_updated\ndata: {}\n\n'))
    await flushPromises()
    expect(wrapper.get('[data-testid="watch-status"]').text()).toContain('23 đơn')

    finishSave({ data: payload() })
    await flushPromises()
    expect(wrapper.get('[data-testid="watch-status"]').text()).toContain('23 đơn')
  })
})
