// Pure helpers that turn agent-session data into words, colors and groups.
// Labels come from i18n when a key exists and fall back to readable text,
// so a new tool, status or error code shows up without a code change.
import type { AgentSession, SessionEvent, SessionPerson, SessionPlanItem, SessionWork } from './types'

export interface Translator {
  t: (key: string, params?: Record<string, unknown>) => string
  te: (key: string) => boolean
}

export interface Meta {
  label: string
  color: string
  icon: string
}

// Statuses of a run that is still moving (it may change while you look).
export const ACTIVE_STATUSES = new Set(['queued', 'running', 'waiting'])

export function isActive(session: Pick<AgentSession, 'status'>): boolean {
  return ACTIVE_STATUSES.has(session.status)
}

// The AI reviews recorded agent turns that have ended (agentreview.Reviewable);
// a browser task has steps of its own kind.
export function reviewable(session: Pick<AgentSession, 'id' | 'status'>): boolean {
  return session.id.startsWith('run:') && !isActive(session)
}

// "lookup_order" -> "Lookup order"
export function humanize(code: string): string {
  const text = String(code || '').replace(/[_-]+/g, ' ').trim()
  return text ? text.charAt(0).toUpperCase() + text.slice(1) : ''
}

function label(tr: Translator, key: string, fallback: string, params?: Record<string, unknown>): string {
  return tr.te(key) ? tr.t(key, params) : fallback
}

const STATUS_STYLE: Record<string, { color: string, icon: string }> = {
  queued: { color: 'grey', icon: 'mdi-timer-sand' },
  running: { color: 'info', icon: 'mdi-progress-clock' },
  in_progress: { color: 'info', icon: 'mdi-progress-clock' },
  waiting: { color: 'warning', icon: 'mdi-hand-back-right-outline' },
  needs_review: { color: 'warning', icon: 'mdi-alert-outline' },
  succeeded: { color: 'success', icon: 'mdi-check-circle-outline' },
  reviewed: { color: 'success', icon: 'mdi-check-all' },
  failed: { color: 'error', icon: 'mdi-close-circle-outline' },
  interrupted: { color: 'grey', icon: 'mdi-power-plug-off-outline' },
  superseded: { color: 'grey', icon: 'mdi-swap-horizontal' },
}

export function statusMeta(status: string, tr: Translator): Meta {
  const style = STATUS_STYLE[status] || { color: 'grey', icon: 'mdi-circle-outline' }
  return { ...style, label: label(tr, `as_status_${status}`, humanize(status)) }
}

const SOURCE_ICON: Record<string, string> = {
  chat: 'mdi-chat-outline',
  console: 'mdi-console',
  browser: 'mdi-web',
  task: 'mdi-clipboard-arrow-right-outline',
}

export function sourceMeta(source: string, tr: Translator): Meta {
  return { label: label(tr, `as_source_${source}`, humanize(source)), color: 'secondary', icon: SOURCE_ICON[source] || 'mdi-robot-outline' }
}

// What its agent tile shows: a light while it works, a ring while it waits for
// a person (the statuses of components/agent-tasks).
export function tileStatus(status: string): string {
  if (status === 'running') return 'running'
  return status === 'waiting' || status === 'needs_review' ? 'waiting_human' : ''
}

export function runtimeLabel(runtime?: string): string {
  if (!runtime) return ''
  return runtime === 'native' ? 'Native' : runtime === 'langflow' ? 'Langflow' : humanize(runtime)
}

// A tool's name for people: browser tools, then the agent tool catalog
// (ag_tool_*), then the raw name made readable.
export function toolLabel(name: string | undefined, tr: Translator): string {
  if (!name) return ''
  if (tr.te(`as_tool_${name}`)) return tr.t(`as_tool_${name}`)
  if (tr.te(`ag_tool_${name}`)) return tr.t(`ag_tool_${name}`)
  return humanize(name)
}

export function errorLabel(code: string | undefined, tr: Translator): string {
  if (!code) return ''
  return label(tr, `as_err_${code}`, code)
}

export function personKind(person: SessionPerson | undefined, tr: Translator): string {
  if (!person?.kind) return ''
  return label(tr, `as_person_${person.kind}`, humanize(person.kind))
}

export function personName(person: SessionPerson | undefined): string {
  return person?.name || person?.id || ''
}

export function agentName({ agent }: AgentSession): string {
  return agent.name || agent.key || agent.id || '—'
}

