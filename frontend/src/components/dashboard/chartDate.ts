export function formatDashboardDate(value: string, includeYear = false): string {
  const parts = /^(\d{4})-(\d{2})-(\d{2})(?=$|[T ])/.exec(value)
  if (!parts) return value

  // Keep the calendar day assigned by the API, even if the timestamp has an offset.
  const [, year, month, day] = parts
  return includeYear ? `${day}/${month}/${year}` : `${day}/${month}`
}

export function formatCashflowPeriod(period: { date: string; end_date?: string }, includeYear = false): string {
  const start = formatDashboardDate(period.date, includeYear)
  if (!period.end_date || period.end_date === period.date) return start
  return `${start} – ${formatDashboardDate(period.end_date, includeYear)}`
}

export type DaySpan = 'day' | 'week' | 'month'
export interface DaySum { from: string; to: string; value: number }

/**
 * Adds up daily counts so that a long range still gives bars wide enough to
 * read: days for a month or so, weeks (from Monday) for half a year, then months.
 */
export function groupDays(days: readonly { date: string; value: number }[]): { span: DaySpan; bars: DaySum[] } {
  const span: DaySpan = days.length <= 45 ? 'day' : days.length <= 190 ? 'week' : 'month'
  const bars: DaySum[] = []
  for (const { date, value } of days) {
    const day = date.slice(0, 10)
    const last = bars[bars.length - 1]
    const opens = !last || span === 'day' ||
      (span === 'week' ? new Date(`${day}T00:00:00Z`).getUTCDay() === 1 : last.from.slice(0, 7) !== day.slice(0, 7))
    if (opens) bars.push({ from: day, to: day, value })
    else {
      last.to = day
      last.value += value
    }
  }
  return { span, bars }
}
