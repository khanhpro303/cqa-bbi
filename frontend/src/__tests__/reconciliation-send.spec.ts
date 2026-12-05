import { describe, expect, it } from 'vitest'
import {
  defaultRecConfig, describeRecSchedule, formatRunAt, monthsBackLabel, parseRecConfig,
  recConfigProblem, recipientKey, recScheduleProblem,
} from '../utils/reconciliation-send'

describe('reconciliation send helpers', () => {
  it('describes schedules in plain Vietnamese', () => {
    expect(describeRecSchedule({ repeat: 'monthly', month_day: 1, time: '09:00' })).toBe('Ngày 1 hằng tháng lúc 09:00')
    expect(describeRecSchedule({ repeat: 'monthly', month_day: 0, time: '17:30' })).toBe('Ngày cuối mỗi tháng lúc 17:30')
    expect(describeRecSchedule({ repeat: 'weekly', weekdays: [0, 6], every_weeks: 2, month_day: 0, time: '08:00' }))
      .toBe('2 tuần một lần, Thứ 7, Chủ nhật lúc 08:00')
    expect(monthsBackLabel(1)).toBe('Tháng trước ngày gửi')
  })

  it('keys recipients like the server', () => {
    expect(recipientKey({ code: 'KH01', via: 'group', group_id: 'g1' })).toBe('KH01|group|g1')
    expect(recipientKey({ code: 'KH01', via: 'email', email: 'A@B.vn' })).toBe('KH01|email|a@b.vn')
  })

  it('says what is missing before the next step', () => {
    const c = defaultRecConfig()
    expect(recConfigProblem(c)).toBe('Chọn kênh gửi đi')
    c.sender = { kind: 'personal_zalo', channel_id: 'c1' }
    expect(recConfigProblem(c)).toBe('Thêm ít nhất một khách')
    c.recipients = [{ code: 'KH01', via: '' }]
    expect(recConfigProblem(c)).toBe('Chọn nơi nhận cho KH01')
    c.recipients = [{ code: 'KH01', via: 'direct', customer_id: 'z1' }]
    expect(recConfigProblem(c)).toBe('')
    expect(recScheduleProblem({ repeat: 'weekly', weekdays: [], month_day: 0, time: '09:00' })).toBe('Chọn ít nhất một thứ trong tuần')
    expect(recScheduleProblem({ repeat: 'weekly', weekdays: [6], every_weeks: 2, month_day: 0, time: '09:00' })).toBe('Gửi cách tuần cần ngày bắt đầu')
  })

  it('parses stored configs and shows tenant wall-clock times', () => {
    const c = parseRecConfig('{"sender":{"kind":"email","route_id":"r"},"schedule":{"repeat":"weekly","weekdays":[1]}}')
    expect(c.sender.kind).toBe('email')
    expect(c.schedule.time).toBe('09:00')
    expect(c.message.mode).toBe('template')
    expect(formatRunAt('2027-01-01T09:00:00+07:00')).toBe('Thứ 6, 01/01/2027 09:00')
  })
})
