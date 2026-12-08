// Helpers for the product recommendation job dashboard.

export interface RecommendRun {
  id: string
  started_at: string
  finished_at: string | null
  status: string
  summary: string
  error_message: string
}

export interface RecommendRunSummary {
  message?: string
  warnings?: string[]
  due_customers?: number
  due_cycles?: number
  overdue_cycles?: number
  cycles?: number
  cobuy_rules?: number
  profiles?: number
  customers?: number
  purchases?: number
  sku_vectors?: number
  baskets?: number
  history_since?: string
  sales_tenant?: string
  customer_summaries?: number
}

export interface TableSort {
  column: string
  direction: 'ascending' | 'descending'
}

export function nextTableSort(current: TableSort | null, column: string): TableSort {
  const reverse = current?.column === column && current.direction === 'ascending'
  return { column, direction: reverse ? 'descending' : 'ascending' }
}

const vietnameseSort = new Intl.Collator('vi-VN', { numeric: true })

export function sortTableRows<Row>(rows: Row[], sort: TableSort | null, value: (row: Row, column: string) => string | number | null | undefined): Row[] {
  if (!sort) return rows
  const direction = sort.direction === 'ascending' ? 1 : -1
  return [...rows].sort((a, b) => {
    const left = value(a, sort.column)
    const right = value(b, sort.column)
    if (left == null) return right == null ? 0 : 1
    if (right == null) return -1
    if (typeof left === 'number' && typeof right === 'number') return direction * (left - right)
    return direction * vietnameseSort.compare(String(left), String(right))
  })
}

export function parseRunSummary(raw: string | null | undefined): RecommendRunSummary {
  if (!raw) return {}
  try {
    const v = JSON.parse(raw)
    return v && typeof v === 'object' ? v : {}
  } catch {
    return {}
  }
}

const dailyCron = /^(\d{1,2}) (\d{1,2}) \* \* \*$/

/** "HH:MM" of a once-a-day cron ("30 1 * * *" → "01:30"), "" otherwise. */
export function cronDailyTime(cron: string): string {
  const m = dailyCron.exec((cron || '').trim())
  if (!m) return ''
  const min = Number(m[1])
  const hour = Number(m[2])
  if (min > 59 || hour > 23) return ''
  return `${String(hour).padStart(2, '0')}:${String(min).padStart(2, '0')}`
}

/** The once-a-day cron of "HH:MM" ("01:30" → "30 1 * * *"), "" when invalid. */
export function dailyTimeCron(time: string): string {
  const m = /^(\d{1,2}):(\d{2})$/.exec((time || '').trim())
  if (!m) return ''
  const hour = Number(m[1])
  const min = Number(m[2])
  if (hour > 23 || min > 59) return ''
  return `${min} ${hour} * * *`
}

/** Plain-language schedule for the info card. */
export function describeSchedule(cron: string, active: boolean): string {
  if (!active) return 'Đang tắt (chỉ chạy khi bấm Chạy ngay)'
  const time = cronDailyTime(cron)
  return time ? `Hằng ngày lúc ${time}` : `Theo lịch cron "${cron}"`
}

export type TrendMetric = 'due_customers' | 'cycles' | 'cobuy_rules' | 'profiles'

/** One metric across finished successful runs, oldest first, newest `limit`. */
export function trendPoints(runs: RecommendRun[], metric: TrendMetric, limit = 30): { at: string; value: number }[] {
  return runs
    .filter(r => r.status === 'success')
    .map(r => ({ at: r.started_at, value: parseRunSummary(r.summary)[metric] }))
    .filter((p): p is { at: string; value: number } => typeof p.value === 'number')
    .sort((a, b) => new Date(a.at).getTime() - new Date(b.at).getTime())
    .slice(-limit)
}

export interface CustomerGroupShare {
  group: string
  share: number
}

export interface DueLinePreview {
  line: string
  status: string
  next_due_at: string
  avg_qty: number
}

export interface CustomerInsightRow {
  customer_code: string
  name: string
  region?: string
  has_vector: boolean
  orders: number
  lines: number
  last_order_at: string | null
  recency_days: number
  frequency: number
  monetary: number
  rfm: string
  rfm_segment: string
  top_groups: CustomerGroupShare[]
  cycles_count: number
  overdue_count: number
  due_soon_count: number
  lapsed_count: number
  due_lines: DueLinePreview[]
}

