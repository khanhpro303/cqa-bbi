// "Gửi đối soát định kỳ" job (job_type reconciliation_send): config shape,
// defaults and the plain-Vietnamese labels the screens share.

export const RECONCILIATION_SEND_JOB = 'reconciliation_send'

export type SenderKind = 'personal_zalo' | 'zalo_oa' | 'email'
export type Via = 'direct' | 'group' | 'email'
export type MessageMode = 'none' | 'template' | 'ai'

export interface RecSender { kind: SenderKind | ''; channel_id?: string; route_id?: string }
export interface RecRecipient {
  code: string
  name?: string
  via: Via | ''
  customer_id?: string
  group_id?: string
  email?: string
  label?: string
}
export interface RecSchedule {
  repeat: 'weekly' | 'monthly'
  weekdays?: number[]
  every_weeks?: number
  month_day: number
  time: string
  start_date?: string
}
export interface RecConfig {
  sender: RecSender
  recipients: RecRecipient[]
  schedule: RecSchedule
  period: { months_back: number }
  message: { mode: MessageMode; extra_instructions?: string; include_summary?: boolean }
}

export interface SenderOption {
  kind: SenderKind
  channel_id?: string
  route_id?: string
  name: string
  detail?: string
  ok: boolean
  reason?: string
}

export interface RouteOption {
  via: Via
  customer_id?: string
  group_id?: string
  email?: string
  label: string
  ok: boolean
  reason_code?: string
  reason?: string
}

export interface CustomerResult { code: string; name: string; options: RouteOption[] }
export interface RecipientCheck { key: string; code: string; ok: boolean; reason_code?: string; reason?: string }
export interface RunPlan { at: string; period: string }

export function defaultRecConfig(): RecConfig {
  return {
    sender: { kind: '' },
    recipients: [],
    schedule: { repeat: 'monthly', month_day: 1, time: '09:00', weekdays: [], every_weeks: 1, start_date: '' },
    period: { months_back: 1 },
    message: { mode: 'template', extra_instructions: '', include_summary: true },
  }
}

export function parseRecConfig(raw: unknown): RecConfig {
  const base = defaultRecConfig()
  let v: any = raw
  if (typeof raw === 'string') {
    try { v = JSON.parse(raw || '{}') } catch { v = {} }
  }
  if (!v || typeof v !== 'object' || Array.isArray(v)) return base
  const schedule = { ...base.schedule, ...(v.schedule || {}) }
  if (!Array.isArray(schedule.weekdays)) schedule.weekdays = []
  if (!schedule.every_weeks) schedule.every_weeks = 1
  return {
    sender: { ...base.sender, ...(v.sender || {}) },
    recipients: Array.isArray(v.recipients) ? v.recipients.map((r: any) => ({ ...r })) : [],
    schedule,
    period: { months_back: Number(v.period?.months_back ?? base.period.months_back) || 0 },
    message: { ...base.message, ...(v.message || {}) },
  }
}

// recipientKey mirrors Recipient.Key() on the server.
export function recipientKey(r: RecRecipient): string {
  const target = r.via === 'group' ? r.group_id : r.via === 'email' ? (r.email || '').toLowerCase() : r.customer_id
  return `${r.code}|${r.via}|${target || ''}`
}

export const WEEKDAYS = [
  { value: 1, short: 'T2', title: 'Thứ 2' },
  { value: 2, short: 'T3', title: 'Thứ 3' },
  { value: 3, short: 'T4', title: 'Thứ 4' },
  { value: 4, short: 'T5', title: 'Thứ 5' },
  { value: 5, short: 'T6', title: 'Thứ 6' },
  { value: 6, short: 'T7', title: 'Thứ 7' },
  { value: 0, short: 'CN', title: 'Chủ nhật' },
]

export function monthsBackLabel(n: number): string {
  if (n === 0) return 'Tháng của ngày gửi'
  if (n === 1) return 'Tháng trước ngày gửi'
  return `${n} tháng trước ngày gửi`
}

