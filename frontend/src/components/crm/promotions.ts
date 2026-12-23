import type { PromotionProducts } from './promotion-products'

/** What GET /crm/promotions returns, and how one program is read out loud. */
export type PromotionSource = 'mini_app' | 'web_dealer'
export type CatalogState = 'not_ready' | 'unconfigured' | 'pending' | 'current' | 'stale' | 'unavailable'
export type Approval = {
  program_code: string
  all_customers: boolean
  customer_codes: string[]
  pool_buy_skus?: boolean
  repeat_gifts: boolean
}
export type Condition = {
  kind?: string
  condition_code?: string
  buy_quantity?: number
  buy_skus?: string[]
  buy_slots?: string[][]
  buy_quantity_pooled?: boolean
  gift_quantity?: number
  gift_skus?: string[]
  min_invoice_amount?: number
  discount_type?: string
  discount_value?: number
  discount_quantity?: number
  discount_skus?: string[]
  discount_percent_by_sku?: Record<string, number>
  gift_stock_state?: 'available' | 'unavailable' | 'unknown'
  requires_confirmation?: boolean
}
export type Program = {
  source?: PromotionSource
  source_id?: string
  program_code: string
  program_name: string
  promotion_type?: string
  starts_at?: string
  ends_at?: string
  conditions: Condition[]
  source_status?: 'active' | 'inactive'
  scope?: string
  usage_mode?: string
  warn_if_used?: boolean
  multiply_gift_quantity?: boolean
  multiply_discount_quantity?: boolean
  exclude_other_promotions?: boolean
  audience_unmapped?: boolean
  audience?: Approval
  sku_names?: Record<string, string>
}
export type Job = { id: string; is_active: boolean }
export type Catalog = {
  state: CatalogState
  last_success_at?: string
  programs: Program[]
  pending_programs?: Program[]
  discovery_limited?: boolean
  incomplete_count?: number
  products?: PromotionProducts
  job?: Job
}

const dateFormat = new Intl.DateTimeFormat('vi-VN', { dateStyle: 'short', timeStyle: 'short', timeZone: 'Asia/Ho_Chi_Minh' })
const numberFormat = new Intl.NumberFormat('vi-VN')
const moneyFormat = new Intl.NumberFormat('vi-VN', { style: 'currency', currency: 'VND' })
export const formatDate = (iso: string) => dateFormat.format(new Date(iso))
export const formatNumber = (value: number) => numberFormat.format(value)
export const formatMoney = (value: number) => moneyFormat.format(value)
/** 50000 → 50k, 1250000 → 1,25tr: the way prices are said, for tight places. Never rounded: what has no short form stays whole. */
const shortMoney = (value: number) => {
  const [unit, name] = value >= 1e6 ? [1e6, 'tr'] : [1e3, 'k']
  return value >= unit && value % (unit / 1e3) === 0 ? `${formatNumber(value / unit)}${name}` : `${formatNumber(value)}đ`
}

/** The source writes the zero date for "no limit". */
const bound = (iso?: string) => {
  const time = iso ? Date.parse(iso) : NaN
  return time > Date.UTC(1971, 0, 1) ? time : undefined
}

export function formatValidity(program: Program) {
  const starts = bound(program.starts_at) ? formatDate(program.starts_at!) : 'không giới hạn đầu'
  const ends = bound(program.ends_at) ? formatDate(program.ends_at!) : 'không giới hạn cuối'
  return `Hiệu lực ${starts} – ${ends}`
}

export type Phase = 'upcoming' | 'running' | 'ended'
export interface Timing {
  phase: Phase
  /** How long is left, in the largest unit that fits. */
  text: string
  /** Share of the running time that is gone, 0 to 1. Unknown without both ends. */
  gone?: number
  /** Ends within three days. */
  urgent: boolean
}
const hour = 3_600_000
const span = (ms: number) => ms >= 24 * hour ? `${Math.ceil(ms / (24 * hour))} ngày` : ms >= hour ? `${Math.ceil(ms / hour)} giờ` : 'chưa đến 1 giờ'

export function timingOf(program: Program, now: number): Timing {
  const starts = bound(program.starts_at)
  const ends = bound(program.ends_at)
  if (starts && starts > now) return { phase: 'upcoming', text: `Bắt đầu sau ${span(starts - now)}`, urgent: false }
  if (!ends) return { phase: 'running', text: 'Không giới hạn ngày kết thúc', urgent: false }
  if (ends <= now) return { phase: 'ended', text: 'Đã hết hạn', urgent: false }
  return {
    phase: 'running',
    text: `Còn ${span(ends - now)}`,
    gone: starts && (now - starts) / (ends - starts),
    urgent: ends - now < 72 * hour,
  }
}

const hasItems = (value?: object) => Object.keys(value ?? {}).length > 0
export const givesGift = (rule: Condition) => Boolean(rule.gift_quantity || rule.gift_skus?.length)
export const givesDiscount = (rule: Condition) =>
  Boolean(rule.discount_value || rule.discount_skus?.length || hasItems(rule.discount_percent_by_sku))
export const asksPurchase = (rule: Condition) => Boolean(rule.buy_quantity || rule.buy_skus?.length || rule.buy_slots?.length)
/** Gift stock or a rule the staff must confirm before promising it. */
export const needsCheck = (rule: Condition) =>
  Boolean(rule.requires_confirmation || rule.gift_stock_state === 'unknown' || rule.gift_stock_state === 'unavailable')

