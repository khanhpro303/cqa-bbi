// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { defineComponent } from 'vue'
import Dropship from '../views/Dropship.vue'
import { catalogFixture } from './dropship-catalog.fixture'

const mocks = vi.hoisted(() => ({ get: vi.fn(), patch: vi.fn(), post: vi.fn(), put: vi.fn(), role: 'owner' }))
vi.mock('../api', () => ({ default: { get: mocks.get, patch: mocks.patch, post: mocks.post, put: mocks.put } }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ canEdit: () => true, tenantPerms: { role: mocks.role } }) }))
vi.mock('vue-router', () => ({ useRoute: () => ({ params: { tenantId: 'tenant-fixture' } }) }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string, values?: Record<string, unknown>) => values ? `${key}:${JSON.stringify(values)}` : key, locale: { value: 'vi' } }),
}))

const InputStub = defineComponent({
  props: { modelValue: [String, Number], label: String, hint: String, disabled: Boolean },
  emits: ['update:modelValue'],
  template: '<input :aria-label="label" :value="modelValue" :data-hint="hint" :disabled="disabled" @input="$emit(\'update:modelValue\', $event.target.value)">',
})

const ToggleStub = defineComponent({
  props: { modelValue: Boolean },
  emits: ['update:modelValue'],
  template: '<div role="group" :data-value="String(modelValue)"><slot /></div>',
})

const SwitchStub = defineComponent({
  props: { modelValue: Boolean, label: String },
  emits: ['update:modelValue'],
  template: '<input type="checkbox" :aria-label="label" :checked="modelValue" @change="$emit(\'update:modelValue\', $event.target.checked)">',
})

const address = '/tenants/tenant-fixture/dropship'
const provinces = [{ code: '100', name: 'Hà Nội' }, { code: '700', name: 'TP Hồ Chí Minh' }]
const wards: Record<string, { code: string; name: string }[]> = {
  100: [{ code: '10010', name: 'Phường Ba Đình' }],
  700: [{ code: '70010', name: 'Phường Sài Gòn' }],
}
const quotes = [
  { id: 'cmF0ZS1naG4=', carrier: 'ghn', carrier_name: 'Giao Hàng Nhanh', service: 'Nhanh', expected: '2 ngày', fee: 21000, own_account: false, success_rate: 92.5 },
  { id: 'cmF0ZS1qbnQ=', carrier: 'jnt', carrier_name: 'J&T Express', service: 'Chuẩn', expected: '3 ngày', fee: 25000, own_account: true },
]

function mountPage(attachTo?: HTMLElement) {
  return shallowMount(Dropship, {
    attachTo,
    global: {
      config: {
        warnHandler: (message) => {
          if (!message.startsWith('Failed to resolve component: v-')) throw new Error(message)
        },
      },
      renderStubDefaultSlot: true,
      stubs: {
        LocationPicker: false,
        QuotePicker: false,
        BookingSection: false,
        BookingSummary: false,
        AccountingSettingsCard: false,
        CarrierLogo: true,
        VTextField: InputStub,
        VCombobox: InputStub,
        VAutocomplete: InputStub,
        VSelect: InputStub,
        VBtnToggle: ToggleStub,
        VSwitch: SwitchStub,
        VForm: defineComponent({
          setup(_, { expose }) {
            expose({ validate: async () => ({ valid: true }) })
          },
          template: '<form @submit.prevent="$emit(\'submit\', $event)"><slot /></form>',
        }),
        VBtn: defineComponent({ props: { disabled: Boolean, type: String }, template: '<button :type="type || \'button\'" :disabled="disabled"><slot /></button>' }),
      },
    },
  })
}

function serve(groups: unknown[], environments?: boolean[]) {
  // The live update stream stays silent in these tests.
  vi.stubGlobal('fetch', vi.fn(() => new Promise(() => undefined)))
  mocks.get.mockImplementation(async (url: string, options?: { params?: Record<string, unknown> }) => {
    if (url === address + '/catalog') return { data: catalogFixture }
    if (url === address + '/connections') {
      // The latest saved environment is sandbox; production is on too.
      const sandbox = !!environments?.includes(true)
      return { data: { connections: [{ provider: 'goship', available: true, configured: true, enabled: true, sandbox, shop_id: '', booking_environments: environments }] } }
    }
    if (url === address + '/accounting') return { data: { enabled: false } }
    if (url === address + '/groups') return { data: { groups } }
    if (url === address + '/shipments') return { data: { shipments: [] } }
    if (url === address + '/locations/goship') {
      const parent = String(options?.params?.parent || '')
      return { data: { locations: parent ? wards[parent] || [] : provinces } }
    }
    return { data: {} }
  })
}

