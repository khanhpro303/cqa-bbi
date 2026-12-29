import { relativeTime } from '../agent-sessions/sessionFormat'

/** "Thứ 6, 27/11/2026 14:05": the full time behind a short one. Keep one when there are many to write. */
export function exactTimeFormat(locale: string): Intl.DateTimeFormat {
  return new Intl.DateTimeFormat(locale, {
    weekday: 'short', day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit', hourCycle: 'h23',
  })
}

/** The full time of one moment; '—' when there is none. */
export function exactTime(value: string | null | undefined, locale: string): string {
  const at = new Date(value || NaN)
  return Number.isNaN(at.getTime()) ? '—' : exactTimeFormat(locale).format(at)
}

const WEEK = 7 * 24 * 60 * 60 * 1000

/** How long ago, in a few letters; from a week on, only the day. */
export function shortTimeAgo(value: string | null | undefined, locale: string, now = Date.now()): string {
  const at = new Date(value || NaN)
  if (!value || Number.isNaN(at.getTime())) return '—'
  if (now - at.getTime() < WEEK) {
    const words = relativeTime(value, locale, now)
    return words.charAt(0).toLocaleUpperCase(locale) + words.slice(1)
  }
  const sameYear = at.getFullYear() === new Date(now).getFullYear()
  return new Intl.DateTimeFormat(locale, { day: '2-digit', month: '2-digit', year: sameYear ? undefined : '2-digit' }).format(at)
}
