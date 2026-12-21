// Shipping metadata from GET /dropship/catalog. The page, the cards and the
// connection forms read it instead of keeping their own carrier tables, so a
// new carrier, status code or payload field shows up without a UI change.

export interface PhaseInfo {
  key: string
  label: string
  label_en: string
  icon: string
  tone: string
  step: number
  terminal: boolean
  problem: boolean
}

export interface StatusDef {
  code: string
  label: string
  phase: string
}

export interface ConnectionField {
  key: string
  label: string
  label_en: string
  help?: string
  help_en?: string
  secret: boolean
  required: boolean
  min_length?: number
  max_length?: number
}

export interface SourceProfile {
  key: string
  name: string
  kind: 'aggregator' | 'direct' | string
  brand: string
  summary: string
  docs?: string
  recommended: boolean
  sandbox_only: boolean
  can_create: boolean
  can_refresh: boolean
  webhook_auth: string
  fields: ConnectionField[]
  actions: string[]
  statuses: StatusDef[]
  booking: BookingProfile
}

// What the booking form needs for a source (catalog: booking).
export interface BookingProfile {
  // Province and ward come from the source's own list (their codes).
  locations: boolean
  // The source prices every carrier first; the booking uses the picked quote.
  quotes: boolean
  // The booking needs the pickup address.
  sender: boolean
}

export interface ShippingLocation {
  code: string
  name: string
}

export interface ShippingQuote {
  id: string
  carrier: string
  carrier_name: string
  service: string
  expected: string
  fee: number
  own_account: boolean
  success_rate?: number
  fees?: Record<string, number>
}

export interface CarrierBrand {
  key: string
  name: string
  short: string
  color: string
  logo?: string
}

export interface DetailField {
  key: string
  label: string
  label_en: string
  format: 'text' | 'money' | 'grams' | 'flag' | 'url' | 'datetime' | 'payer' | string
  staff: boolean
  group: string
}

export interface ShippingCatalog {
  sources: SourceProfile[]
  phases: PhaseInfo[]
  brands: CarrierBrand[]
  detail_fields: DetailField[]
}

export interface Shipment {
  id: string
  client_ref: string
  origin?: string
  assigned_at?: string
  carrier_reference?: string
  // The Cloudify order the parcel carries, once CQA read it.
  order_code?: string
  bill_shipping?: boolean
  provider: string
  crm_group_id: string
  customer_code: string
  order_reference: string
  carrier_code: string
  carrier_status: string
  carrier_fee: number | null
  sandbox: boolean
  state: string
  tracking_notice: string
  debt_state: string
  debt_amount: number
  receipt_ref?: string
  expense_ref?: string
  payment_ref?: string
  updated_at?: string
  // Resolved by the server from the catalog (dropship.ShipmentView).
  phase?: string
  status_label?: string
  carrier_key?: string
  carrier_name?: string
  source_name?: string
  display_code?: string
  status_at?: string
  tracking_code?: string
  tracking_url?: string
  details?: Record<string, unknown>
  // The pickup and delivery provinces the server placed (dropship.ShipmentRoute).
  route?: ShipmentRoute
  // Who booked or assigned it, and the group its notices go to (Service.Views).
  group_name?: string
  created_by_name?: string
  assigned_by_name?: string
  // "auto": CQA matched the carrier's order code; "ai": a staff chat assistant.
  assigned_via?: string
  // A wrong assignment can still be corrected: no money has moved for it.
  replaceable?: boolean
}

export interface RoutePoint {
  code: string
  name: string
  lat: number
  lng: number
}

export interface ShipmentRoute {
  from?: RoutePoint
  to?: RoutePoint
}

export interface ShipmentEvent {
  id: string
  code: string
  label: string
  description?: string
  phase: string
  at: string
  source: string
}

export interface ConnectionView {
  provider: string
  available: boolean
  configured: boolean
  enabled: boolean
  sandbox: boolean
  sandbox_only: boolean
  shop_id: string
  partner_configured?: boolean
  webhook_configured?: boolean
  webhook_url?: string
  webhook_registered?: boolean
  last_webhook_at?: string
  // Environments that can book now (false: production, true: sandbox).
  booking_environments?: boolean[]
}

export interface RemoteWebhook {
  id: string
  event: string
  endpoint: string
  ours: boolean
}

