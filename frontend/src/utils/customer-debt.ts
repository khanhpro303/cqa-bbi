export const CUSTOMER_DEBT_REPORT = 'customer_debt_report'
export const customerDebtTimeZone = 'Asia/Ho_Chi_Minh'
export const reminderTokens = [
  'customer_name',
  'customer_code',
  'as_of',
  'total_outstanding',
  'due_amount',
  'overdue_amount',
  'due_today_amount',
  'due_soon_amount',
  'oldest_due_date',
  'currency',
  'credit_amount',
  'closing_balance',
  'next_due_date',
  'next_due_amount',
  'days_until_due',
  'overdue_days',
  'upcoming_days',
] as const

export interface CustomerDebtConfig {
  start_date: string
  branch: string
  currency: string
  account: string
  include_dependent_branches: boolean
  reminder_template: string
  overdue_reminder_template: string
  upcoming_reminder_template: string
  upcoming_days?: number
}

export interface CustomerDebtTotals {
  total_outstanding: number
  due_amount: number
  overdue_amount: number
  due_today_amount: number
  due_soon_amount: number
  future_amount: number
  unknown_due_amount: number
  credit_amount: number
  open_items: number
  overdue_items: number
  overdue_1_30: number
  overdue_31_60: number
  overdue_61_90: number
  overdue_over_90: number
}

export interface CustomerDebtCustomer {
  code: string
  name: string
  totals: CustomerDebtTotals
  oldest_due_date?: string
  closing_balance?: number
  next_due_date?: string
  next_due_amount?: number
  days_until_next_due?: number
  max_overdue_days?: number
}

/**
 * The total receivable split by payment date, from the oldest debt to what is
 * not due yet. Every open balance is in exactly one part (backend Totals.add).
 */
export const customerDebtParts = [
  { key: 'overdue_over_90', label: 'debt_aging_90_plus' },
  { key: 'overdue_61_90', label: 'debt_aging_61_90' },
  { key: 'overdue_31_60', label: 'debt_aging_31_60' },
  { key: 'overdue_1_30', label: 'debt_aging_1_30' },
  { key: 'due_today_amount', label: 'debt_today' },
  { key: 'due_soon_amount', label: 'debt_soon' },
  { key: 'later_amount', label: 'debt_later' },
  { key: 'unknown_due_amount', label: 'debt_unknown' },
] as const

export type CustomerDebtPart = typeof customerDebtParts[number]['key']
export type CustomerDebtFilter = 'all' | 'overdue_amount' | 'credit_amount' | CustomerDebtPart

/** What a customer (or the report) owes in one part or figure. */
export function customerDebtOf(totals: CustomerDebtTotals, key: Exclude<CustomerDebtFilter, 'all'>): number {
  // Due later is future without the soon window; rounded because amounts have two decimals.
  if (key === 'later_amount') return Math.max(0, Math.round((totals.future_amount - totals.due_soon_amount) * 100) / 100)
  return totals[key]
}

export interface CustomerDebtReport {
  as_of: string
  start_date: string
  branch: string
  currency: string
  upcoming_days?: number
  due_dates_estimated?: boolean
  totals: CustomerDebtTotals
  customers: CustomerDebtCustomer[] | null
}

export interface CustomerDebtSnapshot {
  report: CustomerDebtReport | null
  snapshot_at: string | null
  latest_run: {
    id: string
    status: string
    started_at: string
    finished_at: string | null
    error_message?: string
  } | null
  config: CustomerDebtConfig
}

export function defaultCustomerDebtConfig(): CustomerDebtConfig {
  return {
    start_date: '',
    branch: '',
    currency: 'VND',
    account: '',
    include_dependent_branches: true,
    reminder_template: '',
    overdue_reminder_template: '',
    upcoming_reminder_template: '',
    upcoming_days: 7,
  }
}

export function parseCustomerDebtConfig(config: string): CustomerDebtConfig {
  try {
    return { ...defaultCustomerDebtConfig(), ...JSON.parse(config) }
  } catch {
    return defaultCustomerDebtConfig()
  }
}

export function customerDebtToday(): string {
  return new Intl.DateTimeFormat('sv-SE', { timeZone: customerDebtTimeZone }).format(new Date())
}

export function customerDebtConfigProblem(config: CustomerDebtConfig): string {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(config.start_date) || config.start_date > customerDebtToday()) return 'debt_validation_start'
  if (config.currency.trim() && !/^[A-Za-z]{3}$/.test(config.currency.trim())) return 'debt_validation_currency'
  const days = config.upcoming_days ?? 7
  if (!Number.isInteger(days) || days < 1 || days > 90) return 'debt_validation_upcoming_days'
  const allowedTokens: readonly string[] = reminderTokens
  for (const template of [config.reminder_template, config.overdue_reminder_template, config.upcoming_reminder_template]) {
    if ([...template].length > 2000) return 'debt_validation_template_length'
    for (const token of template.matchAll(/\{\{([^{}]*)\}\}/g)) {
      if (!allowedTokens.includes(token[1]?.trim() ?? '')) return 'debt_validation_template_token'
    }
  }
  return ''
}

export function customerDebtDate(value: string, locale: string): string {
  return new Intl.DateTimeFormat(locale, { day: '2-digit', month: '2-digit', year: 'numeric', timeZone: customerDebtTimeZone })
    .format(new Date(value))
}

/** Whole days from one report date (YYYY-MM-DD) to another. */
export function customerDebtDaysBetween(from: string, to: string): number {
  return Math.round((Date.parse(to) - Date.parse(from)) / 86_400_000)
}

export function customerDebtAmount(value: number, currency: string, locale: string): string {
  return new Intl.NumberFormat(locale, { style: 'currency', currency, minimumFractionDigits: 0, maximumFractionDigits: 2 }).format(value)
}

/** The number alone, for a table whose head names the currency. */
export function customerDebtNumber(value: number, locale: string): string {
  return new Intl.NumberFormat(locale, { minimumFractionDigits: 0, maximumFractionDigits: 2 }).format(value)
}
