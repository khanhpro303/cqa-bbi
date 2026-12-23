import { expect, it } from 'vitest'
import { groupDays } from '../components/dashboard/chartDate'

const days = (from: string, count: number) => Array.from({ length: count }, (_, index) => ({
  date: new Date(Date.parse(`${from}T00:00:00Z`) + index * 86_400_000).toISOString().slice(0, 10), value: 1,
}))
const total = (bars: { value: number }[]) => bars.reduce((sum, bar) => sum + bar.value, 0)

it.each([[1, 'day', 1], [45, 'day', 45], [46, 'week', 7], [190, 'week', 28], [366, 'month', 13]] as const)(
  'draws %i days by %s and loses no count', (count, span, bars) => {
    const grouped = groupDays(days('2026-01-01', count))
    expect(grouped.span).toBe(span)
    expect(grouped.bars).toHaveLength(bars)
    expect(total(grouped.bars)).toBe(count)
  })

it('starts weeks on Monday and keeps the part of a week at either end', () => {
  // 2026-01-01 is a Thursday.
  const { bars } = groupDays(days('2026-01-01', 60))
  expect(bars[0]).toEqual({ from: '2026-01-01', to: '2026-01-04', value: 4 })
  expect(bars[1]).toEqual({ from: '2026-01-05', to: '2026-01-11', value: 7 })
  expect(bars[bars.length - 1]!.to).toBe('2026-03-01')
})