export interface RFMSegmentSummary {
  segment: string
  customers: number
  due_customers: number
  vector_customers: number
  monetary: number
}

export interface CycleStatusSummary {
  cycles: number
  customers: number
}

export interface RecentOrderItem {
  sku: string
  name: string
  quantity: number
  amount?: number
  image_url?: string
}

export interface RecentOrderSummary {
  date: string
  order_refs?: string[]
  amount?: number
  quantity?: number
  items: RecentOrderItem[]
}

export const CYCLE_STATUS_LABELS: Record<string, string> = {
  due_soon: 'Sắp đến hạn',
  overdue: 'Quá hạn',
  lapsed: 'Có vẻ đã ngừng nhập',
  not_due: 'Chưa đến hạn',
}

export const CYCLE_STATUS_COLORS: Record<string, string> = {
  due_soon: 'warning',
  overdue: 'error',
  lapsed: 'grey',
  not_due: 'success',
}

export function cycleStatusLabel(status: string): string {
  return CYCLE_STATUS_LABELS[status] || status
}

export function cycleStatusColor(status: string): string {
  return CYCLE_STATUS_COLORS[status] || 'grey'
}

export const RFM_SEGMENT_COLORS: Record<string, string> = {
  'Khách VIP': 'success',
  'Khách trung thành': 'primary',
  'Khách mới / ít nhập': 'info',
  'Cần chăm sóc': 'teal',
  'Có nguy cơ rời bỏ': 'warning',
  'Lâu không nhập': 'grey',
}

export function rfmSegmentColor(segment?: string | null): string {
  return RFM_SEGMENT_COLORS[(segment || '').trim()] || 'grey'
}

export const RECOMMEND_STREAMS = [
  { key: 'reminder', title: 'Nhắc nhập lại', icon: 'mdi-calendar-refresh' },
  { key: 'cobuy', title: 'Mua kèm', icon: 'mdi-cart-plus' },
  { key: 'upsell', title: 'Upsell', icon: 'mdi-trending-up' },
  { key: 'expand', title: 'Mở rộng mã', icon: 'mdi-shape-plus' },
  { key: 'similar', title: 'Tương tự', icon: 'mdi-auto-fix' },
] as const

const QTY_BASIS_LABELS: Record<string, string> = {
  customer_recent_orders: 'TB 5 lần gần nhất',
  bought_with_order_lines: 'khi mua kèm',
  all_customers_median: 'phổ biến ở khách khác',
}

export function qtyBasisLabel(basis: string): string {
  return QTY_BASIS_LABELS[basis] || basis
}

const QUERY_SOURCE_LABELS: Record<string, string> = {
  'customer+basket': 'khẩu vị khách + sản phẩm đang bàn',
  basket: 'chỉ sản phẩm đang bàn',
  customer: 'chỉ khẩu vị khách',
  basket_rules: 'sản phẩm đang bàn chưa có vector (chỉ luật mua kèm)',
  history: 'lịch sử chưa có vector (chỉ chu kỳ nhập)',
}

export function querySourceLabel(query: string): string {
  return QUERY_SOURCE_LABELS[query] || query
}

const DROP_REASON_LABELS: Record<string, string> = {
  in_order: 'đang trong đơn',
  recent_purchase: 'vừa nhập',
  unpriced: 'chưa có giá',
  out_of_scope: 'ngoài phạm vi',
  out_of_stock: 'hết hàng',
  no_vector: 'chưa có vector',
}

export function droppedSummaryText(dropped?: Record<string, number>): string {
  const parts = Object.entries(dropped || {})
    .filter(([, count]) => count > 0)
    .map(([key, count]) => `${count} ${DROP_REASON_LABELS[key] || key}`)
  return parts.length ? parts.join(', ') : 'không'
}

export function formatRecommendNumber(v: unknown): string {
  return typeof v === 'number' && Number.isFinite(v) ? v.toLocaleString('vi-VN') : '—'
}

export function formatRecommendDecimal(v: unknown, maxDigits?: number): string {
  if (typeof v !== 'number' || !Number.isFinite(v)) return '—'
  const digits = maxDigits ?? (v > 0 && v < 1 ? 2 : 1)
  return v.toLocaleString('vi-VN', { maximumFractionDigits: digits })
}

