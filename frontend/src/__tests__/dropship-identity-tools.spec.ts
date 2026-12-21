// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest'
import { readBookingDraft } from '../components/dropship/bookingDraft'
import { canReplaceIdentity, matchPlace, noNoticeGroup, placeKey, type Shipment } from '../components/dropship/shipping'

function fragment(value: unknown) {
  const bytes = new TextEncoder().encode(JSON.stringify(value))
  const base64 = btoa(String.fromCharCode(...bytes)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
  return `#draft=${base64}`
}

function shipment(patch: Partial<Shipment>): Shipment {
  return {
    id: 's1', client_ref: 'CQA-1', provider: 'goship', crm_group_id: '', customer_code: '', order_reference: '', carrier_code: 'GS1',
    carrier_status: '900', carrier_fee: null, sandbox: false, state: 'created', tracking_notice: '', debt_state: 'tracking_only', debt_amount: 0,
    ...patch,
  }
}

describe('dropship identity tools', () => {
  it('reads the booking the staff assistant prepared, only known fields of the right type', () => {
    const draft = readBookingDraft(fragment({
      customer_code: 'KH1', group: 'Nhóm Lan', order_reference: 'ĐH000016', provider: 'goship', extra: 'x',
      recipient: { name: 'Chị Lan', phone: '0901234567', province: 'TP. Hồ Chí Minh', ward: 'Phường Bến Thành', other: 'x' },
      parcel: { description: 'Mũ bảo hiểm', weight_grams: 800, length_cm: -1, width_cm: '20', declared_value: 1.5 },
    }))
    expect(draft).toEqual({
      provider: 'goship', customer_code: 'KH1', group: 'Nhóm Lan', order_reference: 'ĐH000016',
      recipient: { name: 'Chị Lan', phone: '0901234567', province: 'TP. Hồ Chí Minh', ward: 'Phường Bến Thành',
        address: undefined, district: undefined, street: undefined },
      parcel: { description: 'Mũ bảo hiểm', weight_grams: 800 },
    })
    expect(readBookingDraft('')).toBeNull()
    expect(readBookingDraft('#draft=%%%')).toBeNull()
    expect(readBookingDraft('#draft=bm90LWpzb24')).toBeNull()
    expect(readBookingDraft('#other=abc')).toBeNull()
  })

  it('matches a typed place name to the one place of a source list', () => {
    const provinces = [{ code: '79', name: 'Hồ Chí Minh' }, { code: '48', name: 'Đà Nẵng' }, { code: '01', name: 'Hà Nội' }]
    expect(placeKey('Thành phố Hồ Chí Minh')).toBe('ho chi minh')
    expect(matchPlace(provinces, 'TP. Hồ Chí Minh')?.code).toBe('79')
    expect(matchPlace(provinces, 'da nang')?.code).toBe('48')
    expect(matchPlace(provinces, 'Huế')).toBeUndefined()
    const wards = [{ code: '1', name: 'Phường Bến Thành' }, { code: '2', name: 'Xã Bến Thành' }]
    expect(matchPlace(wards, 'Phường Bến Thành')?.code).toBe('1')
    expect(matchPlace(wards, 'Bến Thành')).toBeUndefined()
  })

  it('offers a correction and flags a parcel no group hears about', () => {
    const assigned = { origin: 'carrier', assigned_at: '2026-12-18T03:00:00Z', customer_code: 'KH1' }
    expect(canReplaceIdentity(shipment({ ...assigned, replaceable: true }))).toBe(true)
    expect(canReplaceIdentity(shipment({ ...assigned }))).toBe(false)
    expect(canReplaceIdentity(shipment({ origin: 'carrier', replaceable: true }))).toBe(false)
    expect(noNoticeGroup(shipment(assigned))).toBe(true)
    expect(noNoticeGroup(shipment({ ...assigned, crm_group_id: 'g1' }))).toBe(false)
    expect(noNoticeGroup(shipment({ origin: 'carrier', customer_code: '' }))).toBe(false)
    expect(noNoticeGroup(shipment({ origin: 'cqa', customer_code: 'KH1' }))).toBe(true)
  })
})
