// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { defineComponent } from 'vue'
import HeldSendDialog from '../components/agent-memory/HeldSendDialog.vue'
import Dropship from '../views/Dropship.vue'

const mocks = vi.hoisted(() => ({ get: vi.fn(), patch: vi.fn(), post: vi.fn(), put: vi.fn(), role: 'member' }))
vi.mock('../api', () => ({ default: { get: mocks.get, patch: mocks.patch, post: mocks.post, put: mocks.put } }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ canEdit: () => true, tenantPerms: { role: mocks.role } }) }))
vi.mock('vue-router', () => ({ useRoute: () => ({ params: { tenantId: 'tenant-fixture' } }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key.startsWith('dropship_status_') ? 'status:' + key : key, locale: { value: 'vi' } }) }))

const SelectStub = defineComponent({
  props: { modelValue: String, label: String },
  emits: ['update:modelValue'],
  template: '<input :aria-label="label" :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)">',
})

const FieldStub = defineComponent({
  props: { modelValue: [String, Number], label: String, hint: String },
  emits: ['update:modelValue'],
  template: '<input :aria-label="label" :value="modelValue" :data-hint="hint" @input="$emit(\'update:modelValue\', $event.target.value)">',
})

const SwitchStub = defineComponent({
  props: { modelValue: Boolean, label: String },
  emits: ['update:modelValue'],
  template: '<input type="checkbox" :aria-label="label" :checked="modelValue" @change="$emit(\'update:modelValue\', $event.target.checked)">',
})

function mountDropship() {
  return shallowMount(Dropship, {
    global: {
      config: {
        warnHandler: (message) => {
          if (!message.startsWith('Failed to resolve component: v-')) throw new Error(message)
        },
      },
      renderStubDefaultSlot: true,
      stubs: {
        ShipmentCard: false,
        ShipmentDetail: false,
        ConnectionCard: false,
        BookingSummary: false,
        VAutocomplete: SelectStub,
        VCombobox: SelectStub,
        VTextField: FieldStub,
        VSwitch: SwitchStub,
        VDialog: defineComponent({ props: { modelValue: Boolean }, template: '<div v-if="modelValue"><slot /></div>' }),
        VBtn: defineComponent({ props: { disabled: Boolean }, template: '<button :disabled="disabled"><slot /></button>' }),
      },
    },
  })
}

afterEach(() => {
  mocks.role = 'member'
  vi.unstubAllGlobals()
  vi.clearAllMocks()
})

it('shows an inbound shipment on the existing SSE stream and assigns it by dealer code', async () => {
  const address = '/tenants/tenant-fixture/dropship'
  const incoming = {
    id: 'inbound-id', provider: 'ghn', origin: 'carrier', carrier_code: 'GHN-APP-100',
    carrier_status: 'ready_to_pick', state: 'created', debt_state: 'awaiting_identity',
  }
  let shipments: Record<string, unknown>[] = []
  mocks.get.mockImplementation(async (url: string) => {
    if (url === address + '/shipments') return { data: { shipments } }
    if (url === address + '/identity-options') {
      return { data: { groups: [{ id: 'crm-1', name: 'Đại lý thử', customer_codes: ['S148'] }] } }
    }
    return { data: { connections: [], groups: [] } }
  })
  mocks.patch.mockImplementation(async () => {
    const assigned = { ...incoming, assigned_at: '2026-12-13T03:00:00Z', customer_code: 'S148', debt_state: 'tracking_only' }
    shipments = [assigned]
    return { data: { shipment: assigned } }
  })
  let emitSignal!: (event: string) => void
  const body = new ReadableStream<Uint8Array>({
    start(controller) {
      emitSignal = (event) => controller.enqueue(new TextEncoder().encode(`event: ${event}\ndata: {}\n\n`))
    },
  })
  const fetchEvents = vi.fn().mockResolvedValue({ status: 200, ok: true, body })
  vi.stubGlobal('fetch', fetchEvents)
  const wrapper = mountDropship()
  try {
    await flushPromises()
    expect(fetchEvents).toHaveBeenCalledWith('/api/v1/tenants/tenant-fixture/events', expect.anything())
    expect(wrapper.text()).not.toContain(incoming.carrier_code)

    shipments = [incoming]
    emitSignal('dropship_shipments_updated')
    await flushPromises()
    expect(wrapper.text()).toContain(incoming.carrier_code)
    expect(wrapper.text()).toContain('dropship_status_awaiting_identity')
    await wrapper.findAll('button').find(button => button.text() === 'dropship_assign_identity')!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('dropship_accounting_disabled_tracking')
    expect(wrapper.find('input[aria-label="dropship_bill_shipping"]').exists()).toBe(false)
    // The create form has a customer code field too; the dialog's comes last.
    await wrapper.findAll('input[aria-label="dropship_customer_code"]').at(-1)!.setValue('S148')
    await wrapper.findAll('button').filter(button => button.text() === 'dropship_assign_identity').at(-1)!.trigger('click')
    await flushPromises()
    expect(mocks.patch).toHaveBeenCalledExactlyOnceWith(address + '/shipments/inbound-id/identity', {
      customer_code: 'S148', crm_group_id: '', order_code: '', bill_shipping: false,
    })
    expect(wrapper.text()).toContain('S148')
    expect(wrapper.text()).not.toContain('dropship_status_awaiting_identity')
  } finally {
    wrapper.unmount()
  }
})