export function formatRecommendPercent(v?: number | null): string {
  return `${Math.round((v || 0) * 100)}%`
}

export function formatRecommendMoney(v?: number | null): string {
  if (typeof v !== 'number' || !Number.isFinite(v)) return '—'
  return `${Math.round(v).toLocaleString('vi-VN')}đ`
}

export function formatCompactMoney(v?: number | null): string {
  if (typeof v !== 'number' || !Number.isFinite(v)) return '—'
  const abs = Math.abs(v)
  if (abs >= 1_000_000_000) return `${(v / 1_000_000_000).toLocaleString('vi-VN', { maximumFractionDigits: 2 })} tỷ`
  if (abs >= 1_000_000) return `${(v / 1_000_000).toLocaleString('vi-VN', { maximumFractionDigits: 1 })} tr`
  return `${Math.round(v).toLocaleString('vi-VN')}đ`
}

export function formatRecommendPriceRange(item: { price_from?: number; price_to?: number }): string {
  const from = item.price_from || 0
  const to = item.price_to || 0
  if (!to || to === from) return formatRecommendMoney(from)
  return `${formatRecommendMoney(from)} – ${formatRecommendMoney(to)}`
}

export function cleanCustomerName(code?: string | null, name?: string | null): string {
  const trimmed = (name || '').trim()
  if (!trimmed) return ''
  const c = (code || '').trim()
  if (c) {
    const upper = trimmed.toUpperCase()
    const cUpper = c.toUpperCase()
    if (upper === cUpper) return ''
    for (const sep of [' - ', ' — ', ' – ']) {
      if (upper.startsWith(cUpper + sep)) {
        return trimmed.slice(c.length + sep.length).trim()
      }
    }
  }
  return trimmed
}

export function formatCustomerTitle(code?: string | null, name?: string | null): string {
  const clean = cleanCustomerName(code, name)
  return clean ? `${code} - ${clean}` : code || ''
}

export function isValidRecommendDate(t?: string | null): t is string {
  return !!t && !String(t).startsWith('0001-') && Number.isFinite(new Date(t).getTime())
}

export function recommendDateValue(t?: string | null): number | null {
  return isValidRecommendDate(t) ? Date.parse(t) : null
}

export function formatRecommendDate(t?: string | null): string {
  return isValidRecommendDate(t)
    ? new Intl.DateTimeFormat('vi-VN', { timeZone: 'Asia/Ho_Chi_Minh', year: 'numeric', month: '2-digit', day: '2-digit' }).format(new Date(t))
    : '—'
}

export function formatRecommendTime(t?: string | null): string {
  if (!isValidRecommendDate(t)) return '—'
  return new Intl.DateTimeFormat('vi-VN', {
    timeZone: 'Asia/Ho_Chi_Minh',
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  }).format(new Date(t))
}

export function recommendErrText(e: any): string {
  return e?.response?.data?.message || e?.response?.data?.error || e?.message || 'Lỗi'
}

export function orderItemCount(order?: RecentOrderSummary | null): number {
  return Array.isArray(order?.items) ? order.items.length : 0
}

export function orderTotalQuantity(order?: RecentOrderSummary | null): number {
  if (typeof order?.quantity === 'number' && Number.isFinite(order.quantity) && order.quantity > 0) {
    return order.quantity
  }
  return (order?.items || []).reduce((sum, item) => {
    const qty = typeof item.quantity === 'number' && Number.isFinite(item.quantity) ? item.quantity : 0
    return sum + qty
  }, 0)
}

export function orderTotalAmount(order?: RecentOrderSummary | null): number | null {
  if (typeof order?.amount === 'number' && Number.isFinite(order.amount)) {
    return order.amount
  }
  let total: number | null = null
  for (const item of order?.items ?? []) {
    if (typeof item.amount === 'number' && Number.isFinite(item.amount)) {
      total = (total ?? 0) + item.amount
    }
  }
  return total
}

/** Accept http(s) URLs and safe root-relative paths; reject unsafe schemes. */
export function safeProductImageUrl(raw?: string | null): string {
  const value = (raw || '').trim()
  if (!value) return ''
  if (value.startsWith('/') && !value.startsWith('//')) return value
  try {
    const parsed = new URL(value)
    return parsed.protocol === 'https:' || parsed.protocol === 'http:' ? parsed.toString() : ''
  } catch {
    return ''
  }
}
