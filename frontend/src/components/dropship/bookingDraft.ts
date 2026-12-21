// A booking the staff chat assistant prepared (dropship.BookingDraft): the
// link it sends opens the booking form with "#draft=<base64url JSON>". The
// fragment never reaches the server; staff check the form, pick a quote and
// book as usual. Only known fields of the right type are taken.

export interface BookingDraft {
  provider?: string
  customer_code?: string
  group?: string
  order_reference?: string
  recipient: Partial<Record<'name' | 'phone' | 'address' | 'province' | 'district' | 'ward' | 'street', string>>
  parcel: {
    description?: string
    weight_grams?: number
    length_cm?: number
    width_cm?: number
    height_cm?: number
    declared_value?: number
  }
}

const textFields = ['provider', 'customer_code', 'group', 'order_reference'] as const
const addressFields = ['name', 'phone', 'address', 'province', 'district', 'ward', 'street'] as const
const numberFields = ['weight_grams', 'length_cm', 'width_cm', 'height_cm', 'declared_value'] as const

function text(value: unknown, max: number) {
  return typeof value === 'string' && value.trim() && value.length <= max ? value.trim() : undefined
}

export function readBookingDraft(hash: string): BookingDraft | null {
  const match = /^#draft=([A-Za-z0-9_-]{1,8000})$/.exec(hash || '')
  if (!match) return null
  let raw: unknown
  try {
    const base64 = match[1].replace(/-/g, '+').replace(/_/g, '/')
    const bytes = Uint8Array.from(atob(base64 + '='.repeat((4 - base64.length % 4) % 4)), char => char.charCodeAt(0))
    raw = JSON.parse(new TextDecoder().decode(bytes))
  } catch {
    return null
  }
  if (!raw || typeof raw !== 'object') return null
  const input = raw as Record<string, unknown>
  const draft: BookingDraft = { recipient: {}, parcel: {} }
  for (const key of textFields) draft[key] = text(input[key], 255)
  const recipient = input.recipient && typeof input.recipient === 'object' ? input.recipient as Record<string, unknown> : {}
  for (const key of addressFields) draft.recipient[key] = text(recipient[key], 500)
  const parcel = input.parcel && typeof input.parcel === 'object' ? input.parcel as Record<string, unknown> : {}
  draft.parcel.description = text(parcel.description, 250)
  for (const key of numberFields) {
    const value = parcel[key]
    if (typeof value === 'number' && Number.isInteger(value) && value > 0 && value <= 5_000_000) draft.parcel[key] = value
  }
  return draft
}
