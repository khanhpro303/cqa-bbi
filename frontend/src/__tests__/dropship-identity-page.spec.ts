// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { defineComponent } from 'vue'
import Dropship from '../views/Dropship.vue'
import { catalogFixture } from './dropship-catalog.fixture'

const mocks = vi.hoisted(() => ({ get: vi.fn(), patch: vi.fn(), post: vi.fn(), put: vi.fn() }))
vi.mock('../api', () => ({ default: { get: mocks.get, patch: mocks.patch, post: mocks.post, put: mocks.put } }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ canEdit: () => true, tenantPerms: { role: 'owner' } }) }))
vi.mock('vue-router', () => ({ useRoute: () => ({ params: { tenantId: 'tenant-fixture' }, query: {} }) }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string, values?: Record<string, unknown>) => values ? `${key}:${JSON.stringify(values)}` : key, locale: { value: 'vi' } }),
}))

const InputStub = defineComponent({
  props: { modelValue: [String, Number], label: String },
  emits: ['update:modelValue'],
  template: '<input :aria-label="label" :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)">',
})

const address = '/tenants/tenant-fixture/dropship'
const now = '2026-12-21T03:00:00Z'
const auto = {
  id: 'ship-auto', provider: 'goship', origin: 'carrier', assigned_at: now, customer_code: 'KH1', crm_group_id: 'g1', group_name: 'Nhóm KH1',
  assigned_via: 'auto', replaceable: true, carrier_code: 'GSAUTO', display_code: 'GHNAUTO', phase: 'in_transit', state: 'created', debt_state: 'tracking_only',
}
const booked = {
  id: 'ship-cqa', provider: 'goship', origin: 'cqa', customer_code: 'KH3', crm_group_id: '', created_by_name: 'Alice',
  carrier_code: 'GSCQA', display_code: 'GHNCQA', phase: 'in_transit', state: 'created', debt_state: 'tracking_only',
}

function mountPage() {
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
        VTextField: InputStub,
        VAutocomplete: InputStub,
        VCombobox: InputStub,
        VDialog: defineComponent({ props: { modelValue: Boolean }, template: '<div v-if="modelValue" class="dialog"><slot /></div>' }),
        VBtn: defineComponent({ props: { disabled: Boolean }, template: '<button :disabled="disabled"><slot /></button>' }),
      },
    },
  })
}

afterEach(() => {
  window.history.replaceState(null, '', '/')
  vi.unstubAllGlobals()
  vi.clearAllMocks()
})

it('shows who is behind each parcel and filters the list on the server', async () => {
  mocks.get.mockImplementation(async (url: string) => {
    if (url === address + '/catalog') return { data: catalogFixture }
    if (url === address + '/shipments') return { data: { shipments: [auto, booked] } }
    if (url === address + '/shipment-filters') {
      return { data: { filters: { customers: [{ value: '-', label: '', count: 2 }, { value: 'KH1', label: 'KH1', count: 1 }], groups: [], staff: [] } } }
    }
    return { data: {} }
  })
  vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})))
  const wrapper = mountPage()
  try {
    await flushPromises()
    const cards = wrapper.findAll('.shipment-card')
    const autoCard = cards.find(card => card.text().includes('GHNAUTO'))!
    expect(autoCard.get('[data-testid="shipment-group"]').text()).toBe('Nhóm KH1')
    expect(autoCard.get('[data-testid="shipment-assigned-via"]').text()).toBe('dropship_assigned_via_auto')
    const bookedCard = cards.find(card => card.text().includes('GHNCQA'))!
    expect(bookedCard.get('[data-testid="shipment-staff"]').text()).toContain('Alice')
    expect(bookedCard.get('[data-testid="shipment-no-group"]').text()).toBe('dropship_no_notice_group')

    const customer = wrapper.get('[data-testid="filter-customer"]')
    await customer.trigger('focus')
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith(address + '/shipment-filters')
    await customer.setValue('-')
    await flushPromises()
    expect(mocks.get).toHaveBeenLastCalledWith(address + '/shipments', { params: { customer: '-' } })
  } finally {
    wrapper.unmount()
  }
})

it('fixes a wrong assignment from the detail sheet', async () => {
  mocks.get.mockImplementation(async (url: string) => {
    if (url === address + '/catalog') return { data: catalogFixture }
    if (url === address + '/shipments') return { data: { shipments: [auto] } }
    if (url === address + '/identity-options') {
      return { data: { groups: [{ id: 'g1', name: 'Nhóm KH1', customer_codes: ['KH1'] }, { id: 'g2', name: 'Nhóm KH2', customer_codes: ['KH2'] }] } }
    }
    if (url.endsWith('/events')) return { data: { events: [] } }
    return { data: {} }
  })
  mocks.put.mockImplementation(async () => ({ data: { shipment: { ...auto, customer_code: 'KH2', crm_group_id: 'g2', group_name: 'Nhóm KH2', assigned_via: '' } } }))
  vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})))
  const wrapper = mountPage()
  try {
    await flushPromises()
    await wrapper.get('.shipment-card').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="replace-identity"]').trigger('click')
    await flushPromises()
    const dialog = wrapper.get('.dialog')
    expect(dialog.find('[data-testid="identity-replace-help"]').exists()).toBe(true)
    const save = () => dialog.findAll('button').filter(button => button.text() === 'dropship_replace_identity').at(-1)!
    // Nothing changed yet: nothing to save.
    expect(save().attributes('disabled')).toBeDefined()
    await dialog.get('input[aria-label="dropship_customer_code"]').setValue('KH2')
    await flushPromises()
    await save().trigger('click')
    await flushPromises()
    expect(mocks.put).toHaveBeenCalledExactlyOnceWith(address + '/shipments/ship-auto/identity', {
      customer_code: 'KH2', crm_group_id: '', order_code: '', bill_shipping: false,
    })
    expect(mocks.patch).not.toHaveBeenCalled()
    expect(wrapper.get('.shipment-card').text()).toContain('Nhóm KH2')
  } finally {
    wrapper.unmount()
  }
})

