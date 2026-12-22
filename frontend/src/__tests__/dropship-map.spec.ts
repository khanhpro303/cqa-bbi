// @vitest-environment happy-dom
import { expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ShipmentMap from '../components/dropship/ShipmentMap.vue'
import type { Shipment } from '../components/dropship/shipping'
import { catalogFixture } from './dropship-catalog.fixture'

vi.mock('../components/dropship/vietnamMap', () => ({
  loadVietnamProvinces: () => Promise.reject(new Error('offline')),
  mainlandBounds: [[8.4, 102.1], [23.4, 109.6]],
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key, locale: { value: 'vi' } }) }))

const parcel = {
  id: 'ship-1', client_ref: 'CQA-1', provider: 'goship', crm_group_id: '', customer_code: '', order_reference: '',
  carrier_code: 'GS1', carrier_status: '', carrier_fee: null, sandbox: false, state: 'created', tracking_notice: '',
  debt_state: '', debt_amount: 0, phase: 'delivering',
  route: { from: { code: '79', name: 'TP Hồ Chí Minh', lat: 10.78, lng: 106.7 }, to: { code: '01', name: 'Hà Nội', lat: 21.03, lng: 105.85 } },
} satisfies Shipment

it('says when the map cannot load and still reports it is done', async () => {
  const wrapper = mount(ShipmentMap, { props: { catalog: catalogFixture, shipments: [parcel], single: true }, attachTo: document.body })
  try {
    await flushPromises()
    expect(wrapper.text()).toContain('dropship_map_failed')
    // A customer card waiting to be captured is not held up by it.
    expect(wrapper.emitted('ready')).toHaveLength(1)
  } finally {
    wrapper.unmount()
  }
})