it('links the Cloudify order from the carrier reference, fills its customer and starts billing', async () => {
  const address = '/tenants/tenant-fixture/dropship'
  const incoming = {
    id: 'goship-id', provider: 'goship', carrier_key: 'ghtk', origin: 'carrier', carrier_code: 'GS-100',
    carrier_reference: 'DHWS060343', carrier_status: '903', carrier_fee: 32000,
    state: 'created', debt_state: 'awaiting_identity',
  }
  mocks.get.mockImplementation(async (url: string) => {
    if (url === address + '/accounting') return { data: { enabled: true, branch_field: 'branch_id', branch_id: 12 } }
    if (url === address + '/shipments') return { data: { shipments: [incoming] } }
    if (url === address + '/identity-options') {
      return { data: { groups: [{ id: 'crm-1', name: 'Đại lý thử', customer_codes: ['S148'] }] } }
    }
    if (url === address + '/order-link') {
      return { data: { order: { order_code: 'DHWS060343', customer_code: 'S148', customer_name: 'Đại lý thử', cancelled: false, on_delivery_list: false } } }
    }
    return { data: { connections: [], groups: [] } }
  })
  mocks.patch.mockResolvedValue({ data: { shipment: { ...incoming, assigned_at: '2026-12-18T03:00:00Z', customer_code: 'S148' } } })
  vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})))
  const wrapper = mountDropship()
  try {
    await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === 'dropship_assign_identity')!.trigger('click')
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith(address + '/order-link', { params: { code: 'DHWS060343' } })
    expect(wrapper.get<HTMLInputElement>('input[aria-label="dropship_order_code"]').element.value).toBe('DHWS060343')
    expect(wrapper.findAll<HTMLInputElement>('input[aria-label="dropship_customer_code"]').at(-1)!.element.value).toBe('S148')
    expect(wrapper.find('[data-testid="identity-order-link"]').exists()).toBe(true)

    await wrapper.get('input[aria-label="dropship_bill_shipping"]').setValue(true)
    expect(wrapper.text()).toContain('dropship_bill_shipping_help')
    await wrapper.findAll('button').filter(button => button.text() === 'dropship_assign_identity').at(-1)!.trigger('click')
    await flushPromises()
    expect(mocks.patch).toHaveBeenCalledExactlyOnceWith(address + '/shipments/goship-id/identity', {
      customer_code: 'S148', crm_group_id: '', order_code: 'DHWS060343', bill_shipping: true,
    })
  } finally {
    wrapper.unmount()
  }
})

it('clears a carrier reference that is not a Cloudify order and keeps the dialog usable', async () => {
  const address = '/tenants/tenant-fixture/dropship'
  const incoming = {
    id: 'goship-id', provider: 'goship', origin: 'carrier', carrier_code: 'GS-200', carrier_reference: 'SHOP-REF-9',
    carrier_status: '900', state: 'created', debt_state: 'awaiting_identity',
  }
  mocks.get.mockImplementation(async (url: string) => {
    if (url === address + '/shipments') return { data: { shipments: [incoming] } }
    if (url === address + '/identity-options') return { data: { groups: [] } }
    if (url === address + '/order-link') {
      return Promise.reject({ response: { status: 404, data: { error: 'dropship_order_unknown' } } })
    }
    return { data: { connections: [], groups: [] } }
  })
  vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})))
  const wrapper = mountDropship()
  try {
    await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === 'dropship_assign_identity')!.trigger('click')
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>('input[aria-label="dropship_order_code"]').element.value).toBe('')
    await wrapper.findAll('input[aria-label="dropship_customer_code"]').at(-1)!.setValue('S200')
    const save = wrapper.findAll('button').filter(button => button.text() === 'dropship_assign_identity').at(-1)!
    expect(save.attributes('disabled')).toBeUndefined()
  } finally {
    wrapper.unmount()
  }
})

