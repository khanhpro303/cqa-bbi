import { foldSearchText } from '../chat-memory/labels'

/** One row of GET /crm/cloudify-customers. */
export interface CloudifyCustomer {
  customer_code: string
  name: string
  address: string
  region: string
  province: string
  province_code: string
  cloudify_phone: string
  cqa_phone: string
  zalo_user_id: string
  verify_token: string
  avatar: string
}

export type LinkStatus = 'linked' | 'pending_qr' | 'unconfigured'

export const linkStatuses: { value: LinkStatus; icon: string; tone?: 'success' | 'warning' }[] = [
  { value: 'linked', icon: 'mdi-link-variant', tone: 'success' },
  { value: 'pending_qr', icon: 'mdi-qrcode-scan', tone: 'warning' },
  { value: 'unconfigured', icon: 'mdi-cellphone-off' },
]

export interface PhoneLine { number: string; sources: ('cloudify' | 'cqa')[] }

export interface CustomerRow extends CloudifyCustomer {
  status: LinkStatus
  /** '' when the address names no province. */
  provinceKey: string
  phones: PhoneLine[]
  haystack: string
}

export interface ProvinceTally {
  /** '' for the customers whose address names no province. */
  key: string
  code: string
  name: string
  region: string
  total: number
  /** Those the search and the status leave. */
  count: number
  /** Those the search leaves, by status. */
  statuses: Record<LinkStatus, number>
}

/** Marks, case and repeated spaces do not matter in a search. */
const searchable = (value?: string | null) => foldSearchText(value).replace(/\s+/g, ' ')
const digits = (phone: string) => phone.replace(/\D/g, '')

/** The same number in both systems is one line with both sources. */
function phoneLines(cloudify: string, cqa: string): PhoneLine[] {
  const lines: PhoneLine[] = []
  if (cloudify) lines.push({ number: cloudify, sources: ['cloudify'] })
  if (cqa) {
    if (cloudify && digits(cloudify) === digits(cqa)) lines[0]!.sources.push('cqa')
    else lines.push({ number: cqa, sources: ['cqa'] })
  }
  return lines
}

export function toRow(raw: Partial<CloudifyCustomer> & { customer_code: string }): CustomerRow {
  const text = (value?: string | null) => (value || '').trim()
  const customer: CloudifyCustomer = {
    customer_code: raw.customer_code,
    name: text(raw.name),
    address: text(raw.address),
    region: text(raw.region),
    province: text(raw.province),
    province_code: text(raw.province_code),
    cloudify_phone: text(raw.cloudify_phone),
    cqa_phone: text(raw.cqa_phone),
    zalo_user_id: text(raw.zalo_user_id),
    verify_token: text(raw.verify_token),
    avatar: text(raw.avatar),
  }
  return {
    ...customer,
    status: customer.zalo_user_id ? 'linked' : customer.cqa_phone ? 'pending_qr' : 'unconfigured',
    provinceKey: customer.province_code || foldSearchText(customer.province),
    phones: phoneLines(customer.cloudify_phone, customer.cqa_phone),
    haystack: [
      customer.customer_code, customer.name, customer.address, customer.province, customer.region,
      customer.cloudify_phone, customer.cqa_phone, customer.verify_token,
    ].map(searchable).join('\n'),
  }
}

/**
 * Rows with the whole phrase in one field. Matching word by word would let the
 * 7 of "Quận 7" come from any phone number.
 */
export function searchRows(rows: CustomerRow[], search?: string | null): CustomerRow[] {
  const phrase = searchable(search)
  return phrase ? rows.filter(row => row.haystack.includes(phrase)) : rows
}

/**
 * Provinces by number of customers, those without one last. The order follows
 * all rows, so tiles keep their place while a search or status changes counts.
 */
export function tallyProvinces(all: CustomerRow[], searched: CustomerRow[], status: LinkStatus | 'all'): ProvinceTally[] {
  const tallies = new Map<string, ProvinceTally>()
  for (const row of all) {
    const tally = tallies.get(row.provinceKey)
    if (tally) tally.total++
    else tallies.set(row.provinceKey, {
      key: row.provinceKey, code: row.province_code, name: row.province, region: row.region,
      total: 1, count: 0, statuses: { linked: 0, pending_qr: 0, unconfigured: 0 },
    })
  }
  for (const row of searched) {
    const tally = tallies.get(row.provinceKey)!
    tally.statuses[row.status]++
    if (status === 'all' || row.status === status) tally.count++
  }
  return [...tallies.values()].sort((a, b) =>
    Number(!a.key) - Number(!b.key) || b.total - a.total || a.name.localeCompare(b.name, 'vi'))
}
