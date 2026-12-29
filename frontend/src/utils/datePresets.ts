/** The ranges the home page and the cost page offer. The words are `dash_range_<preset>`. */
export const DATE_PRESETS = ['today', '7days', '28days', 'month', 'quarter', 'year'] as const
export type DatePreset = typeof DATE_PRESETS[number]

/** First and last day, both included, as YYYY-MM-DD. */
export interface Days { from: string; to: string }

/** A calendar day where the person is. Not toISOString, which is a day behind in the morning. */
const dayOf = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`

export function presetDays(preset: DatePreset, now = new Date()): Days {
  const [y, m, d] = [now.getFullYear(), now.getMonth(), now.getDate()]
  const from = {
    today: () => new Date(y, m, d),
    '7days': () => new Date(y, m, d - 6),
    '28days': () => new Date(y, m, d - 27),
    month: () => new Date(y, m, 1),
    quarter: () => new Date(y, m - m % 3, 1),
    year: () => new Date(y, 0, 1),
  }[preset]()
  return { from: dayOf(from), to: dayOf(now) }
}

/** The preset that gives just these days, '' when they were picked by hand. */
export function presetOf(days: Days, now = new Date()): DatePreset | '' {
  return DATE_PRESETS.find(preset => {
    const { from, to } = presetDays(preset, now)
    return from === days.from && to === days.to
  }) ?? ''
}
