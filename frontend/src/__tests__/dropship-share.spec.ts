// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, shallowMount } from '@vue/test-utils'
import { defineComponent } from 'vue'
import ShipmentShareCard from '../components/dropship/ShipmentShareCard.vue'
import ShipmentShareDialog from '../components/dropship/ShipmentShareDialog.vue'
import type { Shipment } from '../components/dropship/shipping'
import { catalogFixture } from './dropship-catalog.fixture'

const mocks = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../api', () => ({ default: { get: mocks.get } }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string, values?: Record<string, unknown>) => values ? `${key}:${JSON.stringify(values)}` : key, locale: { value: 'vi' } }),
}))

const MapStub = defineComponent({ name: 'ShipmentMap', emits: ['ready'], template: '<div class="map-stub" />' })

const parcel: Shipment = {
  id: 'ship-1', client_ref: 'CQA-SECRET-REF', provider: 'goship', crm_group_id: 'g1', customer_code: 'S200', order_reference: 'DH-INTERNAL',
  carrier_code: 'GS6ZE234V6', carrier_status: '904', carrier_fee: 32000, sandbox: false, state: 'created', tracking_notice: '',
  debt_state: 'tracking_only', debt_amount: 32000, display_code: 'GAPBLXAE', carrier_key: 'ghn', carrier_name: 'Giao Hàng Nhanh',
  phase: 'delivering', status_label: 'Đang giao hàng', status_at: '2026-12-16T03:00:00Z',
  tracking_url: 'https://donhang.ghn.vn/?order_code=GAPBLXAE',
  details: { recipient_name: 'Trần Văn B', weight: 2360, cod: 250000, payer: 1, warehouse_hint: 'kệ 3' },
  route: { from: { code: '79', name: 'TP Hồ Chí Minh', lat: 10.78, lng: 106.7 }, to: { code: '01', name: 'Hà Nội', lat: 21.03, lng: 105.85 } },
}
const events = [
  { id: 'e2', code: '904', label: 'Đang giao hàng', phase: 'delivering', at: '2026-12-16T03:00:00Z', source: 'webhook' },
  { id: 'e1', code: '903', label: 'Đã lấy hàng', phase: 'in_transit', at: '2026-12-16T01:00:00Z', source: 'webhook' },
]

function mountCard(props: { shipment?: Shipment; eventsLoaded?: boolean } = {}) {
  return mount(ShipmentShareCard, {
    props: { shipment: props.shipment ?? parcel, catalog: catalogFixture, events, eventsLoaded: props.eventsLoaded ?? true },
    global: { stubs: { ShipmentMap: MapStub, CarrierLogo: true, ParcelCube: true } },
  })
}

afterEach(() => {
  vi.unstubAllGlobals()
  vi.clearAllMocks()
})

describe('customer share card', () => {
  it('shows only what a customer may see', () => {
    const wrapper = mountCard()
    const text = wrapper.text()
    expect(text).toContain('GAPBLXAE')
    expect(text).toContain('Đang giao')
    expect(text).toContain('Trần Văn B')
    expect(text).toContain('2,36 kg')
    expect(text).toContain('Đã lấy hàng')
    expect(text).toContain('donhang.ghn.vn')
    for (const hidden of ['250.000', '32.000', 'kệ 3', 'S200', 'CQA-SECRET-REF', 'DH-INTERNAL', 'dropship_status_tracking_only']) {
      expect(text).not.toContain(hidden)
    }
    // Before the carrier gives a code, CQA's own reference is not shown in its place.
    const uncoded = mountCard({ shipment: { ...parcel, display_code: '', carrier_code: '', tracking_code: '' } })
    expect(uncoded.text()).not.toContain('CQA-SECRET-REF')
    expect(uncoded.get('[data-capture]').attributes('data-shipment')).toBe('')
  })

  it('names itself for a screenshot and says when it is fully drawn', async () => {
    const waiting = mountCard({ eventsLoaded: false })
    const root = waiting.get('[data-capture="shipment-share-card"]')
    expect(root.attributes('data-shipment')).toBe('GAPBLXAE')
    expect(root.attributes('data-ready')).toBe('false')

    const drawn = mountCard()
    expect(drawn.get('[data-capture]').attributes('data-ready')).toBe('false')
    drawn.findComponent(MapStub).vm.$emit('ready')
    await drawn.vm.$nextTick()
    expect(drawn.get('[data-capture]').attributes('data-ready')).toBe('true')

    // Without a route there is no map to wait for.
    expect(drawn.emitted('ready')).toEqual([[false], [true]])

    const unplaced = mountCard({ shipment: { ...parcel, route: undefined } })
    expect(unplaced.find('.map-stub').exists()).toBe(false)
    expect(unplaced.get('[data-capture]').attributes('data-ready')).toBe('true')
  })
})

