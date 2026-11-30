import { describe, expect, it } from 'vitest'
import { cronDailyTime, dailyTimeCron, describeSchedule, parseRunSummary, trendPoints } from '../utils/recommend-job'

describe('recommend job helpers', () => {
  it('converts between a daily cron and a time', () => {
    expect(cronDailyTime('30 1 * * *')).toBe('01:30')
    expect(cronDailyTime('0 23 * * *')).toBe('23:00')
    expect(cronDailyTime('0 */6 * * *')).toBe('')
    expect(cronDailyTime('61 1 * * *')).toBe('')
    expect(dailyTimeCron('01:30')).toBe('30 1 * * *')
    expect(dailyTimeCron('24:00')).toBe('')
    expect(dailyTimeCron('')).toBe('')
  })

  it('describes the schedule in plain words', () => {
    expect(describeSchedule('30 1 * * *', true)).toBe('Hằng ngày lúc 01:30')
    expect(describeSchedule('0 */6 * * *', true)).toContain('0 */6 * * *')
    expect(describeSchedule('30 1 * * *', false)).toContain('Đang tắt')
  })

  it('charts one metric over successful runs, oldest first', () => {
    const run = (id: string, at: string, status: string, summary: object | string) => ({
      id, started_at: at, finished_at: at, status, error_message: '', summary: typeof summary === 'string' ? summary : JSON.stringify(summary),
    })
    const runs = [
      run('c', '2026-11-29T18:30:00Z', 'success', { due_customers: 12 }),
      run('b', '2026-11-28T18:30:00Z', 'error', { due_customers: 0 }),
      run('a', '2026-11-27T18:30:00Z', 'success', { due_customers: 9 }),
      run('old', '2026-11-26T18:30:00Z', 'success', { message: 'before the counts existed' }),
      run('bad', '2026-11-25T18:30:00Z', 'success', 'not json'),
    ]
    expect(trendPoints(runs, 'due_customers').map(p => p.value)).toEqual([9, 12])
    expect(trendPoints(runs, 'due_customers', 1).map(p => p.value)).toEqual([12])
    expect(parseRunSummary('not json')).toEqual({})
  })
})
