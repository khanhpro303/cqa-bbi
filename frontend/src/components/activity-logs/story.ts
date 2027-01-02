// Turns the raw detail of a log entry into words. The backend writes details
// for machines and developers ("Job 'X': 0 analyzed, 0 passed"), and those
// entries stay in the database, so they are read here instead of rewritten there.
// A detail no rule knows is shown as it is.
import { channelTypeLabel } from '../../utils/channel'
import { chatToolLabel } from '../app-chat/words'
import type { ActivityLog, Speech, Tone, Translate } from './events'

export interface Story {
  /** What the event is about: a job, a channel, a person, a document. */
  subject?: string
  text?: string
  error?: string
  /** Replaces the color of the event. */
  tone?: Tone
}

interface Teller extends Speech {
  /** Numbers are written the way of this language. */
  locale: string
  /** The name of a user of the workspace, or '' when they are not in it. */
  person: (id: string) => string
}

type Rule = [RegExp, (match: string[], teller: Teller) => Story]

const list = (parts: string[]) => `${parts.join(', ')}.`
const sentence = (text: string) => text.charAt(0).toUpperCase() + text.slice(1)
/** A name for a code when there is one, else the code. */
const named = ({ t, te }: Speech, prefix: string, code: string) => te(prefix + code) ? t(prefix + code) : code

const FIELD: Record<string, string> = {
  url: 'address', db: 'database', username: 'account', password: 'password', token: 'token',
}

function changedFields(raw: string, { t }: Speech): string {
  const names = raw.split(', ').map(field => {
    const key = field.split(' ')[0]!
    return FIELD[key] ? t(`al_field_${FIELD[key]}`) : key
  })
  return t('al_fields', { fields: [...new Set(names)].join(', ') })
}

const JOB_TYPE: Record<string, string> = {
  qc_analysis: 'job_qc', classification: 'job_classification', chatbot_toggle: 'job_chatbot_toggle',
  erp_product_cache: 'job_erp_product_cache', erp_customer_cache: 'job_erp_customer_cache',
  ops_daily_report: 'nav_ops_reports', product_recommendations: 'nav_recommendations', work_suggestions: 'wsug_name',
}