export function workMeta(work: SessionWork, tr: Translator): Meta {
  const complaint = work.kind === 'complaint'
  return {
    label: label(tr, `as_work_${work.kind}`, humanize(work.kind)),
    color: complaint ? 'deep-orange' : 'indigo',
    icon: complaint ? 'mdi-alert-decagram-outline' : 'mdi-clipboard-text-outline',
  }
}

// Where a related complaint or internal work opens in the CRM.
export function workLink(tenantId: string, work: SessionWork): string {
  const tab = work.kind === 'internal_work' ? 'internal-work' : 'cases'
  return `/${tenantId}/chat-memory?tab=${tab}&case=${encodeURIComponent(work.id)}`
}

export function hostname(url?: string): string {
  if (!url) return ''
  try { return new URL(url).hostname } catch { return url }
}

function parseMaybeJSON(value: unknown): unknown {
  if (typeof value !== 'string') return value
  const text = value.trim()
  if (!text || !'{["'.includes(text[0])) return value
  try { return JSON.parse(text) } catch { return value }
}

export function pretty(value: unknown): string {
  const parsed = parseMaybeJSON(value)
  if (parsed === undefined || parsed === null) return ''
  if (typeof parsed === 'string') return parsed
  try { return JSON.stringify(parsed, null, 2) } catch { return String(parsed) }
}

function scalar(value: unknown, max: number): string {
  if (typeof value === 'string') return JSON.stringify(clip(value, max))
  if (value === null || typeof value !== 'object') return String(value)
  if (Array.isArray(value)) return `[${value.length}]`
  return '{…}'
}

// Arguments as one short line, the way a terminal agent prints a call:
// `order_code: "DH1", limit: 5`.
export function argsPreview(input: unknown, max = 140): string {
  const value = parseMaybeJSON(input)
  if (value === undefined || value === null || value === '') return ''
  let text: string
  if (typeof value === 'object' && !Array.isArray(value)) {
    text = Object.entries(value as Record<string, unknown>)
      .filter(([, v]) => v !== undefined && v !== null && v !== '')
      .map(([k, v]) => `${k}: ${scalar(v, 60)}`)
      .join(', ')
  } else {
    text = scalar(value, max)
  }
  return clip(text, max)
}

export function clip(text: string, max: number): string {
  const chars = Array.from(text || '')
  return chars.length > max ? `${chars.slice(0, max - 1).join('')}…` : text || ''
}

// The start of a result, for the folded "⎿" line under a call: the fields of
// an object as the arguments of the call are written, the first lines of a text.
export function previewText(value: unknown, lines = 2, max = 220): string {
  const parsed = parseMaybeJSON(value)
  if (parsed !== null && typeof parsed === 'object') return argsPreview(parsed, max)
  const text = typeof value === 'string' ? value : pretty(value)
  const rows = text.split('\n').map(row => row.trim()).filter(Boolean)
  const head = rows.slice(0, lines).join(' ')
  return clip(head, max)
}

export function isLong(value: unknown, lines = 2, max = 220): boolean {
  const text = typeof value === 'string' ? value : pretty(value)
  return text.split('\n').filter(row => row.trim()).length > lines || Array.from(text).length > max
}

export function formatDuration(ms?: number): string {
  if (!ms || ms < 0) return ''
  if (ms < 1000) return `${Math.round(ms)}ms`
  const seconds = ms / 1000
  if (seconds < 60) return `${seconds < 10 ? seconds.toFixed(1) : Math.round(seconds)}s`
  const minutes = Math.floor(seconds / 60)
  const rest = Math.round(seconds % 60)
  if (minutes < 60) return rest ? `${minutes}m ${rest}s` : `${minutes}m`
  const hours = Math.floor(minutes / 60)
  return `${hours}h ${minutes % 60}m`
}

export function sessionDuration(session: AgentSession, now = Date.now()): string {
  const start = Date.parse(session.started_at)
  const end = session.ended_at ? Date.parse(session.ended_at) : isActive(session) ? now : Date.parse(session.updated_at)
  if (Number.isNaN(start) || Number.isNaN(end) || end < start) return ''
  return formatDuration(end - start)
}

