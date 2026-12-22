import { describe, expect, it } from 'vitest'
import { customerDetails, shipmentTone, trackProgress, type RoutePoint, type Shipment } from '../components/dropship/shipping'
import { arcPath, arcPoint, mapProgress, needsTimeline, routePlan } from '../components/dropship/trackingMap'
import { catalogFixture } from './dropship-catalog.fixture'

const saigon: RoutePoint = { code: '79', name: 'TP Hồ Chí Minh', lat: 10.78, lng: 106.7 }
const hanoi: RoutePoint = { code: '01', name: 'Hà Nội', lat: 21.03, lng: 105.85 }
const danang: RoutePoint = { code: '48', name: 'Đà Nẵng', lat: 16.05, lng: 108.2 }

const shipment = (patch: Partial<Shipment>): Shipment => ({
  id: 'id', client_ref: 'CQA-1', provider: 'goship', crm_group_id: '', customer_code: '', order_reference: '',
  carrier_code: 'GS1', carrier_status: '', carrier_fee: null, sandbox: false, state: 'created', tracking_notice: '',
  debt_state: '', debt_amount: 0, ...patch,
})

describe('tracking map plan', () => {
  it('places a parcel on its route as far as its status reached', () => {
    expect(trackProgress(catalogFixture, 'booked')).toBe(0)
    expect(trackProgress(catalogFixture, 'delivering')).toBe(0.75)
    expect(trackProgress(catalogFixture, 'delivered')).toBe(1)
    expect(trackProgress(catalogFixture, 'unknown')).toBe(0)
    // An incident stays where the timeline got to.
    const events = [{ id: '1', code: '903', label: '', phase: 'in_transit', at: '', source: 'webhook' }]
    expect(trackProgress(catalogFixture, 'exception', events)).toBe(0.5)
  })

  it('colours a shipment by its booking state, then its phase', () => {
    expect(shipmentTone(catalogFixture, shipment({ state: 'rejected', phase: 'delivered' }))).toBe('error')
    expect(shipmentTone(catalogFixture, shipment({ state: 'unconfirmed' }))).toBe('warning')
    expect(shipmentTone(catalogFixture, shipment({ phase: 'delivered' }))).toBe('success')
    expect(shipmentTone(catalogFixture, shipment({ phase: 'returned' }))).toBe('grey')
  })

  it('groups the board by route and shares a vehicle between parcels at the same point', () => {
    const north = { from: saigon, to: hanoi }
    const plan = routePlan(catalogFixture, [
      shipment({ id: 'a', phase: 'delivering', route: north }),
      shipment({ id: 'b', phase: 'delivering', route: north }),
      shipment({ id: 'c', phase: 'delivery_failed', route: north }),
      shipment({ id: 'd', phase: 'delivered', route: { from: saigon, to: danang } }),
      shipment({ id: 'e', phase: 'pickup', route: { to: danang } }),
      shipment({ id: 'f', phase: 'pickup' }),
    ])
    expect(plan.unplaced).toBe(1)
    expect(plan.routes.map(route => route.key)).toEqual(['79>01', '79>48', '>48'])

    const [toHanoi, toDanang, unknownPickup] = plan.routes
    expect(toHanoi.ids).toEqual(['a', 'b', 'c'])
    // The route shows its most urgent parcel.
    expect(toHanoi.tone).toBe('warning')
    expect(toHanoi.active).toBe(true)
    // A failed delivery stands where delivery is: one vehicle, in its colour,
    // so neither hides the other.
    expect(toHanoi.vehicles.map(vehicle => vehicle.ids)).toEqual([['a', 'b', 'c']])
    expect(toHanoi.vehicles[0]).toMatchObject({ t: 0.75, tone: 'warning', icon: 'mdi-f', terminal: false })

    expect(toDanang.active).toBe(false)
    expect(toDanang.vehicles[0]).toMatchObject({ t: 1, tone: 'success', terminal: true })
    // Without a pickup area there is no road to travel: it waits at the end.
    expect(unknownPickup.vehicles[0].t).toBe(1)
  })

  it('keeps one vehicle per parcel on its own map and reads its timeline', () => {
    const north = { from: saigon, to: hanoi }
    const events = [{ id: '1', code: '903', label: '', phase: 'in_transit', at: '', source: 'webhook' }]
    const plan = routePlan(catalogFixture, [shipment({ id: 'x', phase: 'exception', route: north })], { single: true, timelines: { x: events } })
    expect(plan.routes[0].vehicles).toEqual([{ key: 'x', ids: ['x'], t: 0.5, tone: 'error', icon: 'mdi-h', terminal: false }])
  })

  it('places a return or incident where its timeline stopped, on the board too', () => {
    const north = { from: saigon, to: hanoi }
    const delivering = [{ id: '1', code: '904', label: '', phase: 'delivering', at: '', source: 'webhook' }]
    const incident = shipment({ id: 'x', phase: 'exception', route: north })
    const returned = shipment({ id: 'r', phase: 'returned', route: north })
    expect(needsTimeline(catalogFixture, incident)).toBe(true)
    // Finished, on the track, or with nowhere to go: nothing to look up.
    expect(needsTimeline(catalogFixture, returned)).toBe(false)
    expect(needsTimeline(catalogFixture, shipment({ phase: 'delivering', route: north }))).toBe(false)
    expect(needsTimeline(catalogFixture, shipment({ phase: 'exception', route: { to: hanoi } }))).toBe(false)

    const plan = routePlan(catalogFixture, [incident, returned], { timelines: { x: delivering, r: delivering } })
    expect(plan.routes[0].vehicles.map(vehicle => [vehicle.ids, vehicle.t])).toEqual([[['x'], 0.75], [['r'], 0]])
    // A journey that ended off the track is back at the pickup.
    expect(mapProgress(catalogFixture, 'returned', delivering)).toBe(0)
    expect(mapProgress(catalogFixture, 'delivering')).toBe(0.75)
  })

  it('draws a route that starts and ends on its provinces and bows to the left', () => {
    const start = arcPoint(saigon, hanoi, 0)
    const end = arcPoint(saigon, hanoi, 1)
    expect(start.lat).toBeCloseTo(saigon.lat)
    expect(start.lng).toBeCloseTo(saigon.lng)
    expect(end.lat).toBeCloseTo(hanoi.lat)
    expect(end.lng).toBeCloseTo(hanoi.lng)
    // Northbound, left is west, and the parcel heads up the screen.
    expect(arcPoint(saigon, hanoi, 0.5).lng).toBeLessThan((saigon.lng + hanoi.lng) / 2)
    expect(arcPoint(hanoi, saigon, 0.5).lng).toBeGreaterThan((saigon.lng + hanoi.lng) / 2)
    expect(start.heading).toBeLessThan(-90)
    expect(start.heading).toBeGreaterThan(-180)
    // Out-of-range progress stays on the route.
    expect(arcPoint(saigon, hanoi, 2)).toEqual(end)

    const path = arcPath(saigon, hanoi, 10)
    expect(path).toHaveLength(11)
    expect(path[0][0]).toBeCloseTo(saigon.lat)
    expect(path[10][1]).toBeCloseTo(hanoi.lng)
    expect(arcPath(hanoi, { ...hanoi })).toEqual([[hanoi.lat, hanoi.lng]])
  })

  it('keeps fees and staff notes off what a customer sees', () => {
    expect(customerDetails(catalogFixture, {
      recipient_name: 'Trần Văn B', weight: 2360, cod: 250000, payer: 1, warehouse_hint: 'kệ 3',
    })).toEqual({ recipient_name: 'Trần Văn B', weight: 2360 })
    expect(customerDetails(catalogFixture, undefined)).toEqual({})
  })
})
