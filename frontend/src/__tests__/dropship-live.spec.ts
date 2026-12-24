// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { defineComponent } from 'vue'
import Dropship from '../views/Dropship.vue'
import ShipmentMap from '../components/dropship/ShipmentMap.vue'
import ShipmentShareDialog from '../components/dropship/ShipmentShareDialog.vue'
import { catalogFixture } from './dropship-catalog.fixture'

const mocks = vi.hoisted(() => ({ get: vi.fn(), patch: vi.fn(), post: vi.fn(), put: vi.fn(), query: {} as Record<string, string> }))
vi.mock('../api', () => ({ default: { get: mocks.get, patch: mocks.patch, post: mocks.post, put: mocks.put } }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ canEdit: () => true, tenantPerms: { role: 'owner' } }) }))
vi.mock('vue-router', () => ({ useRoute: () => ({ params: { tenantId: 'tenant-fixture' }, query: mocks.query }) }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string, values?: Record<string, unknown>) => values ? `${key}:${JSON.stringify(values)}` : key, locale: { value: 'vi' } }),
}))

const address = '/tenants/tenant-fixture/dropship'
const saigon = { code: '79', name: 'TP Hồ Chí Minh', lat: 10.78, lng: 106.7 }
const hanoi = { code: '01', name: 'Hà Nội', lat: 21.03, lng: 105.85 }
const parcel = (id: string, code: string, phase: string, statusAt: string) => ({
  id, provider: 'goship', origin: 'carrier', assigned_at: '2026-12-16T01:00:00Z', customer_code: 'S200', carrier_code: 'GS-' + id,
  display_code: code, carrier_key: 'ghn', carrier_name: 'Giao Hàng Nhanh', source_name: 'Goship', phase, status_at: statusAt,
  state: 'created', debt_state: 'tracking_only', route: { from: saigon, to: hanoi },
})

// The tenant's event stream, held open until the test sends an event.
function eventStream() {
  const waiting: Array<(chunk: { value?: Uint8Array; done: boolean }) => void> = []
  const reader = { read: () => new Promise<{ value?: Uint8Array; done: boolean }>(resolve => waiting.push(resolve)) }
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, status: 200, body: { getReader: () => reader } })))
  return {
    send(event: string) {
      waiting.shift()?.({ value: new TextEncoder().encode(`event: ${event}\ndata: {}\n\n`), done: false })
    },
  }
}

function mountPage() {
  return shallowMount(Dropship, {
    global: {
      config: { warnHandler: (message) => { if (!message.startsWith('Failed to resolve component: v-')) throw new Error(message) } },
      renderStubDefaultSlot: true,
      stubs: {
        ModuleHero: false,
        ShipmentCard: false,
        ShipmentDetail: false,
        ShipmentTrack: false,
        VBtn: defineComponent({ props: { disabled: Boolean }, template: '<button :disabled="disabled"><slot /></button>' }),
      },
    },
  })
}

afterEach(() => {
  vi.unstubAllGlobals()
  vi.clearAllMocks()
  vi.useRealTimers()
  mocks.query = {}
})

it('says the board is live and lights up a shipment a carrier just moved', async () => {
  let list = [parcel('a', 'GAPBLXAE', 'in_transit', '2026-12-16T01:00:00Z'), parcel('b', 'SPXVN01', 'pickup', '2026-12-16T01:00:00Z')]
  mocks.get.mockImplementation(async (url: string) => {
    if (url === address + '/catalog') return { data: catalogFixture }
    if (url === address + '/shipments') return { data: { shipments: list } }
    return { data: {} }
  })
  const stream = eventStream()
  const wrapper = mountPage()
  try {
    await flushPromises()
    expect(wrapper.get('[data-testid="dropship-live"]').text()).toBe('dropship_live_on')
    expect(wrapper.findAll('.shipment-card--fresh')).toHaveLength(0)

    list = [parcel('a', 'GAPBLXAE', 'delivering', '2026-12-16T03:00:00Z'), list[1]]
    stream.send('dropship_shipments_updated')
    await flushPromises()
    const fresh = wrapper.findAll('.shipment-card--fresh')
    expect(fresh.map(card => card.find('.shipment-card__code').text())).toEqual(['GAPBLXAE'])
    expect(wrapper.findComponent(ShipmentMap).props('pulseIds')).toEqual(['a'])
  } finally {
    wrapper.unmount()
  }
})

it('narrows the list to a route picked on the map, and keeps it live', async () => {
  let list = [parcel('a', 'A1', 'in_transit', ''), parcel('b', 'B1', 'pickup', ''), { ...parcel('c', 'C1', 'pickup', ''), route: undefined }]
  mocks.get.mockImplementation(async (url: string) => {
    if (url === address + '/catalog') return { data: catalogFixture }
    if (url === address + '/shipments') return { data: { shipments: list } }
    return { data: {} }
  })
  const stream = eventStream()
  const wrapper = mountPage()
  const codes = () => wrapper.findAll('.shipment-card .shipment-card__code').map(code => code.text()).sort()
  try {
    await flushPromises()
    expect(wrapper.findAll('.shipment-card')).toHaveLength(3)
    wrapper.findComponent(ShipmentMap).vm.$emit('pick', ['a', 'b'])
    await flushPromises()
    expect(codes()).toEqual(['A1', 'B1'])
    expect(wrapper.get('[data-testid="route-filter"]').text()).toContain('TP Hồ Chí Minh → Hà Nội')

    // A parcel the carrier puts on that route joins the list.
    list = [parcel('d', 'D1', 'booked', ''), ...list]
    stream.send('dropship_shipments_updated')
    await flushPromises()
    expect(codes()).toEqual(['A1', 'B1', 'D1'])
  } finally {
    wrapper.unmount()
  }
})