afterEach(() => {
  mocks.role = 'owner'
  vi.unstubAllGlobals()
  vi.clearAllMocks()
  localStorage.clear()
})

async function fill(wrapper: ReturnType<typeof mountPage>, label: string, value: string, index = 0) {
  const inputs = wrapper.findAll(`input[aria-label="${label}"]`)
  await inputs[index].setValue(value)
  await flushPromises()
}

it('books through Goship from a picked quote, with a customer code and no group', async () => {
  serve([{ id: 'grp-1', name: 'Nhóm đại lý A', surface: 'personal_zalo_import', customer_codes: ['S100'], debt_ready: true }])
  mocks.post.mockImplementation(async (url: string) => {
    if (url === address + '/quotes/goship') return { data: { quotes } }
    if (url === address + '/shipments') return { data: { shipment: { id: 'new-1', state: 'created', provider: 'goship' } } }
    return { data: {} }
  })
  const wrapper = mountPage()
  await flushPromises()
  // A code that no group serves: the shipment is still bookable.
  await fill(wrapper, 'dropship_customer_code', 'S999')
  const groupInput = wrapper.get('input[aria-label="dropship_notice_group"]')
  expect(groupInput.attributes('data-hint')).toBe('dropship_notice_group_none')
  expect(groupInput.attributes('disabled')).toBeDefined()

  await fill(wrapper, 'dropship_order_ref', 'SO-1')
  await fill(wrapper, 'dropship_recipient_name', 'Trần B')
  await fill(wrapper, 'dropship_phone', '0912121212', 0)
  await fill(wrapper, 'dropship_address', '51 Lê Đại Hành', 0)
  await fill(wrapper, 'dropship_description', 'Áo')
  await fill(wrapper, 'dropship_sender_name', 'Shop A')
  await fill(wrapper, 'dropship_phone', '0913131313', 1)
  await fill(wrapper, 'dropship_address', '195 Thạch Bàn', 1)
  // Recipient picker first, sender picker second.
  await fill(wrapper, 'dropship_province', '700', 0)
  await fill(wrapper, 'dropship_ward', '70010', 0)
  await fill(wrapper, 'dropship_province', '100', 1)
  await fill(wrapper, 'dropship_ward', '10010', 1)
  expect(mocks.get).toHaveBeenCalledWith(address + '/locations/goship', { params: { sandbox: false, parent: '700' } })

  const submit = () => wrapper.findAll('button').find(button => button.text() === 'dropship_submit')!
  expect(submit().attributes('disabled')).toBeDefined()
  await wrapper.findAll('button').find(button => button.text() === 'dropship_quotes_get')!.trigger('click')
  await flushPromises()
  expect(mocks.post).toHaveBeenCalledWith(address + '/quotes/goship', {
    sandbox: false,
    sender: { province: 'Hà Nội', province_code: '100', ward: 'Phường Ba Đình', ward_code: '10010' },
    recipient: { province: 'TP Hồ Chí Minh', province_code: '700', ward: 'Phường Sài Gòn', ward_code: '70010' },
    parcel: { weight_grams: 500, length_cm: 20, width_cm: 15, height_cm: 10, declared_value: 0 },
  })
  const rows = wrapper.findAll('[role="radio"]')
  expect(rows).toHaveLength(2)
  expect(rows[0].text()).toContain('dropship_quote_cheapest')
  expect(rows[1].text()).toContain('dropship_quote_own_account')
  await rows[1].trigger('click')
  await flushPromises()
  expect(submit().attributes('disabled')).toBeUndefined()

  await wrapper.get('form').trigger('submit')
  await flushPromises()
  const [, body] = mocks.post.mock.calls.find(([url]) => url === address + '/shipments')!
  expect(body).toMatchObject({
    provider: 'goship', sandbox: false, expected_accounting: false, customer_code: 'S999', crm_group_id: '', quote: 'cmF0ZS1qbnQ=',
    recipient: { province: 'TP Hồ Chí Minh', province_code: '700', ward: 'Phường Sài Gòn', ward_code: '70010' },
    sender: { name: 'Shop A', province_code: '100', ward_code: '10010' },
  })
  expect(body.recipient.district_code).toBeUndefined()
  // The pickup address is remembered for the next booking.
  expect(JSON.parse(localStorage.getItem('cqa.dropship.sender.tenant-fixture.goship.live') || '{}')).toMatchObject({ name: 'Shop A', ward_code: '10010' })
  wrapper.unmount()
})

