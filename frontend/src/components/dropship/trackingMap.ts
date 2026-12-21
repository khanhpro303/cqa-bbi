import {
  phaseInfo, shipmentTone, trackProgress,
  type RoutePoint, type Shipment, type ShipmentEvent, type ShippingCatalog,
} from './shipping'

// What the tracking map draws, worked out from the shipments alone so the
// Leaflet layer only paints it. Carriers send statuses, not positions: a
// parcel sits on its route as far as its status has reached (mapProgress).

export interface MapVehicle {
  key: string
  ids: string[]
  t: number
  tone: string
  icon: string
  // Finished: it rests where it ended and does not move.
  terminal: boolean
}

export interface MapRoute {
  key: string
  from?: RoutePoint
  to?: RoutePoint
  ids: string[]
  tone: string
  // Some parcel on it is still on its way.
  active: boolean
  vehicles: MapVehicle[]
}

export interface MapPlan {
  routes: MapRoute[]
  // Shipments whose source names no province the directory knows.
  unplaced: number
}

// Where a parcel stands on its route, 0 (pickup) to 1 (delivery). A journey
// that ended off the main track (returned, cancelled) rests at the pickup; a
// return or incident still under way stays at the furthest step its timeline
// reached, so it needs that timeline (needsTimeline).
export function mapProgress(catalog: ShippingCatalog, phase: string | undefined, events: ShipmentEvent[] = []) {
  const info = phaseInfo(catalog, phase)
  if (info && info.step < 0 && info.terminal) return 0
  return trackProgress(catalog, phase, events)
}

// A shipment on a route whose place only its timeline can tell.
export function needsTimeline(catalog: ShippingCatalog, shipment: Shipment) {
  const info = phaseInfo(catalog, shipment.phase)
  return !!(shipment.route?.from && shipment.route?.to) && shipment.state === 'created' && !!info && info.step < 0 && !info.terminal
}

// The route a shipment rides: its pickup and delivery provinces.
export function routeKey(shipment: Shipment) {
  return `${shipment.route?.from?.code ?? ''}>${shipment.route?.to?.code ?? ''}`
}

const tonePriority = ['error', 'warning', 'primary', 'info', 'success', 'grey']

function stronger(a: string, b: string) {
  return tonePriority.indexOf(a) <= tonePriority.indexOf(b) ? a : b
}

// routePlan groups shipments by route (pickup province → delivery province).
// On one shipment's own map (single) each parcel keeps its own vehicle, keyed
// by its id so a status change moves it; on the board, parcels at the same
// point of a route share one vehicle with their count, in the colour of the
// most urgent, so no vehicle hides another. timelines holds the
// timelines known so far, by shipment id.
export function routePlan(
  catalog: ShippingCatalog, shipments: Shipment[],
  options: { single?: boolean; timelines?: Record<string, ShipmentEvent[]> } = {},
): MapPlan {
  const routes = new Map<string, MapRoute>()
  let unplaced = 0
  for (const shipment of shipments) {
    const from = shipment.route?.from
    const to = shipment.route?.to
    if (!from && !to) {
      unplaced++
      continue
    }
    const key = routeKey(shipment)
    let route = routes.get(key)
    if (!route) {
      route = { key, from, to, ids: [], tone: 'grey', active: false, vehicles: [] }
      routes.set(key, route)
    }
    const info = phaseInfo(catalog, shipment.phase)
    const terminal = shipment.state === 'created' && !!info?.terminal
    const tone = shipmentTone(catalog, shipment)
    const t = from && to ? mapProgress(catalog, shipment.phase, options.timelines?.[shipment.id]) : 1
    route.ids.push(shipment.id)
    route.tone = route.ids.length === 1 ? tone : stronger(route.tone, tone)
    route.active ||= !terminal && shipment.state !== 'rejected'
    const icon = info?.icon || 'mdi-truck-fast-outline'
    const vehicleKey = options.single ? shipment.id : `${key}|${terminal ? 'end' : 'on'}|${t.toFixed(2)}`
    const vehicle = route.vehicles.find(item => item.key === vehicleKey)
    if (!vehicle) route.vehicles.push({ key: vehicleKey, ids: [shipment.id], t, tone, icon, terminal })
    else {
      vehicle.ids.push(shipment.id)
      if (stronger(tone, vehicle.tone) !== vehicle.tone) Object.assign(vehicle, { tone, icon })
    }
  }
  return { routes: [...routes.values()], unplaced }
}

export interface ArcPoint {
  lat: number
  lng: number
  // Direction of travel on screen, degrees clockwise from east.
  heading: number
}

// A route bows to the left of its direction of travel, so the way there and
// the way back stay apart. The curve is worked out on a plane scaled by the
// route's latitude so it bows evenly on the map.
const bow = 0.22

function frame(from: RoutePoint, to: RoutePoint) {
  const scale = Math.cos(((from.lat + to.lat) / 2) * Math.PI / 180) || 1
  const ax = from.lng * scale
  const ay = from.lat
  const bx = to.lng * scale
  const by = to.lat
  const cx = (ax + bx) / 2 - (by - ay) * bow
  const cy = (ay + by) / 2 + (bx - ax) * bow
  return { scale, ax, ay, bx, by, cx, cy }
}

export function arcPoint(from: RoutePoint, to: RoutePoint, t: number): ArcPoint {
  const f = frame(from, to)
  const k = Math.min(1, Math.max(0, t))
  const u = 1 - k
  const x = u * u * f.ax + 2 * u * k * f.cx + k * k * f.bx
  const y = u * u * f.ay + 2 * u * k * f.cy + k * k * f.by
  const dx = 2 * u * (f.cx - f.ax) + 2 * k * (f.bx - f.cx)
  const dy = 2 * u * (f.cy - f.ay) + 2 * k * (f.by - f.cy)
  const heading = dx || dy ? -Math.atan2(dy, dx) * 180 / Math.PI : 0
  return { lat: y, lng: x / f.scale, heading }
}

export function arcPath(from: RoutePoint, to: RoutePoint, steps = 48): [number, number][] {
  if (from.code === to.code) return [[to.lat, to.lng]]
  return Array.from({ length: steps + 1 }, (_, index) => {
    const point = arcPoint(from, to, index / steps)
    return [point.lat, point.lng] as [number, number]
  })
}
