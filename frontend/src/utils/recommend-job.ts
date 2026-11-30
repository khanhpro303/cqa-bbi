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