it('sums the order up beside the numbered steps and jumps to a missing one', async () => {
  serve([])
  mocks.post.mockImplementation(async (url: string) => url === address + '/quotes/goship' ? { data: { quotes } } : { data: {} })
  const scroll = vi.fn()
  const scrollIntoView = Element.prototype.scrollIntoView
  Element.prototype.scrollIntoView = scroll
  const wrapper = mountPage(document.body)
  try {
    await flushPromises()
    const summary = () => wrapper.get('[data-testid="booking-summary"]')
    expect(['order', 'recipient', 'parcel', 'sender', 'quote'].map(key => wrapper.find(`#booking-step-${key}`).exists())).toEqual([true, true, true, true, true])
    expect(summary().text()).toContain('dropship_summary_progress:{"done":0,"total":5}')
    expect(summary().text()).toContain('dropship_summary_quote_pending')
    const jumps = summary().findAll('.booking-summary__jump')
    expect(jumps.map(jump => jump.text())).toEqual(['1dropship_booking_step_order', '2dropship_recipient', '3dropship_parcel', '4dropship_sender', '5dropship_quotes_title'])
    // A missing step is one click away: its section scrolls in and its first field takes focus.
    await jumps[1].trigger('click')
    expect(scroll).toHaveBeenCalledOnce()
    expect(document.activeElement?.getAttribute('aria-label')).toBe('dropship_recipient_name')
    // With nothing to type in yet (no quotes), the step itself takes focus.
    await jumps[4].trigger('click')
    expect(document.activeElement?.id).toBe('booking-step-quote')

    await fill(wrapper, 'dropship_customer_code', 'S1')
    await fill(wrapper, 'dropship_order_ref', 'SO-7')
    await fill(wrapper, 'dropship_recipient_name', 'Trần B')
    await fill(wrapper, 'dropship_phone', '0912121212', 0)
    await fill(wrapper, 'dropship_address', '51 Lê Đại Hành', 0)
    await fill(wrapper, 'dropship_description', 'Áo')
    await fill(wrapper, 'dropship_declared_value', '200000')
    await fill(wrapper, 'dropship_sender_name', 'Shop A')
    await fill(wrapper, 'dropship_phone', '0913131313', 1)
    await fill(wrapper, 'dropship_address', '195 Thạch Bàn', 1)
    await fill(wrapper, 'dropship_province', '700', 0)
    await fill(wrapper, 'dropship_ward', '70010', 0)
    await fill(wrapper, 'dropship_province', '100', 1)
    await fill(wrapper, 'dropship_ward', '10010', 1)
    expect(summary().text()).toContain('dropship_summary_progress:{"done":4,"total":5}')
    expect(summary().text()).toContain('TP Hồ Chí Minh')
    expect(summary().text()).toContain('Trần B · 0912121212')

    await wrapper.findAll('button').find(button => button.text() === 'dropship_quotes_get')!.trigger('click')
    await flushPromises()
    await wrapper.findAll('[role="radio"]')[1].trigger('click')
    await flushPromises()
    expect(summary().text()).toContain('dropship_summary_progress:{"done":5,"total":5}')
    expect(summary().text()).toContain('dropship_summary_ready')
    expect(summary().text()).not.toContain('dropship_summary_quote_pending')
    expect(summary().get('.booking-summary__fee').text()).toMatch(/25\.000/)
    // The submit lives in the summary and still submits the one form.
    const submit = summary().findAll('button').find(button => button.text() === 'dropship_submit')!
    expect(submit.attributes('type')).toBe('submit')
    expect(submit.element.closest('form')?.classList.contains('booking-layout')).toBe(true)
  } finally {
    wrapper.unmount()
    Element.prototype.scrollIntoView = scrollIntoView
  }
})