describe('share dialog', () => {
  function mountDialog(shipment: Shipment = parcel) {
    return shallowMount(ShipmentShareDialog, {
      props: { modelValue: true, shipment, catalog: catalogFixture, baseUrl: '/tenants/t1/dropship', link: 'https://cqa.example/t1/dropship?code=GAPBLXAE&share=1' },
      global: {
        renderStubDefaultSlot: true,
        config: { warnHandler: () => undefined },
        stubs: { VBtn: defineComponent({ template: '<button><slot /></button>' }) },
      },
    })
  }

  it('loads the timeline only while open and copies a customer-safe message', async () => {
    mocks.get.mockResolvedValue({ data: { events } })
    const writeText = vi.fn(async (_text: string) => undefined)
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })
    const wrapper = mountDialog()
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledExactlyOnceWith('/tenants/t1/dropship/shipments/ship-1/events')

    await wrapper.get('[data-testid="share-copy-text"]').trigger('click')
    await flushPromises()
    const message = writeText.mock.calls[0][0]
    expect(message.split('\n')).toEqual([
      'dropship_share_text_title:{"code":"GAPBLXAE","carrier":"Giao Hàng Nhanh"}',
      'dropship_share_text_status:{"value":"Đang giao – Đang giao hàng"}',
      'dropship_share_text_route:{"value":"TP Hồ Chí Minh → Hà Nội"}',
      expect.stringContaining('dropship_share_text_updated'),
      'dropship_share_text_track:{"value":"https://donhang.ghn.vn/?order_code=GAPBLXAE"}',
    ])
    expect(message).not.toContain('250')
    expect(wrapper.emitted('notify')?.[0]).toEqual(['dropship_share_copied'])

    await wrapper.get('[data-testid="share-copy-link"]').trigger('click')
    await flushPromises()
    expect(writeText).toHaveBeenLastCalledWith('https://cqa.example/t1/dropship?code=GAPBLXAE&share=1')
  })

  it('takes no picture before the card is complete and marks a test shipment', async () => {
    mocks.get.mockResolvedValue({ data: { events } })
    const writeText = vi.fn(async (_text: string) => undefined)
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })
    const wrapper = shallowMount(ShipmentShareDialog, {
      props: { modelValue: true, shipment: { ...parcel, sandbox: true }, catalog: catalogFixture, baseUrl: '/b', link: '' },
      global: {
        renderStubDefaultSlot: true,
        config: { warnHandler: () => undefined },
        stubs: { VBtn: defineComponent({ props: { disabled: Boolean }, template: '<button :disabled="disabled"><slot /></button>' }) },
      },
    })
    await flushPromises()
    const download = () => wrapper.get('[data-testid="share-download"]')
    expect(download().attributes('disabled')).toBeDefined()
    expect(wrapper.get('[data-testid="share-copy-image"]').attributes('disabled')).toBeDefined()
    wrapper.findComponent(ShipmentShareCard).vm.$emit('ready', true)
    await flushPromises()
    expect(download().attributes('disabled')).toBeUndefined()

    await wrapper.get('[data-testid="share-copy-text"]').trigger('click')
    await flushPromises()
    expect(writeText.mock.calls[0][0].split('\n')[0]).toBe('dropship_share_sandbox')
  })

  it('does not fetch while closed and says when copying fails', async () => {
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText: vi.fn(async () => { throw new Error('denied') }) } })
    const closed = shallowMount(ShipmentShareDialog, {
      props: { modelValue: false, shipment: parcel, catalog: catalogFixture, baseUrl: '/b', link: '' },
      global: { config: { warnHandler: () => undefined } },
    })
    await flushPromises()
    expect(mocks.get).not.toHaveBeenCalled()
    closed.unmount()

    mocks.get.mockResolvedValue({ data: { events: [] } })
    const wrapper = mountDialog()
    await wrapper.get('[data-testid="share-copy-link"]').trigger('click')
    await flushPromises()
    expect(wrapper.emitted('notify')?.[0]).toEqual(['dropship_share_copy_failed', 'error'])
  })
})