export interface ActionResult {
  ok: boolean
  message: string
  webhook_url?: string
  registered: boolean
  webhooks?: RemoteWebhook[]
  shipment?: Shipment
}

export const emptyCatalog = (): ShippingCatalog => ({ sources: [], phases: [], brands: [], detail_fields: [] })

// A catalog as the server sends it: an older server has no booking profile.
type CatalogInput = Partial<Omit<ShippingCatalog, 'sources'>> & {
  sources?: (Omit<SourceProfile, 'booking'> & { booking?: Partial<BookingProfile> })[]
}

export function normalizeCatalog(data: CatalogInput | undefined): ShippingCatalog {
  return {
    sources: (Array.isArray(data?.sources) ? data.sources : []).map(source => ({
      ...source,
      fields: Array.isArray(source.fields) ? source.fields : [],
      actions: Array.isArray(source.actions) ? source.actions : [],
      statuses: Array.isArray(source.statuses) ? source.statuses : [],
      booking: {
        locations: source.booking?.locations === true,
        quotes: source.booking?.quotes === true,
        sender: source.booking?.sender === true,
      },
    })),
    phases: Array.isArray(data?.phases) ? data.phases : [],
    brands: Array.isArray(data?.brands) ? data.brands : [],
    detail_fields: Array.isArray(data?.detail_fields) ? data.detail_fields : [],
  }
}

const english = (locale: string) => locale.startsWith('en')

export function localized(item: { label: string; label_en?: string }, locale: string) {
  return english(locale) && item.label_en ? item.label_en : item.label
}

// Vuetify colour for a catalog tone.
export function toneColor(tone: string | undefined) {
  switch (tone) {
    case 'info': case 'primary': case 'success': case 'warning': case 'error':
      return tone
    default:
      return 'grey'
  }
}

export function phaseInfo(catalog: ShippingCatalog, key: string | undefined): PhaseInfo | undefined {
  return catalog.phases.find(phase => phase.key === key)
}

// The main track (booked → delivered), in step order.
export function trackPhases(catalog: ShippingCatalog): PhaseInfo[] {
  const seen = new Set<number>()
  return catalog.phases
    .filter(phase => phase.step >= 0 && !phase.problem)
    .sort((a, b) => a.step - b.step)
    .filter(phase => !seen.has(phase.step) && seen.add(phase.step))
}

// How far the parcel got on the main track: its own step, or for a return,
// cancellation or incident the furthest step its timeline reached.
export function reachedStep(catalog: ShippingCatalog, phase: string | undefined, events: ShipmentEvent[] = []) {
  const own = phaseInfo(catalog, phase)?.step ?? -1
  if (own >= 0) return own
  return events.reduce((best, event) => Math.max(best, phaseInfo(catalog, event.phase)?.step ?? -1), -1)
}

// How far along the main track a parcel is, 0 (booked) to 1 (delivered):
// where the tracking map places it between its pickup and delivery areas.
// Carriers send no position, so this is the status, not a GPS fix.
export function trackProgress(catalog: ShippingCatalog, phase: string | undefined, events: ShipmentEvent[] = []) {
  const track = trackPhases(catalog)
  if (track.length < 2) return 0
  const step = reachedStep(catalog, phase, events)
  const index = track.findIndex(item => item.step === step)
  return index <= 0 ? 0 : index / (track.length - 1)
}

// The colour a shipment shows in: its phase's tone, or before the carrier
// confirms the booking, the booking state's.
export function shipmentTone(catalog: ShippingCatalog, shipment: Shipment) {
  if (shipment.state === 'rejected') return 'error'
  if (shipment.state === 'creating' || shipment.state === 'unconfirmed') return 'warning'
  return toneColor(phaseInfo(catalog, shipment.phase)?.tone || 'info')
}

export function sourceProfile(catalog: ShippingCatalog, key: string) {
  return catalog.sources.find(source => source.key === key)
}

export function brandOf(catalog: ShippingCatalog, key: string | undefined): CarrierBrand | undefined {
  return key ? catalog.brands.find(brand => brand.key === key) : undefined
}

export function shipmentCode(shipment: Shipment) {
  return shipment.display_code || shipment.tracking_code || shipment.carrier_code || shipment.client_ref
}