function device(agent: string, { t }: Speech): string {
  const browser = ([[/Edg/, 'Edge'], [/coc_coc/, 'Cốc Cốc'], [/OPR\//, 'Opera'], [/Firefox|FxiOS/, 'Firefox'], [/Chrome|CriOS/, 'Chrome'], [/Safari/, 'Safari']] as const)
    .find(([word]) => word.test(agent))?.[1]
  const os = ([[/iPhone|iPad/, 'iOS'], [/Android/, 'Android'], [/Windows/, 'Windows'], [/Mac OS X/, 'macOS'], [/Linux/, 'Linux']] as const)
    .find(([word]) => word.test(agent))?.[1]
  return browser && os ? t('al_device', { browser, os }) : ''
}

/** These runs do not record their failure as an error, only in the words. */
function runTone(words: string): Tone | undefined {
  if (/^Gợi ý sản phẩm lỗi:/.test(words)) return 'error'
  const failed = /, \d+ (?:lỗi|chưa xác nhận)/.test(words)
  const [, done, total] = words.match(/(\d+)\/(\d+) (?:nơi nhận|khách)/) ?? []
  if (done === '0' && total !== '0' && (failed || words.includes('nơi nhận'))) return 'error'
  return failed || done !== total || words.includes('Dừng giữa chừng') ? 'warning' : undefined
}

/** "nội bộ=true, khách=KH01" as written for a customer group. */
function groupFacts(raw: string, { t }: Speech): string {
  const codes = raw.match(/khách=(.*)$/)?.[1]
  const facts = [
    ...(raw.includes('nội bộ=true') ? [t('al_group_internal')] : []),
    ...(codes ? [t('al_group_customer', { codes })] : []),
  ]
  return facts.length ? list(facts) : ''
}

const rules: Rule[] = [
  // Jobs
  [/^Job '(.+?)': (\d+) analyzed, \d+ passed, (\d+) issues, (\d+) errors$/s, ([, subject, analyzed, found, failed], { t }) => {
    if (analyzed === '0' && failed === '0') return { subject, text: t('al_run_nothing'), tone: 'quiet' }
    // Nothing worked: the error of the entry tells the rest.
    if (analyzed === '0') return { subject, tone: 'error' }
    const parts = [t('al_run_analyzed', { n: Number(analyzed!) })]
    // Issues of a quality check, labels of a classification: the log does not say which.
    if (found !== '0') parts.push(t('al_run_found', { n: Number(found!) }))
    if (failed !== '0') parts.push(t('al_run_failed', { n: Number(failed!) }))
    return { subject, text: list(parts), ...(failed !== '0' ? { tone: 'warning' as const } : {}) }
  }],
  [/^Job '(.+?)': started analysis \(max=(\d+), full=\w+\)$/s, ([, subject, max], { t }) =>
    ({ subject, text: max === '0' ? t('al_start_analysis') : t('al_start_analysis_max', { n: Number(max!) }) })],
  [/^Job '(.+?)': started ERP product cache sync$/s, ([, subject], { t }) => ({ subject, text: t('al_start_erp_products') })],
  [/^Job '(.+?)': started ERP customer cache sync$/s, ([, subject], { t }) => ({ subject, text: t('al_start_erp_customers') })],
  [/^Job '(.+?)': started chatbot toggle$/s, ([, subject], { t }) => ({ subject, text: t('al_start_toggle') })],
  [/^Job '(.+?)': completed, Đã đồng bộ (\d+) sản phẩm từ ERP \(cache AI: (\d+)\)$/s, ([, subject, n, cached], { t }) =>
    ({ subject, text: t('al_erp_products', { n: Number(n!), cached: Number(cached!) }) })],
  [/^Job '(.+?)': (?:completed, )?(.+)$/s, ([, subject, rest]) => {
    const tone = runTone(rest!)
    return { subject, text: sentence(rest!), ...(tone ? { tone } : {}) }
  }],
  [/^Tạo job '(.+)' \(loại: (\w*), lịch: (\w*)\)$/s, ([, subject, type, schedule], teller) => ({
    subject,
    text: teller.t('al_job_created', {
      type: JOB_TYPE[type!] ? teller.t(JOB_TYPE[type!]!) : named(teller, 'al_type_', type!),
      schedule: schedule === 'event' ? teller.t('al_on_event') : named(teller, 'schedule_', schedule!),
    }),
  })],
  // The form always sends every field, so the list does not say what changed.
  [/^Cập nhật job, trường đổi: /, (_, { t }) => ({ text: t('al_job_saved') })],
  [/^Cập nhật kết nối ERP: (.+)$/s, ([, fields], teller) => ({ text: changedFields(fields!, teller) })],
  [/^Chạy tác vụ gửi đối soát '(.+)' \((now|check|retry)\)$/s, ([, subject, mode], { t }) => ({ subject, text: t(`al_mode_${mode}`) })],
  [/^Requested stale reanalysis for (\d+) conversations$/, ([, n], { t }) => ({ text: t('al_reanalysed', { n: Number(n!) }) })],
  [/^Reanalysed conversation \S+ with job \S+$/, (_, { t }) => ({ text: t('al_reanalysed', { n: 1 }) })],
  [/^Lịch làm mới gợi ý sản phẩm: (\d+) (\d+) \* \* \*$/, ([, minute, hour], { t }) => ({ text: t('al_daily', { time: `${hour!.padStart(2, '0')}:${minute!.padStart(2, '0')}` }) })],
  [/^Lịch làm mới gợi ý sản phẩm: (.+)$/, ([, cron], { t }) => ({ text: t('al_cron', { cron }) })],

  // Only the name of what changed
  [/^(?:Deleted job|Cleared (?:results|all runs|ERP product cache|ERP customer cache) for job|Deleted channel|Sync failed|Sync skipped conversations|Updated personal Zalo account owners for channel): (.+)$/s,
    ([, subject]) => ({ subject })],
  [/^(?:Tạo|Đăng nhập|Thu hồi) kết nối MCP: (.+)$/s, ([, subject]) => ({ subject })],
  [/^(?:Kích hoạt đồng bộ thủ công kênh|Cập nhật chiến dịch|Xóa chiến dịch|Đã kết nối Facebook Page) '(.+)'(?: qua OAuth)?$/s, ([, subject]) => ({ subject })],
  // The title of the event says it all
  [/^(?:Updated personal Zalo sales assignment session|Permanently deleted SePay transaction record|created=true|Đối soát nhãn Pancake|Đọc lại nhãn từ Meta Inbox|Lưu nhãn mặc định cho các hội thoại chưa backfill|Cập nhật prompt tổng hợp sản phẩm CSKH)$/, () => ({})],
  [/^[\da-f]{8}-[\da-f]{4}-[\da-f]{4}-[\da-f]{4}-[\da-f]{12}$/, () => ({})],

  // Channels and messages
  [/^Sync '(.+)': (\d+) conversations, \d+ messages \((\d+) new\)/s, ([, subject, n, fresh], { t }) => fresh === '0'
    ? { subject, text: t('al_sync_nothing', { n: Number(n!) }), tone: 'quiet' }
    : { subject, text: t('al_sync_new', { n: Number(n!), fresh: Number(fresh!) }) }],
  [/^Zalo import: (\d+) conversations, (\d+) new, \d+ dedup$/, ([, n, fresh], { t }) =>
    ({ text: t('al_import', { n: Number(n!), fresh: Number(fresh!) }), ...(fresh === '0' ? { tone: 'quiet' as const } : {}) })],
  [/^(?:Tạo kênh|Khởi tạo cấp quyền lại kênh) '(.+)' \(loại: (\w+)\)$/s, ([, subject, type], { t }) => ({ subject, text: `${channelTypeLabel(type!, t)}.` })],
  [/^Channel '(.+)': (is_active|auto_reply) (?:true|false)→(true|false)$/s, ([, subject, field, now], { t }) => ({
    subject, text: t(`al_${field === 'is_active' ? 'channel' : 'bot'}_${now === 'true' ? 'on' : 'off'}`), ...(now === 'false' ? { tone: 'warning' as const } : {}),
  })],
  [/^Purged all conversations: (.+) \((\d+) conversations, (\d+) messages\)$/s, ([, subject, n, messages], { t }) =>
    ({ subject, text: t('al_purged', { n: Number(n!), messages: Number(messages!) }) })],
  [/^Đã làm mới token (Zalo OA|Facebook Page) \(OAuth callback\)$/, ([, kind], { t }) => ({ text: t(kind === 'Zalo OA' ? 'al_renewed_zalo' : 'al_renewed_facebook') })],
  [/^Không gửi được thông báo khiếu nại #(\S+) \(kênh .*\)$/, ([, ref], { t }) => ({ text: t('al_complaint_ref', { ref }) })],

  // Documents
  [/^Tự thử lại sau khoảng ([\dhms]+): (.+)$/s, ([, wait, subject], { t }) => ({ subject, text: t('al_retry_in', { wait: about(wait!, t) }) })],
  [/^Đã lập lại chỉ mục vector: (.+)$/s, ([, subject]) => ({ subject })],

  // CRM and sales
  [/^Chiến dịch '(.+)': trạng thái (\w*)→(\w+)$/s, ([, subject, from, to], teller) =>
    ({ subject, text: teller.t('al_changed', { from: named(teller, 'campaign_status_', from!), to: named(teller, 'campaign_status_', to!) }) })],
  [/^Chiến dịch '(.+)' tự chuyển sang tạm dừng: (.+)$/s, ([, subject, reason]) => ({ subject, text: `${sentence(reason!)}.` })],
  [/^(?:Gửi chiến dịch ngay|Gửi lại cho khách AI đã giữ): \d+ thành công, (\d+) lỗi(?:, (\d+) AI giữ lại)?$/, ([text, failed, held]) =>
    ({ text, ...(failed !== '0' || (held ?? '0') !== '0' ? { tone: 'warning' as const } : {}) })],
  [/^Đặt (\d+) chủ nhóm cho nhóm (.+)$/s, ([, n, subject], { t }) => ({ subject, text: t('al_group_owners', { n: Number(n!) }) })],
  [/^(?:Tạo nhóm GMF|Liên kết nhóm Zalo cá nhân|Lưu trữ nhóm|Khôi phục nhóm|Xoá vĩnh viễn nhóm|Cập nhật nhóm GMF) (?:'(.+)'|"(.+)") \(((?:zalo_group_id|nội bộ)=.*)\)(, đã giải tán nhóm Zalo)?$/s,
    ([, plain, quoted, facts, dissolved], teller) => ({
      subject: plain ?? quoted?.replaceAll('\\"', '"'),
      text: [groupFacts(facts!, teller), dissolved ? `${teller.t('al_group_dissolved')}.` : ''].filter(Boolean).join(' '),
    })],

  // ERP
  [/^Imported (?:customer )?exclusions: added=(\d+) removed=(\d+) skipped=(\d+)/, ([, added, removed, skipped], { t }) =>
    ({ text: t('al_list_imported', { added: Number(added!), removed: Number(removed!), skipped: Number(skipped!) }) })],
  [/^Updated (?:customer )?exclusions: count=(\d+)/, ([, n], { t }) => ({ text: t('al_list_count', { n: Number(n!) }) })],
  [/^ERP (public|private) bot: \w*→(\w*)$/, ([, bot, now], { t }) => ({ text: t(`al_erp_${bot}_${now === 'true' ? 'on' : 'off'}`), ...(now === 'true' ? {} : { tone: 'warning' as const }) })],

  // AI
  [/^AI (?:provider|model): (.*)→(.*)$/, ([, from, to], { t }) => ({ text: t('al_changed', { from: from || t('al_empty_value'), to: to || t('al_empty_value') }) })],
  [/^API key \(provider (.*)\) đã thay đổi$/, ([, provider], { t }) => ({ text: t('al_key_replaced', { provider }) })],
  [/^System prompt \(Messenger insights\): hash /, () => ({})],
  [/^Prompt (\S+): hash /, ([, subject]) => ({ subject })],
  [/^(?:\(rỗng\)|"(.*?)" \(task=[^)]*\)) → (?:\(rỗng\)|"(.*)" \(task=[^)]*\))$/s, ([, before, after]) => ({ subject: (after ?? before)?.replaceAll('\\"', '"') })],
  [/^Agents (on|off)$/, ([, state], { t }) => ({ text: t(`al_${state}`), ...(state === 'off' ? { tone: 'warning' as const } : {}) })],
  [/^(.+) tools=(\S*) prompt=\S*$/s, ([, subject, tools], { t }) => ({ subject, text: t('al_agent_tools', { n: tools ? tools.split(',').length : 0 }) })],
  [/^(.+) members=(\S*) persona=\S*$/s, ([, subject, members], { t }) => ({ subject, text: t('al_team_members', { n: members ? members.split(',').length : 0 }) })],
  [/^team=.*$/, () => ({})],
  [/^model=(.+)$/, ([, model], { t }) => ({ text: t('al_model', { model: model!.replace(/^\/|\/$/g, '') }) })],

  // People
  [/^Mời (.+) \((\S+@\S+)\) vào tenant với vai trò (\w+)$/s, ([, name, , role], { t }) => ({ subject: name, text: t('al_invited', { role: sentence(role!) }) })],
  [/^(?:Cập nhật quyền user|Admin đặt lại mật khẩu cho user|Gỡ user) ([\da-f-]{36})(?: khỏi tenant)?$/, ([, id], { t, person }) => ({ subject: person(id!) || t('al_a_user') })],
  [/^Đổi vai trò user ([\da-f-]{36}): (\w*)→(\w+)$/, ([, id, from, to], { t, person }) =>
    ({ subject: person(id!) || t('al_a_user'), text: t('al_changed', { from: sentence(from!), to: sentence(to!) }) })],
  [/^(?:Google |Facebook )?[Ll]ogin from (\S+)(?: \| (.*))?$/s, ([, ip, agent], teller) => {
    const by = device(agent ?? '', teller)
    return { text: by ? teller.t('al_from_device', { device: by, ip }) : teller.t('al_from_ip', { ip }) }
  }],
  [/^Đăng xuất từ IP (\S+)$/, ([, ip], { t }) => ({ text: t('al_from_ip', { ip }) })],
  [/^Đăng nhập thất bại \((user_not_found|wrong_password)\) từ IP (\S+)$/, ([, why, ip], { t }) => ({ text: t(why === 'wrong_password' ? 'al_wrong_password' : 'al_unknown_email', { ip }) })],
  [/^Tài khoản bị khóa tạm thời \(brute-force\) từ IP (\S+)$/, ([, ip], { t }) => ({ text: t('al_locked', { ip }) })],

  // Logs
  [/^Cleared (\d+) (?:activity|notification) logs \(from="(.*)", to="(.*)"\)$/, ([, n, from, to], { t }) => ({
    text: from || to
      ? t('al_cleared_range', { n: Number(n!), from: day(from!) || t('al_range_start'), to: day(to!) || t('al_range_end') })
      : t('al_cleared', { n: Number(n!) }),
  })],
]

/** 30s → 30 seconds, 1h5m0s → 65 minutes */
function about(duration: string, t: Translate): string {
  const part = (unit: string) => Number(duration.match(new RegExp(`(\\d+)${unit}`))?.[1] ?? 0)
  const minutes = part('h') * 60 + part('m')
  return minutes ? t('al_minutes', { n: minutes }) : t('al_seconds', { n: part('s') })
}

/** 2026-12-25 → 25/12/2026, the way the log writes its dates. */
const day = (iso: string) => iso.split('-').reverse().join('/')

/** Details that only make sense with the event they came with. */
/** What was done through the in-app chat is written down as the name of its tool. */
const chatTool = (tool: string, teller: Teller): Story => ({ text: chatToolLabel(tool, teller) })

const byAction: Record<string, (detail: string, teller: Teller) => Story | undefined> = {
  'knowledge.document_created': (detail, teller) => {
    const match = detail.match(/^(.+) \((\d+) đoạn, (\w+)\)$/s)
    return match ? { subject: match[1], text: teller.t('al_doc_chunks', { n: Number(match[2]!), audience: named(teller, 'kb_audience_', match[3]!) }) } : undefined
  },
  'knowledge.document_uploaded': (detail, teller) => {
    const match = detail.match(/^(.+) \((\w+), (\d+) bytes\)$/s)
    return match ? { subject: match[1], text: teller.t('al_doc_size', { size: fileSize(Number(match[3])), audience: named(teller, 'kb_audience_', match[2]!) }) } : undefined
  },
  'knowledge.drive.google_guard': (detail, { t }) => ({ text: t(detail === 'true' ? 'al_on' : 'al_off') }),
  'agent_tasks.answer': (detail, { t }) => ({ text: detail === 'approve' ? t('al_approved') : detail === 'reject' ? t('al_rejected') : detail }),
  'app_chat.done': chatTool,
  'app_chat.failed': chatTool,
  'app_chat.unknown': chatTool,
  'sales_mission.status': (detail, teller) => {
    const cut = detail.lastIndexOf(' → ')
    return cut < 0 ? undefined : { subject: detail.slice(0, cut), text: `${named(teller, 'sm_status_', detail.slice(cut + 3))}.` }
  },
  'agent_sessions.delete': json(({ count: n }, { t }) => ({ text: t('al_sessions_deleted', { n: n }) })),
  'agent_sessions.review': json(({ ids, findings }, { t }) => ({ text: t('al_sessions_reviewed', { n: (ids as string[]).length, found: findings }) })),
  // Zero stands for the default. With one of the two at zero the plain "saved" is all that is sure.
  'agent_sessions.retention': json(({ steps_days: steps, runs_days: runs }, { t }) =>
    steps && runs ? { text: t('al_retention', { steps, runs }) } : steps || runs ? undefined : { text: t('al_retention_default') }),
  'messenger_labels.policy_updated': json(({ enabled, rules }, { t }) =>
    ({ text: enabled ? `${t('al_on')} ${t('al_label_rules', { n: (rules as unknown[] | null)?.length ?? 0 })}` : t('al_off') })),
  'service_quality.policy_updated': json((policy, { t }) => ({
    text: t('al_reply_rule', {
      hours: policy.all_day ? t('al_all_day') : `${policy.work_start}–${policy.work_end}`, target: policy.target_minutes, overdue: policy.overdue_minutes,
    }),
  })),
  'job.debt_reminder_send': json(({ customer_code: code, status }, { t }) => {
    const known = status === 'sent' || status === 'unconfirmed' ? status : 'failed'
    return { text: t(`al_debt_${known}`, { code }), tone: known === 'sent' ? 'success' : known === 'failed' ? 'error' : 'warning' }
  }),
}

function json(tell: (value: Record<string, unknown>, teller: Teller) => Story | undefined) {
  return (detail: string, teller: Teller) => {
    try {
      return tell(JSON.parse(detail) as Record<string, unknown>, teller)
    } catch {
      return undefined
    }
  }
}

function isObject(detail: string): boolean {
  try {
    return detail.startsWith('{') && typeof JSON.parse(detail) === 'object'
  } catch {
    return false
  }
}

function fileSize(bytes: number): string {
  return bytes < 1024 * 1024 ? `${Math.max(1, Math.round(bytes / 1024))} KB` : `${(bytes / 1024 / 1024).toFixed(1)} MB`
}

const errors: [RegExp, (match: string[], speech: Speech) => string][] = [
  [/^(\d+)\/(\d+) conversations failed to sync;/, ([, n, total], { t }) => t('al_sync_partial', { n: Number(n!), total: Number(total!) })],
  [/^Zalo API quota reached .*; (\d+) conversation\(s\) wait for the next run/s, ([, n], { t }) => t('al_sync_quota', { n: Number(n!) })],
  [/^Skipped (\d+) conversation\(s\) after (\d+) failed attempts/, ([, n, tries], { t }) => t('al_sync_skipped', { n: Number(n!), tries })],
  [/^AI errors: (\d+)\/(\d+) conversations failed/, ([, n, total], { t }) => t('al_run_ai_failed', { n: Number(n!), total: Number(total!) })],
]

function errorWords(action: string, raw: string, speech: Speech): string {
  // These log a code that their own page already has words for.
  const codes: Record<string, string> = { 'knowledge.drive.sync_failed': 'kd_err_', 'knowledge.drive.note_failed': 'kd_err_', 'notification.complaint_error': 'cc_alert_error_' }
  // A note that was not written is not tried again by itself.
  if (action === 'knowledge.drive.note_failed' && speech.te(`kd_note_err_${raw}`)) return speech.t(`kd_note_err_${raw}`)
  if (codes[action]) return named(speech, codes[action], raw)
  for (const [pattern, tell] of errors) {
    const match = raw.match(pattern)
    if (match) return tell(match, speech)
  }
  return raw
}

function detailStory(log: ActivityLog, teller: Teller): Story {
  const detail = log.detail?.trim() ?? ''
  if (!detail) return {}
  const special = byAction[log.action]?.(detail, teller)
  if (special) return special
  for (const [pattern, tell] of rules) {
    const match = detail.match(pattern)
    if (match) return tell(match, teller)
  }
  // Settings saved as JSON: readable for a developer, in the details panel.
  if (isObject(detail)) return { text: teller.t('al_settings_saved') }
  return { text: detail }
}

export function tellStory(log: ActivityLog, { t, ...rest }: Teller): Story {
  const written = (value: unknown) => typeof value === 'number' ? value.toLocaleString(rest.locale) : value
  const teller: Teller = {
    ...rest,
    t: (key, params = {}) => t(key, Object.fromEntries(Object.entries(params).map(([name, value]) => [name, written(value)]))),
  }
  const story = detailStory(log, teller)
  if (!log.error_message) return story
  // A message Zalo has not confirmed comes with the reason, and may have arrived.
  return { ...story, error: errorWords(log.action, log.error_message, teller), tone: story.tone === 'warning' ? 'warning' : 'error' }
}