it('keeps an incident on the board map where its timeline stopped', async () => {
  const timeline = [{ id: 'e1', code: '904', label: 'Đang giao', phase: 'delivering', at: '2026-12-16T03:00:00Z', source: 'webhook' }]
  mocks.get.mockImplementation(async (url: string) => {
    if (url === address + '/catalog') return { data: catalogFixture }
    if (url === address + '/shipments') return { data: { shipments: [parcel('a', 'A1', 'exception', 'x'), parcel('b', 'B1', 'returned', 'x'), parcel('c', 'C1', 'pickup', 'x')] } }
    if (url === address + '/shipments/a/events') return { data: { events: timeline } }
    return { data: {} }
  })
  eventStream()
  const wrapper = mountPage()
  try {
    await flushPromises()
    // Only the incident needs its timeline: the others' place is their status.
    expect(mocks.get.mock.calls.filter(([url]) => String(url).endsWith('/events')).map(([url]) => url)).toEqual([address + '/shipments/a/events'])
    expect(wrapper.findComponent(ShipmentMap).props('timelines')).toEqual({ a: timeline })
  } finally {
    wrapper.unmount()
  }
})

it('opens the customer card from a link, for an AI to capture', async () => {
  mocks.query = { code: 'gapblxae', share: '1' }
  const found = parcel('a', 'GAPBLXAE', 'delivering', '2026-12-16T03:00:00Z')
  mocks.get.mockImplementation(async (url: string, config?: { params?: Record<string, string> }) => {
    if (url === address + '/catalog') return { data: catalogFixture }
    if (url === address + '/shipments') return { data: { shipments: config?.params?.q === 'gapblxae' ? [found] : [] } }
    return { data: {} }
  })
  eventStream()
  const wrapper = mountPage()
  try {
    await flushPromises()
    const dialog = wrapper.findComponent(ShipmentShareDialog)
    expect(dialog.props('modelValue')).toBe(true)
    expect(dialog.props('shipment')).toMatchObject({ id: 'a' })
    expect(dialog.props('link')).toContain('?code=GAPBLXAE&id=a&share=1')
    expect(wrapper.find('.shipment-detail').exists()).toBe(false)
  } finally {
    wrapper.unmount()
  }
})

it('opens the very shipment a copied link names, and none when a typed code fits several', async () => {
  const first = { ...parcel('a', 'GAPBLXAE', 'delivering', 'x'), order_code: 'DH1' }
  const second = { ...parcel('b', 'SPXVN01', 'pickup', 'x'), order_code: 'DH1' }
  mocks.get.mockImplementation(async (url: string, config?: { params?: Record<string, string> }) => {
    if (url === address + '/catalog') return { data: catalogFixture }
    if (url === address + '/shipments') return { data: { shipments: config?.params?.q === 'DH1' ? [first, second] : [] } }
    return { data: {} }
  })
  eventStream()

  mocks.query = { code: 'DH1', id: 'b', share: '1' }
  const linked = mountPage()
  try {
    await flushPromises()
    expect(linked.findComponent(ShipmentShareDialog).props('shipment')).toMatchObject({ id: 'b' })
  } finally {
    linked.unmount()
  }

  mocks.query = { code: 'DH1', share: '1' }
  const typed = mountPage()
  try {
    await flushPromises()
    expect(typed.findComponent(ShipmentShareDialog).props('modelValue')).toBe(false)
    expect(typed.text()).toContain('dropship_link_ambiguous')
    expect(typed.findAll('.shipment-card')).toHaveLength(2)
  } finally {
    typed.unmount()
  }
})

it('opens the sheet, not the customer card, for a parcel the carrier has not taken', async () => {
  mocks.query = { code: 'CQA-9', share: '1' }
  const pending = { ...parcel('a', '', 'booked', 'x'), carrier_code: '', state: 'unconfirmed', client_ref: 'CQA-9' }
  mocks.get.mockImplementation(async (url: string) => {
    if (url === address + '/catalog') return { data: catalogFixture }
    if (url === address + '/shipments') return { data: { shipments: [pending] } }
    return { data: {} }
  })
  eventStream()
  const wrapper = mountPage()
  try {
    await flushPromises()
    expect(wrapper.findComponent(ShipmentShareDialog).props('modelValue')).toBe(false)
    expect(wrapper.find('.shipment-detail').exists()).toBe(true)
    expect(wrapper.find('[data-testid="shipment-share"]').exists()).toBe(false)
  } finally {
    wrapper.unmount()
  }
})

it('warns when a linked shipment is not found', async () => {
  mocks.query = { code: 'NOPE' }
  mocks.get.mockImplementation(async (url: string) => {
    if (url === address + '/catalog') return { data: catalogFixture }
    if (url === address + '/shipments') return { data: { shipments: [] } }
    return { data: {} }
  })
  eventStream()
  const wrapper = mountPage()
  try {
    await flushPromises()
    expect(wrapper.findComponent(ShipmentShareDialog).props('modelValue')).toBe(false)
    expect(wrapper.text()).toContain('dropship_link_not_found')
  } finally {
    wrapper.unmount()
  }
})