it('offers the groups of a code on any surface and picks the only one', async () => {
  serve([
    { id: 'grp-oa', name: 'Nhóm OA', surface: 'zalo_oa', customer_codes: ['S100', 'S200'], debt_ready: false },
    { id: 'grp-pz', name: 'Nhóm cá nhân', surface: 'personal_zalo_import', customer_codes: ['S300'], debt_ready: true },
  ])
  const wrapper = mountPage()
  await flushPromises()
  await fill(wrapper, 'dropship_customer_code', 'S300')
  const group = wrapper.get('input[aria-label="dropship_notice_group"]')
  expect((group.element as HTMLInputElement).value).toBe('grp-pz')
  expect(group.attributes('data-hint')).toBe('dropship_notice_group_hint')
  await fill(wrapper, 'dropship_customer_code', 'S100')
  expect((wrapper.get('input[aria-label="dropship_notice_group"]').element as HTMLInputElement).value).toBe('grp-oa')
  wrapper.unmount()
})

it('books in production by default when both environments are on, and lets staff switch', async () => {
  serve([], [false, true])
  const wrapper = mountPage()
  await flushPromises()
  const toggle = wrapper.findComponent(ToggleStub)
  expect(toggle.exists()).toBe(true)
  expect(toggle.attributes('data-value')).toBe('false')
  expect(wrapper.text()).not.toContain('dropship_sandbox_hint')
  toggle.vm.$emit('update:modelValue', true)
  await flushPromises()
  expect(wrapper.findComponent(ToggleStub).attributes('data-value')).toBe('true')
  expect(mocks.get).toHaveBeenCalledWith(address + '/locations/goship', { params: { sandbox: true } })
  expect(wrapper.text()).toContain('dropship_sandbox_hint')
  wrapper.unmount()
})

it('does not pick a group its surface cannot reach yet, and says why', async () => {
  serve([{ id: 'grp-off', name: 'Nhóm cá nhân', surface: 'personal_zalo_import', customer_codes: ['S300'], debt_ready: true, ready: false }])
  const wrapper = mountPage()
  await flushPromises()
  expect(wrapper.findComponent(ToggleStub).exists()).toBe(false)
  await fill(wrapper, 'dropship_customer_code', 'S300')
  const group = wrapper.get('input[aria-label="dropship_notice_group"]')
  expect((group.element as HTMLInputElement).value).toBe('')
  expect(group.attributes('disabled')).toBeUndefined()
  await group.setValue('grp-off')
  await flushPromises()
  expect(wrapper.get('input[aria-label="dropship_notice_group"]').attributes('data-hint')).toBe('dropship_group_not_ready')
  wrapper.unmount()
})

it('shows the standard connection notice when no booking environment is available', async () => {
  serve([], [])
  const wrapper = mountPage()
  await flushPromises()
  expect(wrapper.text()).toContain('dropship_no_provider')
  wrapper.unmount()
})

it('saves accounting per company and retains its branch while disabled', async () => {
  serve([])
  let saved = { enabled: false, branch_field: '', branch_id: 0 }
  const baseGet = mocks.get.getMockImplementation()!
  mocks.get.mockImplementation(async (url: string, options?: { params?: Record<string, unknown> }) => {
    if (url === address + '/accounting') return { data: saved }
    return baseGet(url, options)
  })
  mocks.put.mockImplementation(async (_url: string, payload: typeof saved) => {
    saved = { ...payload }
    return { data: { success: true } }
  })
  const wrapper = mountPage()
  await flushPromises()
  expect(wrapper.text()).toContain('dropship_accounting_settings')
  const save = wrapper.findAll('button').find(button => button.text() === 'save')!
  await wrapper.get('input[aria-label="dropship_accounting_enabled"]').setValue(true)
  await fill(wrapper, 'dropship_accounting_branch_field', ' branch_id ')
  await fill(wrapper, 'dropship_accounting_branch_id', '1.5')
  await save.trigger('click')
  expect(mocks.put).not.toHaveBeenCalled()
  await fill(wrapper, 'dropship_accounting_branch_id', '12')
  expect(wrapper.text()).toContain('dropship_accounting_paused_help')
  await save.trigger('click')
  await flushPromises()
  expect(mocks.put).toHaveBeenCalledWith(address + '/accounting', {
    enabled: true, branch_field: 'branch_id', branch_id: 12,
  })
  expect(wrapper.text()).toContain('dropship_policy_title')
  await fill(wrapper, 'dropship_accounting_branch_field', 'unsaved')
  await wrapper.get('input[aria-label="dropship_accounting_enabled"]').setValue(false)
  await save.trigger('click')
  await flushPromises()
  expect(mocks.put).toHaveBeenCalledWith(address + '/accounting', {
    enabled: false,
    branch_field: 'branch_id',
    branch_id: 12,
  })
  expect(wrapper.text()).toContain('dropship_accounting_paused_help')
  wrapper.unmount()
})