it.each(['qr_sent', 'qr_recipient_review'])('requires exact payment details from %s', async (debtState) => {
  mocks.role = 'owner'
  const shipment = {
    id: 'payment-fixture', provider: 'ghn', state: 'created', debt_state: debtState,
    debt_amount: 25000, payment_account_suffix: 'AB98',
  }
  mocks.get.mockImplementation(async (url: string) => ({
    data: url.endsWith('/shipments')
      ? { shipments: [shipment] }
      : url.endsWith('/accounting') ? { enabled: true, branch_field: 'branch_id', branch_id: 12 } : {},
  }))
  mocks.post.mockResolvedValue({ data: {} })
  vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})))
  const wrapper = mountDropship()

  try {
    await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === 'dropship_mark_paid')!.trigger('click')
    const account = wrapper.get('input[aria-label="dropship_payment_account_suffix"]')
    const amount = wrapper.get<HTMLInputElement>('input[aria-label="dropship_payment_amount"]')
    const date = wrapper.get<HTMLInputElement>('input[aria-label="dropship_payment_date"]')
    const confirm = wrapper.findAll('button').filter(button => button.text() === 'dropship_mark_paid').at(-1)!

    expect(account.attributes('data-hint')).toBe('dropship_payment_account_suffix_hint')
    expect(wrapper.html()).not.toContain(shipment.payment_account_suffix)
    expect(amount.element.value).toBe('')
    expect(date.element.value).toBe('')

    await wrapper.get('input[aria-label="dropship_payment_ref"]').setValue('TX-100')
    await account.setValue('ab98')
    expect(confirm.attributes('disabled')).toBeDefined()
    await amount.setValue('25000')
    expect(confirm.attributes('disabled')).toBeDefined()
    await date.setValue('2020-01-04')
    await confirm.trigger('click')
    expect(mocks.post).toHaveBeenCalledExactlyOnceWith('/tenants/tenant-fixture/dropship/shipments/payment-fixture/paid', {
      payment_ref: 'TX-100', payment_account_suffix: 'AB98', amount: 25000, payment_date: '2020-01-04',
    })
  } finally {
    wrapper.unmount()
  }
})

it('sends a VietQR the AI held only after a person confirms', async () => {
  mocks.role = 'owner'
  const shipment = { id: 'held-fixture', provider: 'ghn', state: 'created', debt_state: 'qr_held', debt_amount: 25000, customer_code: 'S084' }
  mocks.get.mockImplementation(async (url: string) => ({
    data: url.endsWith('/shipments')
      ? { shipments: [shipment] }
      : url.endsWith('/accounting') ? { enabled: true, branch_field: 'branch_id', branch_id: 12 } : {},
  }))
  mocks.post.mockResolvedValue({ data: {} })
  vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})))
  const wrapper = mountDropship()

  try {
    await flushPromises()
    await wrapper.get('.shipment-card').trigger('click')
    await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === 'dropship_send_held_qr')!.trigger('click')
    expect(mocks.post).not.toHaveBeenCalled()
    const question = wrapper.getComponent(HeldSendDialog)
    expect(question.props('modelValue')).toBe(true)
    question.vm.$emit('send')
    await flushPromises()
    expect(question.props('modelValue')).toBe(false)
    expect(mocks.post).toHaveBeenCalledExactlyOnceWith('/tenants/tenant-fixture/dropship/shipments/held-fixture/accounting/refresh')
  } finally {
    wrapper.unmount()
  }
})

it('uses the saved carrier mode for booking until the connection edit is saved', async () => {
  mocks.role = 'owner'
  let savedSandbox = false
  mocks.get.mockImplementation(async (url: string) => ({
    data: url.endsWith('/connections')
      ? { connections: [{ provider: 'ghn', available: true, configured: true, enabled: true, sandbox: savedSandbox, shop_id: '123' }] }
      : {},
  }))
  mocks.put.mockImplementation(async (_path: string, payload: { sandbox: boolean }) => {
    savedSandbox = payload.sandbox
    return { data: {} }
  })
  vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})))
  const wrapper = mountDropship()

  try {
    await flushPromises()
    expect(wrapper.text()).not.toContain('dropship_sandbox_hint')
    await wrapper.get('input[aria-label="dropship_sandbox"]').setValue(true)
    await wrapper.get('input[aria-label="dropship_webhook_secret"]').setValue('test-only-callback-key-123')
    expect(wrapper.text()).not.toContain('dropship_sandbox_hint')
    // The switch sits in the folded details: the card still says what Save sends.
    const card = wrapper.get('.connection-card')
    expect(card.get('[data-testid="connection-details-toggle"]').attributes('aria-expanded')).toBe('false')
    expect(card.get('.connection-card__toggle-hint').text()).toBe('dropship_connection_on_sandbox · dropship_unsaved')
    expect(card.text()).toContain('dropship_environment_sandbox')
    expect(card.text()).toContain('dropship_save_to_apply')

    await wrapper.findAll('button').find(button => button.text() === 'dropship_save_connection')!.trigger('click')
    await flushPromises()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-fixture/dropship/connections/ghn', expect.objectContaining({
      sandbox: true, webhook_secret: 'test-only-callback-key-123',
    }))
    expect(wrapper.text()).toContain('dropship_sandbox_hint')
  } finally {
    wrapper.unmount()
  }
})
