import type { TranscriptAttachment } from '../../utils/evidence-transcript'

export interface ChatProfile {
  id: string
  channel_id: string
  subject_type: 'user' | 'group'
  subject_id: string
  customer_name: string
  customer_code: string
  customer_codes?: string[]
  profile: string
  card: string
  sessions_count: number
  last_session_id: string
  last_session_at: string | null
  channel_name?: string
  channel_kind?: ChannelKind | ''
}

/** Which bot a memory row comes from. */
export type ChannelKind = 'zalo_oa' | 'personal_zalo' | 'internbot'

/** A channel that keeps chat memory, for the channel filter. */
export interface ChatMemoryChannel {
  id: string
  name: string
  kind: ChannelKind
}

export interface ManagedReminderChannel {
  id: string
  name: string
  channel_type: 'zalo_oa' | 'personal_zalo_import'
}

export const inheritedReminderChannelLabel = 'Theo kênh giao việc'

export function managedReminderChannelLabel(channel: ManagedReminderChannel) {
  return `${channel.name} · ${channel.channel_type === 'zalo_oa' ? 'Zalo OA' : 'Zalo cá nhân'}`
}

export function channelKindColor(kind?: string) {
  if (kind === 'internbot') return 'deep-purple'
  if (kind === 'personal_zalo') return 'teal'
  if (kind === 'zalo_oa') return 'primary'
  return 'grey'
}

export interface ChatSession {
  id: string
  conversation_id?: string
  channel_id: string
  subject_type: 'user' | 'group'
  subject_id: string
  customer_name: string
  customer_code: string
  customer_codes?: string[]
  agent_type: string
  started_at: string
  last_activity_at: string
  inbound_count: number
  outbound_count: number
  status: string
  summary: string
  outcome: string
  sentiment: string
  intents: string
  products: string
  issues: string
  summary_error?: string
  alerted_at: string | null
  source?: string
  channel_name?: string
  channel_kind?: ChannelKind | ''
}

export interface SessionIssue {
  type: string
  severity: string
  detail: string
  evidence?: string
}

export function customerCodes(row: { customer_code?: string; customer_codes?: string[] }): string[] {
  const codes = Array.isArray(row.customer_codes) ? row.customer_codes : []
  const values = codes.length ? codes : [row.customer_code || '']
  return [...new Set(values.map(code => code.trim()).filter(Boolean))]
}

export interface TranscriptLine {
  id: string
  speaker: 'customer' | 'bot' | 'staff'
  sender_name: string
  content: string
  content_type: string
  attachments?: TranscriptAttachment[]
  sent_at: string
}

export const profileFieldKeys = [
  'address_form', 'communication_style', 'active_hours', 'interests',
  'price_behavior', 'service_notes', 'risk_flags',
]

const issueTypes = ['complaint', 'delivery', 'product_defect', 'price', 'payment', 'bot_failure', 'staff_request']

export function parseList(raw: string | null | undefined): string[] {
  try {
    const v = JSON.parse(raw || '[]')
    return Array.isArray(v) ? v.filter(x => typeof x === 'string' && x.trim()) : []
  } catch {
    return []
  }
}

export function parseIssues(raw: string | null | undefined): SessionIssue[] {
  try {
    const v = JSON.parse(raw || '[]')
    return Array.isArray(v) ? v.filter(x => x && typeof x.detail === 'string') : []
  } catch {
    return []
  }
}

export function highestSeverity(issues: SessionIssue[]): string {
  if (issues.some(i => i.severity === 'high')) return 'high'
  if (issues.some(i => i.severity === 'medium')) return 'medium'
  return issues.length ? 'low' : ''
}

export function issueTypeLabelKey(type: string): string {
  return issueTypes.includes(type) ? `cm_issue_type_${type}` : 'cm_issue_type_other'
}

export function severityColor(s: string): string {
  return s === 'high' ? 'error' : s === 'medium' ? 'warning' : 'grey'
}