export function relativeTime(iso: string | undefined, locale: string, now = Date.now()): string {
  if (!iso) return ''
  const at = Date.parse(iso)
  if (Number.isNaN(at)) return ''
  const seconds = Math.round((at - now) / 1000)
  const abs = Math.abs(seconds)
  const format = new Intl.RelativeTimeFormat(locale, { numeric: 'auto', style: 'short' })
  if (abs < 45) return format.format(0, 'second')
  if (abs < 3600) return format.format(Math.round(seconds / 60), 'minute')
  if (abs < 86400) return format.format(Math.round(seconds / 3600), 'hour')
  if (abs < 86400 * 7) return format.format(Math.round(seconds / 86400), 'day')
  return formatTime(iso, locale)
}

export type SessionDay = 'today' | 'yesterday' | 'week' | 'older'

const DAY_MS = 24 * 60 * 60 * 1000

// The heading a run stands under on the list, by the reader's own calendar.
export function dayOfSession(iso: string, now = Date.now()): SessionDay {
  const at = Date.parse(iso)
  if (Number.isNaN(at)) return 'older'
  const days = Math.round((new Date(now).setHours(0, 0, 0, 0) - new Date(at).setHours(0, 0, 0, 0)) / DAY_MS)
  if (days <= 0) return 'today'
  return days === 1 ? 'yesterday' : days < 7 ? 'week' : 'older'
}

export function formatTime(iso: string | undefined, locale: string): string {
  if (!iso) return ''
  const at = new Date(iso)
  return Number.isNaN(at.getTime()) ? iso : new Intl.DateTimeFormat(locale, { dateStyle: 'short', timeStyle: 'short' }).format(at)
}

export function clockTime(iso: string | undefined, locale: string): string {
  if (!iso) return ''
  const at = new Date(iso)
  return Number.isNaN(at.getTime()) ? '' : new Intl.DateTimeFormat(locale, { hour: '2-digit', minute: '2-digit', second: '2-digit' }).format(at)
}

export function formatNumber(n: number | undefined, locale: string): string {
  return typeof n === 'number' ? new Intl.NumberFormat(locale).format(n) : ''
}

export function formatCost(usd: number | undefined): string {
  if (typeof usd !== 'number') return ''
  return usd < 0.01 ? `$${usd.toFixed(4)}` : `$${usd.toFixed(2)}`
}

export function totalTokens(session: AgentSession): number {
  const usage = session.usage
  if (!usage) return 0
  return usage.total_tokens || (usage.input_tokens || 0) + (usage.output_tokens || 0)
}

// Plan steps that still count (a replanned step stays only to name old calls).
export function livePlan(plan: SessionPlanItem[] | undefined): SessionPlanItem[] {
  return (plan || []).filter(item => item.status !== 'superseded')
}

export function planProgress(plan: SessionPlanItem[] | undefined): { done: number, total: number } {
  const items = livePlan(plan)
  return { done: items.filter(item => ['succeeded', 'reviewed'].includes(item.status)).length, total: items.length }
}

// "r2p3" -> 3
export function stepNumber(key: string): number {
  const match = /p(\d+)$/.exec(key)
  return match ? Number(match[1]) : 0
}

export interface StepBlock {
  type: 'step'
  key: string
  item?: SessionPlanItem
  number: number
  events: SessionEvent[]
}

export interface EventBlock {
  type: 'event'
  key: string
  event: SessionEvent
}

export type TimelineBlock = StepBlock | EventBlock

// Folds events that served one plan step under that step, keeping order.
// A step seen again later (after an approval, a retry) opens a new block.
export function groupTimeline(events: SessionEvent[], plan: SessionPlanItem[] | undefined): TimelineBlock[] {
  const items = new Map((plan || []).map(item => [item.key, item]))
  const blocks: TimelineBlock[] = []
  for (const event of events) {
    const last = blocks[blocks.length - 1]
    if (!event.step) {
      blocks.push({ type: 'event', key: `e${event.id}`, event })
    } else if (last?.type === 'step' && last.key.startsWith(`${event.step}#`)) {
      last.events.push(event)
    } else {
      blocks.push({ type: 'step', key: `${event.step}#${event.id}`, item: items.get(event.step), number: stepNumber(event.step), events: [event] })
    }
  }
  return blocks
}

// Many tool calls in a row, with the thinking between them: one line to open.
export interface WorkBlock {
  type: 'work'
  key: string
  events: SessionEvent[]
}

export type RowBlock = EventBlock | WorkBlock
export type ViewBlock = RowBlock | (StepBlock & { blocks: RowBlock[] })

// Fewer calls than this read faster than a line that hides them.
const FOLD_FROM = 3