// The code a customer tracks a parcel by: the carrier's, never CQA's own
// reference (the AI shipment tool shows the same).
export function trackingNumber(shipment: Shipment) {
  return shipment.display_code || shipment.tracking_code || shipment.carrier_code || ''
}

// A parcel the carrier took, with a code the customer can track: what the
// customer card and the AI shipment tool show.
export function canShare(shipment: Shipment) {
  return shipment.state === 'created' && !!trackingNumber(shipment)
}

export function needsIdentity(shipment: Shipment) {
  return shipment.origin === 'carrier' && !shipment.assigned_at
}

// An assigned parcel can still get its order linked, a notice group or
// start billing; what is set never changes here (see canReplaceIdentity).
export function canCompleteIdentity(shipment: Shipment) {
  return shipment.origin === 'carrier' && !!shipment.assigned_at && shipment.state === 'created' &&
    (!shipment.order_code || !shipment.crm_group_id || (!shipment.sandbox && !shipment.bill_shipping && shipment.debt_state === 'tracking_only'))
}

// An imported parcel assigned to the wrong customer, group or order can be
// corrected while no money has moved for it (the server decides).
export function canReplaceIdentity(shipment: Shipment) {
  return shipment.origin === 'carrier' && shipment.state === 'created' && !!shipment.assigned_at && !!shipment.replaceable
}

// Assigned and tracked, but no group hears about it.
export function noNoticeGroup(shipment: Shipment) {
  return shipment.state === 'created' && !!shipment.customer_code && !shipment.crm_group_id &&
    (shipment.origin !== 'carrier' || !!shipment.assigned_at)
}

// A place name as people write it, for matching a source's own list:
// no accents, no "Tỉnh", "Thành phố", "Phường", "Xã"... in front.
export function placeKey(name: string) {
  return name.normalize('NFD').replace(/[\u0300-\u036f]/g, '').replace(/[đĐ]/g, 'd').toLowerCase()
    .replace(/[.,]/g, ' ')
    .replace(/^\s*(tinh|thanh pho|tp|phuong|xa|thi tran|thi xa|dac khu|quan|huyen)\s+/, '')
    .replace(/\s+/g, ' ').trim()
}

// The one place of a source's list a typed name names (undefined when none
// or several fit).
export function matchPlace<T extends { name: string }>(items: T[], name: string): T | undefined {
  const wanted = placeKey(name)
  if (!wanted) return undefined
  const exact = items.filter(item => item.name.trim().toLowerCase() === name.trim().toLowerCase())
  if (exact.length === 1) return exact[0]
  const keyed = items.filter(item => placeKey(item.name) === wanted)
  return keyed.length === 1 ? keyed[0] : undefined
}

// A shop order code ("ĐH000016", "DHWS060343"): what the parcel's order
// field may hold. Same rule as the server.
export const orderCodePattern = /^[\p{L}\p{N}][\p{L}\p{N} ._/-]{0,63}$/u

export interface DetailLine {
  key: string
  label: string
  value: string
  href?: string
}

export interface DetailGroup {
  key: string
  lines: DetailLine[]
}

const groupOrder = ['route', 'parcel', 'carrier', 'money', 'other']

function humanize(key: string) {
  const text = key.replace(/_/g, ' ').trim()
  return text.charAt(0).toUpperCase() + text.slice(1)
}

function formatDate(value: unknown, locale: string) {
  const date = typeof value === 'number' ? new Date(value < 1e12 ? value * 1000 : value) : new Date(String(value))
  if (Number.isNaN(date.getTime())) return String(value)
  return new Intl.DateTimeFormat(english(locale) ? 'en-GB' : 'vi-VN', {
    dateStyle: 'short', timeStyle: 'short', timeZone: 'Asia/Ho_Chi_Minh',
  }).format(date)
}

export function formatMoney(amount: unknown, locale: string) {
  const value = Number(amount)
  if (amount == null || amount === '' || Number.isNaN(value)) return '—'
  return new Intl.NumberFormat(english(locale) ? 'en-US' : 'vi-VN', { style: 'currency', currency: 'VND', maximumFractionDigits: 0 }).format(value)
}