export const boughtSKUs = (rule: Condition) => rule.buy_slots?.length ? rule.buy_slots.flat() : rule.buy_skus ?? []
export const discountSKUs = (rule: Condition) =>
  [...new Set([...(rule.discount_skus ?? []), ...Object.keys(rule.discount_percent_by_sku ?? {})])]

export type Tone = 'gift' | 'discount' | 'combo' | 'invoice' | 'default'
export interface Category { tone: Tone; label: string; icon: string }
/** For `--promo-tone`: every piece that belongs to a program wears its color. */
export const toneColors: Record<Tone, string> = {
  gift: '143, 83, 199',
  discount: '3, 137, 120',
  combo: '72, 101, 210',
  invoice: '191, 114, 33',
  default: 'var(--v-theme-primary)',
}

export function categoryOf(program: Program): Category {
  const rules = program.conditions ?? []
  const gift = program.promotion_type?.includes('gift') || rules.some(givesGift)
  const discount = program.promotion_type?.includes('discount') || rules.some(givesDiscount)
  if (program.scope === 'product_combo' || rules.some(rule => rule.buy_slots?.length)) {
    return { tone: 'combo', label: gift ? 'Combo tặng hàng' : discount ? 'Combo giảm giá' : 'Combo', icon: 'mdi-layers-outline' }
  }
  if (program.scope === 'invoice' || rules.some(rule => rule.min_invoice_amount)) {
    return { tone: 'invoice', label: gift ? 'Đơn hàng nhận quà' : discount ? 'Giảm giá theo đơn' : 'Theo giá trị đơn', icon: 'mdi-receipt-text-outline' }
  }
  if (gift) return { tone: 'gift', label: discount ? 'Tặng hàng và giảm giá' : 'Mua hàng tặng hàng', icon: 'mdi-gift-outline' }
  if (discount) return { tone: 'discount', label: 'Mua hàng giảm giá', icon: 'mdi-sale-outline' }
  return { tone: 'default', label: 'Khuyến mãi sản phẩm', icon: 'mdi-tag-outline' }
}

/**
 * What the stub of a ticket says. Gifts carry no number: how many pieces come
 * from which SKU is for the rule to say.
 */
export function headlineOf(program: Program): { lead: string; value?: string } {
  const rules = program.conditions ?? []
  const percents = rules.flatMap(rule => [
    ...(rule.discount_value && rule.discount_type === 'percent' ? [rule.discount_value] : []),
    ...Object.values(rule.discount_percent_by_sku ?? {}),
  ]).filter(value => value > 0)
  const amounts = rules.flatMap(rule => rule.discount_value && rule.discount_type !== 'percent' ? [rule.discount_value] : [])
  const values = percents.length ? percents : amounts
  if (values.length) {
    const most = Math.max(...values)
    return {
      lead: values.some(value => value !== most) || (percents.length && amounts.length) ? 'Giảm đến' : 'Giảm',
      value: percents.length ? `${formatNumber(most)}%` : shortMoney(most),
    }
  }
  if (program.promotion_type?.includes('gift') || rules.some(givesGift)) return { lead: 'Tặng quà' }
  if (program.promotion_type?.includes('discount')) return { lead: 'Giảm giá' }
  return { lead: 'Ưu đãi' }
}

/** What the dealer has to buy, in one line. */
export function describePurchase(rule: Condition, webDealer: boolean) {
  if (rule.buy_slots?.length) return 'Mua đủ bộ theo nhóm'
  if (!rule.buy_quantity) return 'Sản phẩm mua'
  const quantity = formatNumber(rule.buy_quantity)
  if ((rule.buy_skus?.length ?? 0) <= 1) return `Mua ${quantity} món`
  if (rule.buy_quantity_pooled) return `Mua ${quantity} món trong nhóm`
  if (webDealer) return `Mua đủ ${quantity} món trên cùng một SKU trong nhóm`
  return `Ngưỡng mua ${quantity} món · SKU theo thể lệ`
}

export function describeAudience(program: Program) {
  const audience = program.audience
  if (!audience) return ''
  if (audience.all_customers) return 'Tất cả đại lý đã xác minh'
  if (program.audience_unmapped) return 'Không có đại lý đủ điều kiện'
  if (audience.customer_codes?.length) return `Đại lý ${audience.customer_codes.join(', ')}`
  return 'Đại lý theo danh sách áp dụng'
}

/** Rules that change how the program is applied, beyond what is bought and given. */
export function applicationNotes(program: Program, webDealer: boolean): { label: string; warn?: boolean }[] {
  return [
    { label: 'Cộng dồn SKU mua', when: program.audience?.pool_buy_skus },
    { label: 'Nhân quà theo bội số', when: program.audience?.repeat_gifts || (webDealer && program.multiply_gift_quantity) },
    { label: 'Nhân lượng giảm theo bội số', when: webDealer && program.multiply_discount_quantity },
    { label: 'Một lần mỗi đại lý', when: webDealer && program.usage_mode === 'once' },
    { label: 'Kiểm tra đã sử dụng', when: webDealer && program.warn_if_used, warn: true },
    { label: 'Không cộng dồn CTKM', when: webDealer && program.exclude_other_promotions, warn: true },
  ].filter(note => note.when)
}