it('locks accounting settings when their tenant value cannot be loaded', async () => {
  serve([])
  mocks.get.mockImplementation(async (url: string) => {
    if (url === address + '/accounting') throw new Error('offline')
    if (url === address + '/catalog') return { data: catalogFixture }
    if (url === address + '/connections') return { data: { connections: [] } }
    if (url === address + '/groups') return { data: { groups: [] } }
    if (url === address + '/shipments') return { data: { shipments: [] } }
    return { data: {} }
  })
  const wrapper = mountPage()
  await flushPromises()
  expect(wrapper.text()).toContain('dropship_accounting_settings_load_error')
  expect(wrapper.get('input[aria-label="dropship_accounting_enabled"]').attributes('disabled')).toBeDefined()
  const save = wrapper.findAll('button').find(button => button.text() === 'save')!
  expect(save.attributes('disabled')).toBeDefined()
  await save.trigger('click')
  expect(mocks.put).not.toHaveBeenCalled()
  wrapper.unmount()
})

it('accepts the enabled-only accounting view returned to order staff', async () => {
  mocks.role = 'member'
  serve([], [false])
  const baseGet = mocks.get.getMockImplementation()!
  mocks.get.mockImplementation(async (url: string, options?: { params?: Record<string, unknown> }) => {
    if (url === address + '/accounting') return { data: { enabled: true } }
    return baseGet(url, options)
  })
  const wrapper = mountPage()
  await flushPromises()
  expect(wrapper.text()).toContain('dropship_policy_title')
  expect(wrapper.text()).not.toContain('dropship_accounting_settings_load_error')
  expect(wrapper.text()).not.toContain('dropship_no_provider')
  wrapper.unmount()
})

it('lets an admin turn off an incomplete legacy accounting setting', async () => {
  serve([])
  let enabled = true
  mocks.get.mockImplementation(async (url: string) => {
    if (url === address + '/accounting') return { data: { enabled, branch_field: '', branch_id: 0 } }
    if (url === address + '/catalog') return { data: catalogFixture }
    if (url === address + '/connections') return { data: { connections: [] } }
    if (url === address + '/groups') return { data: { groups: [] } }
    if (url === address + '/shipments') return { data: { shipments: [] } }
    return { data: {} }
  })
  mocks.put.mockImplementation(async () => {
    enabled = false
    return { data: { success: true } }
  })
  const wrapper = mountPage()
  await flushPromises()
  expect(wrapper.text()).not.toContain('dropship_accounting_settings_load_error')
  await wrapper.get('input[aria-label="dropship_accounting_enabled"]').setValue(false)
  await wrapper.findAll('button').find(button => button.text() === 'save')!.trigger('click')
  await flushPromises()
  expect(mocks.put).toHaveBeenCalledWith(address + '/accounting', {
    enabled: false, branch_field: '', branch_id: 0,
  })
  wrapper.unmount()
})

it('shows the carrier reason when a booking is refused', async () => {
  serve([])
  mocks.post.mockImplementation(async (url: string) => {
    if (url === address + '/quotes/goship') return { data: { quotes } }
    if (url === address + '/shipments') {
      return { data: { shipment: { id: 'r-1', state: 'rejected', provider: 'goship', details: { rejection_reason: 'Goship: Sai số điện thoại' } } } }
    }
    return { data: {} }
  })
  const wrapper = mountPage()
  await flushPromises()
  await fill(wrapper, 'dropship_customer_code', 'S1')
  await fill(wrapper, 'dropship_province', '700', 0)
  await fill(wrapper, 'dropship_ward', '70010', 0)
  await fill(wrapper, 'dropship_province', '100', 1)
  await fill(wrapper, 'dropship_ward', '10010', 1)
  await wrapper.findAll('button').find(button => button.text() === 'dropship_quotes_get')!.trigger('click')
  await flushPromises()
  await wrapper.findAll('[role="radio"]')[0].trigger('click')
  await flushPromises()
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(wrapper.text()).toContain('dropship_rejected_hint Goship: Sai số điện thoại')
  wrapper.unmount()
})
