// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { defineComponent } from 'vue'
import Dropship from '../views/Dropship.vue'

const mocks = vi.hoisted(() => ({ get: vi.fn(), patch: vi.fn() }))
vi.mock('../api', () => ({ default: { get: mocks.get, patch: mocks.patch } }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ canEdit: () => true, tenantPerms: { role: 'member' } }) }))
vi.mock('vue-router', () => ({ useRoute: () => ({ params: { tenantId: 'tenant-fixture' } }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key.startsWith('dropship_status_') ? 'status:' + key : key, locale: { value: 'vi' } }) }))

const SelectStub = defineComponent({
  props: { modelValue: String, label: String },
  emits: ['update:modelValue'],
  template: '<input :aria-label="label" :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)">',
})

afterEach(() => {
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
  const wrapper = shallowMount(Dropship, {
    global: {
      config: {
        warnHandler: (message) => {
          if (!message.startsWith('Failed to resolve component: v-')) throw new Error(message)
        },
      },
      renderStubDefaultSlot: true,
      stubs: {
        VAutocomplete: SelectStub,
        VDialog: defineComponent({ props: { modelValue: Boolean }, template: '<div v-if="modelValue"><slot /></div>' }),
        VBtn: defineComponent({ props: { disabled: Boolean }, template: '<button :disabled="disabled"><slot /></button>' }),
      },
    },
  })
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
    await wrapper.get('input[aria-label="dropship_customer_code"]').setValue('S148')
    await wrapper.findAll('button').filter(button => button.text() === 'dropship_assign_identity').at(-1)!.trigger('click')
    await flushPromises()
    expect(mocks.patch).toHaveBeenCalledExactlyOnceWith(address + '/shipments/inbound-id/identity', {
      customer_code: 'S148', crm_group_id: '', bill_shipping: false,
    })
    expect(wrapper.text()).toContain('S148')
    expect(wrapper.text()).not.toContain('dropship_status_awaiting_identity')
  } finally {
    wrapper.unmount()
  }
})