export function sentimentColor(s: string): string {
  return s === 'negative' ? 'error' : s === 'positive' ? 'success' : 'grey'
}

export interface CaseImage {
  image_id?: string
  url?: string
  description?: string
  at?: string
}

export interface CustomerCase {
  id: string
  case_kind?: 'complaint' | 'internal_work'
  receipt_code?: string
  work_ref?: string
  work_source?: 'internbot' | 'personal_zalo' | 'zalo_oa'
  channel_id: string
  subject_type: 'user' | 'group'
  subject_id: string
  zalo_user_id: string
  zalo_group_id: string
  reporter_name: string
  customer_name: string
  customer_code: string
  type: string
  stream: string
  severity: string
  title: string
  detail: string
  evidence: string
  images: string
  status: string
  source: string
  opened_session_id: string
  assignee_id: string
  assignee_whitelist_id?: string
  assignee_name: string
  assignee_zalo_id?: string
  assignee_avatar?: string
  customer_update: string
  resolution: string
  followup_count: number
  last_followup_at: string | null
  complaint_due_at?: string | null
  due_at?: string | null
  /** Internal work: who set the due time, and why AI proposed it. */
  due_source?: '' | 'stated' | 'ai' | 'staff'
  due_level?: string
  due_reason?: string
  resolved_at: string | null
  created_at: string
  updated_at: string
  channel_name?: string
  source_group_name?: string
  conversation_id?: string
  stream_name?: string
}

export interface InternalWorkAssigneeOption {
  whitelist_id: string
  user_id: string
  zalo_user_id: string
  name: string
  avatar?: string
  channel_id: string
  channel_name?: string
  user_name?: string
  user_email?: string
}

export interface CaseChannel {
  id: string
  name: string
  channel_type: string
}

export interface CaseAlert {
  group_name?: string
  group_id?: string
  zalo_group_id?: string
  status: string
  error?: string
  kind: string
  created_at: string
}

export interface CaseEvent {
  id: string
  kind: string
  actor: string
  actor_name: string
  session_id: string
  text: string
  images: string
  created_at: string
}

export const caseTypes = ['complaint', 'delivery', 'product_defect', 'price', 'payment', 'staff_request', 'other']
export const caseStatuses = ['open', 'in_progress', 'resolved', 'cancelled']

// Customer images come from Zalo's CDN. Anything else is not shown, so
// opening a case never makes the browser load an arbitrary address.
const zaloImageHosts = ['zdn.vn', 'zadn.vn', 'zalo.me', 'zaloapp.com', 'zalo.vn']

export function isZaloImageURL(raw: string): boolean {
  try {
    const u = new URL(raw)
    if (u.protocol !== 'https:' || u.username || u.password || (u.port && u.port !== '443')) return false
    const host = u.hostname.toLowerCase()
    return zaloImageHosts.some(s => host === s || host.endsWith('.' + s))
  } catch {
    return false
  }
}

export function parseCaseImages(raw: string | null | undefined): CaseImage[] {
  try {
    const v = JSON.parse(raw || '[]')
    if (!Array.isArray(v)) return []
    return v.flatMap((x): CaseImage[] => {
      if (!x || typeof x !== 'object') return []
      const imageId = typeof x.image_id === 'string' && /^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i.test(x.image_id)
        ? x.image_id
        : undefined
      const url = typeof x.url === 'string' && isZaloImageURL(x.url) ? x.url : undefined
      if (!imageId && !url) return []
      return [{
        ...(imageId ? { image_id: imageId } : {}),
        ...(url ? { url } : {}),
        ...(typeof x.description === 'string' && x.description ? { description: x.description } : {}),
        ...(typeof x.at === 'string' && x.at ? { at: x.at } : {}),
      }]
    })
  } catch {
    return []
  }
}

