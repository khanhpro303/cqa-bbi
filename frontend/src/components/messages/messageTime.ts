/** "Th 6, 27/11/2026, 14:05": the full time behind a short one; '—' when there is none. */
export function exactTime(value: string | null | undefined, locale: string): string {
  const at = new Date(value || NaN)
  if (Number.isNaN(at.getTime())) return '—'
  return new Intl.DateTimeFormat(locale, {
    weekday: 'short', day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit', hourCycle: 'h23',
  }).format(at)
}

/** How long ago, in a few letters; from a week on, the day. */
export function shortTimeAgo(value: string | null | undefined, locale: string, now = Date.now()): string {
  const at = new Date(value || NaN)
  if (Number.isNaN(at.getTime())) return '—'
  const minutes = Math.max(0, Math.floor((now - at.getTime()) / 60000))
  const ago = new Intl.RelativeTimeFormat(locale, { numeric: 'auto', style: 'short' })
  if (minutes < 1) return ago.format(0, 'second')
  if (minutes < 60) return ago.format(-minutes, 'minute')
  if (minutes < 24 * 60) return ago.format(-Math.floor(minutes / 60), 'hour')
  if (minutes < 7 * 24 * 60) return ago.format(-Math.floor(minutes / (24 * 60)), 'day')
  const sameYear = at.getFullYear() === new Date(now).getFullYear()
  return new Intl.DateTimeFormat(locale, { day: '2-digit', month: '2-digit', year: sameYear ? undefined : '2-digit' }).format(at)
}
