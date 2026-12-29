import { describe, expect, it } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import { closed, daysWithin, keepSlots, opened, sliceFilters, sliceOf, sliceQuery, WHOLE, type CostSlice } from '../components/ai-cost/slice'
import { DATE_PRESETS, presetDays, presetOf } from '../utils/datePresets'

const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/costs', name: 'costs', component: {} }] })
/** Through a real address, as the browser keeps it. */
const throughAddress = (slice: CostSlice, before = {}) => {
  const { fullPath } = router.resolve({ name: 'costs', query: { ...before, ...sliceQuery(slice) } })
  return { fullPath, slice: sliceOf(router.resolve(fullPath).query) }
}

describe('the slice of the AI spend', () => {
  it('survives the address, with its order and the part that has no name', () => {
    const slice: CostSlice = { by: 'task', path: [{ by: 'employee', key: 'u-1' }, { by: 'agent', key: '' }, { by: 'area', key: 'erp' }], days: { from: '2026-12-01', to: '2026-12-07' } }
    expect(throughAddress(slice).slice).toEqual(slice)
    const day: CostSlice = { ...slice, days: { from: '2026-12-01', to: '2026-12-01' } }
    expect(throughAddress(day).fullPath).not.toContain('day_to')
    expect(throughAddress(day).slice).toEqual(day)
  })

  it('clears from the address what was closed, and leaves the rest of it', () => {
    const before = { from: '2026-12-01', provider: 'claude', by: 'task', area: 'erp', employee: 'u-1', day: '2026-12-02' }
    expect(throughAddress({ by: '', path: [{ by: 'employee', key: 'u-1' }], days: null }, before).fullPath).toBe('/costs?from=2026-12-01&provider=claude&employee=u-1')
    expect(throughAddress(WHOLE, before).slice).toEqual(WHOLE)
  })

  it('reads nonsense in an address as nothing', () => {
    expect(sliceOf({ by: 'day', day: 'yesterday', page: '2', from: '2026-12-01' })).toEqual(WHOLE)
  })

  it('opens a part and closes it back to the list it was picked from', () => {
    const people: CostSlice = { by: 'employee', path: [{ by: 'area', key: 'erp' }], days: null }
    const one = opened(people, 'employee', 'u-1')
    expect(one).toEqual({ by: '', path: [{ by: 'area', key: 'erp' }, { by: 'employee', key: 'u-1' }], days: null })
    expect(sliceFilters(one)).toEqual({ area: 'erp', employee: 'u-1' })
    expect(closed(one, 'employee')).toEqual(people)
  })

  it('lets go of days outside the range', () => {
    const slice: CostSlice = { ...WHOLE, days: { from: '2026-12-01', to: '2026-12-07' } }
    expect(daysWithin(slice, { from: '2026-12-01', to: '2026-12-31' })).toEqual(slice.days)
    expect(daysWithin(slice, {})).toEqual(slice.days)
    expect(daysWithin(slice, { from: '2026-12-02', to: '2026-12-31' })).toBeNull()
    expect(daysWithin(slice, { from: '2026-11-02', to: '2026-12-06' })).toBeNull()
  })

  it('keeps the color of a part that stays', () => {
    const first = keepSlots(new Map(), ['a', 'b', 'c'])
    expect([...first]).toEqual([['a', 0], ['b', 1], ['c', 2]])
    expect([...keepSlots(first, ['c', 'd', 'a', 'e'])]).toEqual([['c', 2], ['d', 1], ['a', 0], ['e', 3]])
    expect([...keepSlots(first, ['c'])]).toEqual([['c', 2]])
  })
})

it('names the days of each range where the person is, before 7 in the morning too', () => {
  const now = new Date(2026, 10, 9, 3)
  expect(Object.fromEntries(DATE_PRESETS.map(preset => [preset, presetDays(preset, now).from]))).toEqual({
    today: '2026-11-09', '7days': '2026-11-03', '28days': '2026-10-13', month: '2026-11-01', quarter: '2026-10-01', year: '2026-01-01',
  })
  for (const preset of DATE_PRESETS) {
    expect(presetDays(preset, now).to).toBe('2026-11-09')
    expect(presetOf(presetDays(preset, now), now)).toBe(preset)
  }
  expect(presetOf({ from: '2026-11-02', to: '2026-11-08' }, now)).toBe('')
})