// A later case event can attach an archived copy of an image that already
// appears on the case as a legacy Zalo URL. Keep one card and prefer the
// archived id, because it remains available after the Zalo URL expires.
export function mergeCaseImages(...groups: CaseImage[][]): CaseImage[] {
  const out: CaseImage[] = []
  const ids = new Set<string>()
  const urlIndexes = new Map<string, number>()
  for (const image of groups.flat()) {
    if (image.image_id) {
      if (ids.has(image.image_id)) continue
      ids.add(image.image_id)
      const legacyIndex = image.url ? urlIndexes.get(image.url) : undefined
      if (legacyIndex !== undefined && !out[legacyIndex]?.image_id) {
        out[legacyIndex] = image
      } else {
        out.push(image)
        if (image.url && legacyIndex === undefined) urlIndexes.set(image.url, out.length - 1)
      }
      continue
    }
    if (!image.url || urlIndexes.has(image.url)) continue
    urlIndexes.set(image.url, out.length)
    out.push(image)
  }
  return out
}

export function caseStatusColor(s: string): string {
  return s === 'open' ? 'error' : s === 'in_progress' ? 'warning' : s === 'resolved' ? 'success' : 'grey'
}

export function workSourceColor(source?: string): string {
  if (source === 'internbot') return 'deep-purple'
  if (source === 'personal_zalo') return 'teal'
  if (source === 'zalo_oa') return 'primary'
  return 'grey'
}

const knownWorkSources = new Set(['internbot', 'personal_zalo', 'zalo_oa'])

export function workSourceText(source: string | undefined, t: (key: string) => string): string {
  if (source && knownWorkSources.has(source)) return t(`iw_source_${source}`)
  if (!source) return t('iw_source_unknown')
  const key = `iw_source_${source}`
  const translated = t(key)
  return translated === key ? source : translated
}

export function workSourceIcon(source?: string): string {
  if (source === 'internbot') return 'mdi-robot-outline'
  if (source === 'personal_zalo') return 'mdi-account-circle-outline'
  if (source === 'zalo_oa') return 'mdi-message-badge-outline'
  return 'mdi-source-branch'
}

export function normalizeComparableText(value?: string | null): string {
  return (value || '').replace(/\s+/g, ' ').replace(/(?:\.\.\.|…)+$/g, '').trim().toLowerCase()
}

export function isLineRedundantInRefs(line: string, references: Array<string | null | undefined>): boolean {
  const normLine = normalizeComparableText(line)
  if (!normLine) return true
  for (const ref of references) {
    const normRef = normalizeComparableText(ref)
    if (!normRef) continue
    if (normLine === normRef) return true
    if (normLine.length >= 12 && (normRef.includes(normLine) || normLine.includes(normRef))) return true
  }
  return false
}

export function formatTimeOnly(v?: string | null): string {
  if (!v) return '—'
  return new Date(v).toLocaleTimeString('vi-VN', { hour: '2-digit', minute: '2-digit' })
}

export function formatDateOnly(v?: string | null, includeYear = true): string {
  if (!v) return '—'
  return new Date(v).toLocaleDateString('vi-VN', includeYear
    ? { day: '2-digit', month: '2-digit', year: 'numeric' }
    : { day: '2-digit', month: '2-digit' })
}

export function caseEventIcon(kind: string): string {
  switch (kind) {
    case 'opened': return 'mdi-alert-circle-outline'
    case 'followup': return 'mdi-message-reply-text-outline'
    case 'reopened': return 'mdi-restore-alert'
    case 'linked': return 'mdi-link-variant'
    case 'status': return 'mdi-swap-horizontal'
    case 'update': return 'mdi-message-arrow-right-outline'
    case 'assign': return 'mdi-account-arrow-right-outline'
    case 'note': return 'mdi-note-text-outline'
    case 'deadline': return 'mdi-calendar-clock'
    default: return 'mdi-pencil-outline'
  }
}

/** The value of a datetime-local input, in the browser's time zone. */
export function dateTimeInputValue(value?: string | null): string {
  if (!value) return ''
  const date = new Date(value)
  if (!Number.isFinite(date.getTime())) return ''
  return new Date(date.getTime() - date.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)
}

