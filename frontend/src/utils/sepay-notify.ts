// "Báo tiền chuyển khoản (SePay)" job (job_type sepay_transfer_notify): it has
// no clock schedule; it runs each time SePay reports a bank transaction.

export const SEPAY_TRANSFER_NOTIFY = 'sepay_transfer_notify'
export const EVENT_SCHEDULE = 'event'

export interface SePayAccount { number: string; label?: string }
export interface SePayNotifyConfig {
  directions: ('in' | 'out')[]
  accounts: SePayAccount[]
  min_amount: number
  match_customer: boolean
}

export function defaultSePayConfig(): SePayNotifyConfig {
  return { directions: ['in'], accounts: [], min_amount: 0, match_customer: false }
}

export function parseSePayConfig(raw: unknown): SePayNotifyConfig {
  let v: any = {}
  try { v = typeof raw === 'string' ? JSON.parse(raw || '{}') : (raw || {}) } catch { v = {} }
  if (!v || Array.isArray(v)) v = {}
  const dirs = Array.isArray(v.directions) ? v.directions.filter((d: string) => d === 'in' || d === 'out') : []
  return {
    directions: dirs.length ? dirs : ['in'],
    accounts: Array.isArray(v.accounts)
      ? v.accounts.filter((a: any) => a && typeof a.number === 'string').map((a: any) => ({ number: a.number, label: a.label || '' }))
      : [],
    min_amount: Number(v.min_amount) > 0 ? Math.floor(Number(v.min_amount)) : 0,
    match_customer: v.match_customer === true,
  }
}

export function sepayConfigProblem(cfg: SePayNotifyConfig): string {
  if (!cfg.directions.length) return 'Chọn ít nhất một loại: tiền vào hoặc tiền ra'
  if (cfg.min_amount < 0) return 'Số tiền tối thiểu không được âm'
  if (cfg.accounts.some(a => !a.number.trim())) return 'Có dòng tài khoản chưa nhập số tài khoản'
  if (cfg.accounts.length > 50) return 'Tối đa 50 tài khoản'
  return ''
}

export function formatVND(amount: number): string {
  return `${Math.round(amount || 0).toLocaleString('vi-VN')}đ`
}

export function maskAccount(number: string): string {
  const n = (number || '').trim()
  return n.length <= 4 ? n : `••${n.slice(-4)}`
}

export function sepayWebhookURL(path: string): string {
  return `${window.location.origin}${path}`
}