export function senderKindLabel(kind: string): string {
  return kind === 'personal_zalo' ? 'Zalo cá nhân' : kind === 'zalo_oa' ? 'Zalo OA' : kind === 'email' ? 'Email' : ''
}

export function describeRecSchedule(s: RecSchedule): string {
  const time = s.time || '09:00'
  if (s.repeat === 'weekly') {
    const days = (s.weekdays || []).slice().sort((a, b) => ((a + 6) % 7) - ((b + 6) % 7))
      .map(d => WEEKDAYS.find(w => w.value === d)?.title || '').filter(Boolean).join(', ')
    const every = (s.every_weeks || 1) > 1 ? `${s.every_weeks} tuần một lần` : 'Hằng tuần'
    return `${every}, ${days || '(chưa chọn thứ)'} lúc ${time}`
  }
  if (!s.month_day) return `Ngày cuối mỗi tháng lúc ${time}`
  return `Ngày ${s.month_day} hằng tháng lúc ${time}`
}

export function messageModeLabel(mode: string): string {
  return mode === 'ai' ? 'AI soạn riêng cho từng khách' : mode === 'none' ? 'Chỉ gửi file' : 'Lời nhắn mẫu'
}

export const SEND_STATUS: Record<string, { label: string; color: string; icon: string }> = {
  sent: { label: 'Đã gửi', color: 'success', icon: 'mdi-check-circle' },
  unconfirmed: { label: 'Chưa xác nhận', color: 'warning', icon: 'mdi-help-circle' },
  failed: { label: 'Lỗi', color: 'error', icon: 'mdi-alert-circle' },
  skipped: { label: 'Bỏ qua', color: 'grey', icon: 'mdi-skip-next-circle' },
  sending: { label: 'Đang gửi', color: 'info', icon: 'mdi-progress-upload' },
  ready: { label: 'Sẵn sàng', color: 'success', icon: 'mdi-check' },
  problem: { label: 'Cần xử lý', color: 'warning', icon: 'mdi-alert' },
}

export function viaLabel(via: string): string {
  return via === 'group' ? 'Nhóm CRM' : via === 'email' ? 'Email' : 'Nhắn riêng'
}

export function formatPeriod(period: string): string {
  // "2026-11" -> "11/2026"
  const m = /^(\d{4})-(\d{2})$/.exec(period || '')
  return m ? `${m[2]}/${m[1]}` : period
}

export function formatDay(iso: string): string {
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(iso || '')
  return m ? `${m[3]}/${m[2]}/${m[1]}` : iso
}

export function formatRunAt(iso: string): string {
  // The server sends tenant wall-clock times ("2027-01-01T09:00:00+07:00"):
  // show them as written, whatever the browser's time zone.
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})/.exec(iso || '')
  if (!m) return iso
  const weekday = new Date(Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3]))).getUTCDay()
  const wd = WEEKDAYS.find(w => w.value === weekday)?.title || ''
  return `${wd}, ${m[3]}/${m[2]}/${m[1]} ${m[4]}:${m[5]}`
}

// recConfigProblem explains what step 2 still misses ('' when complete).
export function recConfigProblem(c: RecConfig): string {
  if (!c.sender.kind) return 'Chọn kênh gửi đi'
  if (!c.recipients.length) return 'Thêm ít nhất một khách'
  for (const r of c.recipients) {
    if (c.sender.kind === 'email') {
      if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(r.email || '')) return `Nhập email nhận cho ${r.code}`
    } else if (!r.via || !(r.customer_id || r.group_id)) {
      return `Chọn nơi nhận cho ${r.code}`
    }
  }
  return ''
}

// recScheduleProblem explains what the schedule still misses.
export function recScheduleProblem(s: RecSchedule): string {
  if (!/^([01]\d|2[0-3]):[0-5]\d$/.test(s.time || '')) return 'Nhập giờ gửi'
  if (s.repeat === 'weekly') {
    if (!(s.weekdays || []).length) return 'Chọn ít nhất một thứ trong tuần'
    if ((s.every_weeks || 1) > 1 && !s.start_date) return 'Gửi cách tuần cần ngày bắt đầu'
  }
  return ''
}
