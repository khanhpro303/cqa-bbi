import { describe, expect, it } from 'vitest'
import {
  canCompleteIdentity, formatDetail, groupDetails, matchesFilter, orderCodePattern, reachedStep, shipmentCode, trackPhases,
  type Shipment,
} from '../components/dropship/shipping'
import { catalogFixture } from './dropship-catalog.fixture'

const shipment = (patch: Partial<Shipment>): Shipment => ({
  id: 'id', client_ref: 'CQA-1', provider: 'goship', crm_group_id: '', customer_code: '', order_reference: '',
  carrier_code: 'GS1', carrier_status: '', carrier_fee: null, sandbox: false, state: 'created', tracking_notice: '',
  debt_state: '', debt_amount: 0, ...patch,
})

describe('shipping catalog helpers', () => {
  it('builds the five-step track and stops a failed parcel where its journey reached', () => {
    expect(trackPhases(catalogFixture).map(phase => phase.key)).toEqual(['booked', 'pickup', 'in_transit', 'delivering', 'delivered'])
    expect(reachedStep(catalogFixture, 'delivering')).toBe(3)
    const events = [{ id: '1', code: '903', label: '', phase: 'in_transit', at: '', source: 'webhook' }]
    expect(reachedStep(catalogFixture, 'exception', events)).toBe(2)
    expect(reachedStep(catalogFixture, 'exception')).toBe(-1)
  })

  it('groups details by the catalog and keeps fields it does not know yet', () => {
    const groups = groupDetails(catalogFixture, {
      cod: 250000, weight: 2360, recipient_name: 'Trần Văn B', payer: 1, is_part_delivery: false,
      warehouse_hint: 'kệ 3', _phase: 'delivered', empty: '',
    }, 'vi')
    expect(groups.map(group => group.key)).toEqual(['route', 'parcel', 'money', 'other'])
    expect(groups[1].lines).toEqual([{ key: 'weight', label: 'Khối lượng', value: '2,36 kg' }])
    expect(groups[2].lines.map(line => line.value)).toEqual([expect.stringContaining('250.000'), 'Người gửi trả'])
    expect(groups[3].lines).toEqual([{ key: 'warehouse_hint', label: 'Warehouse hint', value: 'kệ 3' }])
  })

  it('formats values by their catalog format in both languages', () => {
    const flag = catalogFixture.detail_fields.find(field => field.key === 'is_part_delivery')
    expect(formatDetail(flag, true, 'en')).toBe('Yes')
    expect(formatDetail(flag, false, 'vi')).toBe('')
    expect(formatDetail(undefined, { a: 1 }, 'vi')).toBe('{"a":1}')
    expect(formatDetail({ key: 'w', label: '', label_en: '', format: 'grams', staff: false, group: '' }, 800, 'vi')).toBe('800 g')
  })

  it('files shipments under board filters by phase and identity', () => {
    const failed = shipment({ phase: 'delivery_failed' })
    const moving = shipment({ phase: 'in_transit', origin: 'carrier', assigned_at: '2026-12-01T00:00:00Z' })
    const waiting = shipment({ phase: 'pickup', origin: 'carrier' })
    const returned = shipment({ phase: 'returned' })
    const rejected = shipment({ state: 'rejected' })
    expect([failed, moving, waiting, returned, rejected].map(s => matchesFilter(catalogFixture, s, 'problem'))).toEqual([true, false, false, false, true])
    expect([failed, moving, waiting, returned].map(s => matchesFilter(catalogFixture, s, 'active'))).toEqual([false, true, true, false])
    expect([moving, waiting].map(s => matchesFilter(catalogFixture, s, 'identity'))).toEqual([false, true])
    expect(matchesFilter(catalogFixture, returned, 'closed')).toBe(true)
    expect(shipmentCode(shipment({ display_code: 'GAPBLXAE' }))).toBe('GAPBLXAE')
    expect(shipmentCode(shipment({ carrier_code: '' }))).toBe('CQA-1')
  })

  it('offers to complete an assigned parcel only while something is still missing', () => {
    const assigned = { origin: 'carrier', assigned_at: '2026-12-18T03:00:00Z', debt_state: 'tracking_only', crm_group_id: 'g1' }
    expect(canCompleteIdentity(shipment({ origin: 'carrier' }))).toBe(false)
    expect(canCompleteIdentity(shipment(assigned))).toBe(true)
    expect(canCompleteIdentity(shipment({ ...assigned, order_code: 'DH1' }))).toBe(true)
    // A parcel assigned without a notice group can still get one.
    expect(canCompleteIdentity(shipment({ ...assigned, crm_group_id: '', order_code: 'DH1', bill_shipping: true, debt_state: 'awaiting_fee' }))).toBe(true)
    expect(canCompleteIdentity(shipment({ ...assigned, order_code: 'DH1', bill_shipping: true, debt_state: 'awaiting_fee' }))).toBe(false)
    expect(canCompleteIdentity(shipment({ ...assigned, order_code: 'DH1', sandbox: true }))).toBe(false)
    expect(canCompleteIdentity(shipment({ ...assigned, state: 'cancelled' }))).toBe(false)
    expect(canCompleteIdentity(shipment({ ...assigned, origin: 'cqa' }))).toBe(false)
  })

  it('accepts shop order codes and rejects anything else', () => {
    expect(orderCodePattern.test('DHWS060343')).toBe(true)
    expect(orderCodePattern.test('ĐH000016')).toBe(true)
    expect(orderCodePattern.test('DH/2026-01.5')).toBe(true)
    expect(orderCodePattern.test('-DH1')).toBe(false)
    expect(orderCodePattern.test('DH"1')).toBe(false)
    expect(orderCodePattern.test('D'.repeat(65))).toBe(false)
  })
})
