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

/** "21:30"; '—' when there is none. */
export function clockTime(value: string | null | undefined, locale: string): string {
  const at = new Date(value || NaN)
  return Number.isNaN(at.getTime()) ? '—' : new Intl.DateTimeFormat(locale, { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' }).format(at)
}

/** The day of a moment, "Thứ 3, 29/12/2026", and what people call it while it is near: "Hôm nay", "Hôm qua". */
export function dayOf(value: string | null | undefined, locale: string, now = Date.now()): { key: string; near: string; date: string } {
  const at = new Date(value || NaN)
  if (Number.isNaN(at.getTime())) return { key: '', near: '', date: '—' }
  // Noon to noon: a day of 23 or 25 hours still counts as one.
  const noon = (time: Date) => new Date(time).setHours(12, 0, 0, 0)
  const days = Math.round((noon(at) - noon(new Date(now))) / 86_400_000)
  const near = days === 0 || days === -1 ? new Intl.RelativeTimeFormat(locale, { numeric: 'auto' }).format(days, 'day') : ''
  return {
    key: at.toDateString(),
    near: near.charAt(0).toLocaleUpperCase(locale) + near.slice(1),
    date: new Intl.DateTimeFormat(locale, { weekday: 'short', day: '2-digit', month: '2-digit', year: 'numeric' }).format(at),
  }
}

/** "09:00 01/01/2027" of a time the server wrote on the company's clock ("2027-01-01T09:00:00+07:00"), whatever clock this device has. */
export function companyTime(value: string | null | undefined): string {
  const [, year, month, day, clock] = /^(\d{4})-(\d\d)-(\d\d)T(\d\d:\d\d)/.exec(value ?? '') ?? []
  return clock ? `${clock} ${day}/${month}/${year}` : '—'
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