it('opens the booking form filled from the staff assistant link and drops the draft from the address', async () => {
  const draft = { customer_code: 'KH1', order_reference: 'DH000016', recipient: { name: 'Chị Lan', phone: '0901234567', province: 'Hồ Chí Minh', ward: 'Bến Thành' },
    parcel: { description: 'Mũ bảo hiểm', weight_grams: 800 } }
  const bytes = new TextEncoder().encode(JSON.stringify(draft))
  const encoded = btoa(String.fromCharCode(...bytes)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
  window.history.replaceState(null, '', `/tenant-fixture/dropship?tab=create#draft=${encoded}`)
  mocks.get.mockImplementation(async (url: string) => {
    if (url === address + '/catalog') return { data: catalogFixture }
    if (url === address + '/connections') {
      return { data: { connections: [{ provider: 'goship', available: true, configured: true, enabled: true, sandbox: false, booking_environments: [false] }] } }
    }
    if (url === address + '/groups') return { data: { groups: [{ id: 'g1', name: 'Nhóm KH1', customer_codes: ['KH1'], ready: true }] } }
    return { data: {} }
  })
  vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})))
  const wrapper = mountPage()
  try {
    await flushPromises()
    await flushPromises()
    expect(window.location.hash).toBe('')
    const value = (label: string) => (wrapper.get(`input[aria-label="${label}"]`).element as HTMLInputElement).value
    expect(value('dropship_recipient_name')).toBe('Chị Lan')
    expect(value('dropship_phone')).toBe('0901234567')
    expect(value('dropship_order_ref')).toBe('DH000016')
    expect(value('dropship_description')).toBe('Mũ bảo hiểm')
    expect(value('dropship_weight')).toBe('800')
    expect(wrapper.text()).toContain('dropship_draft_applied')
    expect(mocks.post).not.toHaveBeenCalled()
  } finally {
    wrapper.unmount()
  }
})

it('warns when the draft names a source the company cannot book with', async () => {
  const draft = { provider: 'ghn', customer_code: 'KH1', order_reference: 'DH000017', recipient: { name: 'Anh Nam' }, parcel: { description: 'Áo' } }
  const encoded = btoa(String.fromCharCode(...new TextEncoder().encode(JSON.stringify(draft)))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
  window.history.replaceState(null, '', `/tenant-fixture/dropship?tab=create#draft=${encoded}`)
  mocks.get.mockImplementation(async (url: string) => {
    if (url === address + '/catalog') return { data: catalogFixture }
    if (url === address + '/connections') {
      return { data: { connections: [{ provider: 'goship', available: true, configured: true, enabled: true, sandbox: false, booking_environments: [false] }] } }
    }
    return { data: {} }
  })
  vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})))
  const wrapper = mountPage()
  try {
    await flushPromises()
    await flushPromises()
    expect(wrapper.text()).toContain('dropship_draft_provider_missing')
    expect(wrapper.text()).not.toContain('dropship_draft_applied')
  } finally {
    wrapper.unmount()
  }
})

it('reads the source shipments back on demand', async () => {
  mocks.get.mockImplementation(async (url: string) => {
    if (url === address + '/catalog') return { data: catalogFixture }
    if (url === address + '/connections') {
      return { data: { connections: [{ provider: 'goship', available: true, configured: true, enabled: true, sandbox: false, webhook_configured: true }] } }
    }
    return { data: {} }
  })
  mocks.post.mockResolvedValue({ data: { result: { ok: true, message: 'Đã đọc 3 vận đơn' } } })
  vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})))
  const wrapper = mountPage()
  try {
    await flushPromises()
    const goship = wrapper.findAll('.connection-card')[0]
    expect(goship.text()).toContain('dropship_sync_hint')
    await goship.findAll('button').find(button => button.text() === 'dropship_action_sync_shipments')!.trigger('click')
    await flushPromises()
    expect(mocks.post).toHaveBeenCalledExactlyOnceWith(address + '/connections/goship/actions/sync_shipments', { sandbox: false })
    expect(wrapper.text()).toContain('Đã đọc 3 vận đơn')
  } finally {
    wrapper.unmount()
  }
})