// formatDetail renders one detail value by its catalog format; '' hides it.
export function formatDetail(field: DetailField | undefined, value: unknown, locale: string): string {
  if (value == null || value === '') return ''
  switch (field?.format) {
    case 'money':
      return formatMoney(value, locale)
    case 'grams': {
      const grams = Number(value)
      if (Number.isNaN(grams)) return String(value)
      return grams >= 1000 ? `${(grams / 1000).toLocaleString(english(locale) ? 'en-US' : 'vi-VN', { maximumFractionDigits: 2 })} kg` : `${grams} g`
    }
    case 'flag':
      return value === true || value === 1 || value === '1' || value === 'true' ? (english(locale) ? 'Yes' : 'Có') : ''
    case 'payer':
      if (String(value) === '1') return english(locale) ? 'Sender pays' : 'Người gửi trả'
      if (String(value) === '0') return english(locale) ? 'Recipient pays' : 'Người nhận trả'
      return String(value)
    case 'datetime':
      return formatDate(value, locale)
    default:
      return typeof value === 'object' ? JSON.stringify(value) : String(value)
  }
}

// customerDetails keeps what a customer may read, as the server's
// CustomerDetails does: catalog fields not marked for staff. Keys the catalog
// does not know stay with staff.
export function customerDetails(catalog: ShippingCatalog, details: Record<string, unknown> | undefined) {
  const open = new Set(catalog.detail_fields.filter(field => !field.staff).map(field => field.key))
  return Object.fromEntries(Object.entries(details || {}).filter(([key]) => open.has(key)))
}

// groupDetails lays a shipment's details out by catalog group; keys the
// catalog does not know yet still show, under "other", with their own name.
export function groupDetails(catalog: ShippingCatalog, details: Record<string, unknown> | undefined, locale: string): DetailGroup[] {
  if (!details) return []
  const groups = new Map<string, DetailLine[]>()
  const known = new Map(catalog.detail_fields.map(field => [field.key, field]))
  const ordered = [
    ...catalog.detail_fields.map(field => field.key).filter(key => key in details),
    ...Object.keys(details).filter(key => !known.has(key)).sort(),
  ]
  for (const key of ordered) {
    if (key.startsWith('_')) continue
    const field = known.get(key)
    const value = formatDetail(field, details[key], locale)
    if (!value) continue
    const group = field?.group || 'other'
    const line: DetailLine = { key, label: field ? localized(field, locale) : humanize(key), value }
    if (field?.format === 'url' && /^https:\/\//.test(value)) line.href = value
    groups.set(group, [...(groups.get(group) || []), line])
  }
  return [...groups.entries()]
    .sort(([a], [b]) => (groupOrder.indexOf(a) + 1 || 99) - (groupOrder.indexOf(b) + 1 || 99))
    .map(([key, lines]) => ({ key, lines }))
}

export function relativeTime(value: string | undefined, locale: string, now = Date.now()) {
  if (!value) return ''
  const at = new Date(value).getTime()
  if (Number.isNaN(at)) return ''
  const seconds = Math.round((at - now) / 1000)
  const format = new Intl.RelativeTimeFormat(english(locale) ? 'en' : 'vi', { numeric: 'auto' })
  const units: [Intl.RelativeTimeFormatUnit, number][] = [['day', 86400], ['hour', 3600], ['minute', 60]]
  for (const [unit, size] of units) {
    if (Math.abs(seconds) >= size) return format.format(Math.round(seconds / size), unit)
  }
  return format.format(0, 'minute')
}

export function formatTime(value: string | undefined, locale: string) {
  return value ? formatDate(value, locale) : ''
}

// Board filters: each is a test on a shipment's phase or identity, so the
// counts and the list always agree.
export type BoardFilter = 'all' | 'problem' | 'active' | 'identity' | 'delivered' | 'closed'

export function matchesFilter(catalog: ShippingCatalog, shipment: Shipment, filter: BoardFilter) {
  const phase = phaseInfo(catalog, shipment.phase)
  switch (filter) {
    case 'problem':
      return !!phase?.problem || shipment.state === 'rejected' || shipment.state === 'unconfirmed'
    case 'active':
      return !phase?.terminal && !phase?.problem && shipment.state === 'created'
    case 'identity':
      return needsIdentity(shipment)
    case 'delivered':
      return shipment.phase === 'delivered'
    case 'closed':
      return !!phase?.terminal && shipment.phase !== 'delivered'
    default:
      return true
  }
}