// waitingHours is how long a case has waited since it was opened, in hours.
export function waitingHours(createdAt: string, now = Date.now()): number {
  return Math.max(0, (now - new Date(createdAt).getTime()) / 3_600_000)
}

export function isCaseOverdue(
  item: Pick<CustomerCase, 'status'> & Partial<Pick<CustomerCase, 'created_at' | 'due_at' | 'complaint_due_at'>>,
  internalWork: boolean,
  now = Date.now(),
): boolean {
  if (item.status !== 'open' && item.status !== 'in_progress') return false
  const dueAt = internalWork ? item.due_at : item.complaint_due_at
  if (dueAt) return Date.parse(dueAt) < now
  return !internalWork && !!item.created_at && waitingHours(item.created_at, now) >= 24
}

// elapsedMinutes uses exact timestamps, so a completed item reports its actual
// processing duration instead of counting calendar dates.
export function elapsedMinutes(createdAt: string, endedAt?: string | null, now = Date.now()): number {
  const start = new Date(createdAt).getTime()
  const end = endedAt ? new Date(endedAt).getTime() : now
  if (!Number.isFinite(start) || !Number.isFinite(end)) return 0
  return Math.max(0, Math.floor((end - start) / 60_000))
}

/** Format elapsed or resolution duration in full or compact table-badge form. */
export function formatCaseDuration(
  createdAt: string,
  t: (key: string, params?: Record<string, unknown>) => string,
  options?: { endedAt?: string | null; compact?: boolean; now?: number },
): string {
  const minutes = elapsedMinutes(createdAt, options?.endedAt, options?.now)
  if (minutes < 60) return t('cc_minutes', { n: Math.max(1, minutes) })
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return t('cc_hours', { n: hours })
  const days = Math.floor(hours / 24)
  const remainingHours = hours % 24
  if (!remainingHours) return t('cc_days', { n: days })
  return t(options?.compact ? 'iw_days_hours_compact' : 'iw_days_hours', { d: days, h: remainingHours })
}

export interface CaseStream {
  key: string
  name: string
  channel_id?: string
}

// streamName shows a case's stream; a stream removed from the settings
// shows its key.
export function streamName(streams: CaseStream[], key?: string | null) {
  if (!key) return ''
  return streams.find(s => s.key === key)?.name || key
}

export interface SystemUserOption {
  value: string
  title: string
  name: string
  email: string
  role: string
  avatar: string
}

/** Normalize Vietnamese diacritics and case so dropdown search matches with or without tone marks. */
export function foldSearchText(value?: string | null): string {
  return (value || '')
    .normalize('NFD')
    .replace(/[\u0300-\u036f]/g, '')
    .replace(/[đĐ]/g, 'd')
    .toLowerCase()
    .trim()
}

export function matchesFoldedSearch(query: string, fields: Array<string | null | undefined>): boolean {
  const q = foldSearchText(query)
  if (!q) return true
  return fields.some(field => foldSearchText(field).includes(q))
}

/** Build concise display titles while keeping full email/role searchable in dropdown menus. */
export function buildSystemUserOptions(
  users: Array<{ user_id: string; name?: string; email: string; role?: string; avatar?: string }>,
): SystemUserOption[] {
  const counts = new Map<string, number>()
  for (const u of users) {
    const label = (u.name || '').trim() || u.email
    counts.set(label, (counts.get(label) || 0) + 1)
  }
  return users.map(u => {
    const displayName = (u.name || '').trim()
    const base = displayName || u.email
    const title = (counts.get(base) || 0) > 1 && displayName && u.email
      ? `${displayName} (${u.email})`
      : base
    return {
      value: u.user_id,
      title,
      name: displayName || u.email,
      email: u.email || '',
      role: u.role || '',
      avatar: u.avatar || '',
    }
  })
}