function foldWork(events: SessionEvent[]): RowBlock[] {
  const rows: RowBlock[] = []
  let work: SessionEvent[] = []
  const row = (event: SessionEvent): EventBlock => ({ type: 'event', key: `e${event.id}`, event })
  const close = () => {
    const folds = work.filter(event => event.kind === 'tool').length >= FOLD_FROM
    rows.push(...(folds ? [{ type: 'work' as const, key: `w${work[0].id}`, events: work }] : work.map(row)))
    work = []
  }
  for (const event of events) {
    if (event.kind === 'tool' || event.kind === 'thinking') {
      work = [...work, event]
    } else {
      close()
      rows.push(row(event))
    }
  }
  close()
  return rows
}

// groupTimeline as the page draws it: the calls between two things a person
// must see (a request, an approval, an answer) fold into one line.
export function sessionView(events: SessionEvent[], plan: SessionPlanItem[] | undefined): ViewBlock[] {
  const view: ViewBlock[] = []
  let loose: SessionEvent[] = []
  for (const block of groupTimeline(events, plan)) {
    if (block.type === 'event') {
      loose = [...loose, block.event]
      continue
    }
    view.push(...foldWork(loose), { ...block, blocks: foldWork(block.events) })
    loose = []
  }
  return [...view, ...foldWork(loose)]
}

export interface WorkSummary {
  tools: number
  errors: number
  duration: string
  names: string
}

// The line that stands for a WorkBlock: "Lookup order, Lookup stock ×2".
export function workSummary(events: SessionEvent[], tr: Translator): WorkSummary {
  const tools = events.filter(event => event.kind === 'tool')
  const counts = new Map<string, number>()
  for (const event of tools) {
    const name = toolLabel(event.tool, tr)
    counts.set(name, (counts.get(name) || 0) + 1)
  }
  return {
    tools: tools.length,
    errors: tools.filter(event => event.status === 'error').length,
    duration: formatDuration(tools.reduce((sum, event) => sum + (event.duration_ms || 0), 0)),
    names: [...counts].map(([name, n]) => (n > 1 ? `${name} ×${n}` : name)).join(', '),
  }
}

// The transcript to draw: the stored events, plus the run's request and
// answer when older events were trimmed away.
export function transcript(session: AgentSession, events: SessionEvent[]): SessionEvent[] {
  const rows = [...events]
  if (session.brief && !rows.some(e => e.kind === 'request')) {
    rows.unshift({ id: 'brief', at: session.started_at, kind: 'request', text: session.brief })
  }
  if (session.answer && !rows.some(e => e.kind === 'answer')) {
    rows.push({ id: 'answer', at: session.ended_at || session.updated_at, kind: 'answer', text: session.answer })
  }
  return rows
}

// Words for a non-tool event: its title line.
export function eventTitle(event: SessionEvent, tr: Translator): string {
  switch (event.kind) {
    case 'request': return tr.t('as_ev_request')
    case 'thinking': return tr.t('as_ev_thinking')
    case 'answer': return tr.t('as_ev_answer')
    case 'error': return label(tr, `as_err_${event.name}`, tr.t('as_ev_error'))
    case 'plan': return tr.t('as_ev_plan', { n: Array.isArray(event.input) ? event.input.length : 0 })
    case 'check': return tr.t(event.status === 'error' ? 'as_ev_check_error' : 'as_ev_check_ok')
    case 'approval': return label(tr, `as_ev_approval_${event.status}`, tr.t('as_ev_approval_waiting'))
    case 'status': return label(tr, `as_ev_${event.name}`, humanize(event.name || ''))
    default: return label(tr, `as_ev_${event.kind}`, humanize(event.kind))
  }
}

// Color of the ⏺ dot in front of a row.
export function eventColor(event: SessionEvent): string {
  if (event.kind === 'error') return 'error'
  if (event.kind === 'approval') return event.status === 'ok' || event.status === 'approved' || event.status === 'completed' ? 'success' : event.status === 'blocked' || event.status === 'rejected' || event.status === 'error' ? 'error' : 'warning'
  if (event.kind === 'status') return event.name === 'failed' ? 'error' : event.name === 'succeeded' || event.name === 'reviewed' ? 'success' : event.name === 'needs_review' ? 'warning' : 'grey'
  switch (event.status) {
    case 'ok': return 'success'
    case 'error': return 'error'
    case 'blocked': return 'warning'
    case 'running': return 'info'
    default: return event.kind === 'answer' ? 'on-surface' : 'grey'
  }
}
