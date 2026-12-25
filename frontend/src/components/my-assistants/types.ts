// Personal AI assistants: agents a staff member makes for themselves, which
// work on tasks they give (backend agents/personal.go, /my-assistants).
import type { TaskStatus } from '../agent-tasks/types'

export interface Assistant {
  id: string
  name: string
  description: string
  system_prompt: string
  tools: string[]
  knowledge_tags: string[]
  provider: string
  model: string
  // Cost cap of each task given to it; 0 = the company's default.
  budget_usd: number
  // The person's other assistants it may give work to.
  delegates: string[]
  is_active: boolean
}

// Something an assistant is on now, a sub-task too.
export interface AssistantWork {
  assistant_id: string
  task_id: string
  root_id: string
  title: string
  status: TaskStatus
}

export interface AssistantTool {
  name: string
  group: string
  writes: boolean
  // Workspace permissions the person lacks to have the tool used for them.
  needs: string[]
  // The one permission it takes to change data, not only to see it.
  edit?: string
}

export interface AssistantOptions {
  tools: AssistantTool[]
  // The AI providers the company has a key for.
  providers: { provider: string, default_model: string }[]
  // The company's AI Agents switch: off, no work starts.
  enabled: boolean
  // schedules: how many a person may keep; 0 while the company has them off.
  limits: { agents: number, open_tasks: number, budget_usd: number, max_budget_usd: number, schedules: number }
}

// When a schedule runs, by the company's clock. weekdays: 1 = Monday ... 0 = Sunday;
// month_day: 1..28, 0 = the last day of the month.
export interface ScheduleRule {
  repeat: 'once' | 'daily' | 'weekly' | 'monthly'
  date?: string
  weekdays?: number[]
  month_day: number
  time: string
}

// Work an assistant is given by itself at set times.
export interface AssistantSchedule {
  id: string
  assistant_id: string
  title: string
  goal: string
  expected: string
  budget_usd: number
  when: ScheduleRule
  // The person's chat the bot reports in; none: they look here.
  chat_id: string
  on: boolean
  // It was for a single time, which is behind it.
  over?: boolean
  // Goes back with a change: one made on an older copy is refused.
  updated_at?: string
  next_run_at?: string | null
  last_run_at?: string | null
  last_task_id?: string
  last_status?: TaskStatus
  // Why the last time did not run, or what a due one waits for.
  note?: string
}

// A Zalo chat of the person with a bot.
export interface ReportChat {
  id: string
  channel: string
  kind: string
  // The bot writes there first (an Internbot does not).
  can_write: boolean
}

export const WEEK = [1, 2, 3, 4, 5, 6, 0]
export const WORKDAYS = [1, 2, 3, 4, 5]

type Translate = (key: string, values?: Record<string, unknown>) => string

export function scheduleText(when: ScheduleRule, t: Translate): string {
  const days = WEEK.filter(day => when.weekdays?.includes(day))
  const at = { time: when.time }
  switch (when.repeat) {
    case 'once': return t('ma_when_once', { ...at, date: (when.date || '').split('-').reverse().join('/') })
    case 'monthly': return when.month_day ? t('ma_when_month_day', { ...at, day: when.month_day }) : t('ma_when_month_end', at)
    case 'daily': return t('ma_when_daily', at)
  }
  if (days.length === WEEK.length) return t('ma_when_daily', at)
  if (days.join() === WORKDAYS.join()) return t('ma_when_workdays', at)
  return t('ma_when_days', { ...at, days: days.map(day => t(`ma_day_${day}`)).join(', ') })
}

// About how many times a month a schedule runs, for what it may cost.
export function runsAMonth(when: ScheduleRule): number {
  if (when.repeat === 'once' || when.repeat === 'monthly') return 1
  return Math.ceil((when.repeat === 'daily' ? WEEK.length : when.weekdays?.length || 0) * 52 / 12)
}

// What each assistant is on: the work that runs or waits for the person
// comes before the work that waits for a sub-task or a turn.
const SHOWN_FIRST: TaskStatus[] = ['waiting_human', 'running', 'sending_action', 'waiting_children', 'queued']

export function currentWork(work: AssistantWork[], assistantId: string): AssistantWork | undefined {
  return work.filter(w => w.assistant_id === assistantId)
    .sort((a, b) => SHOWN_FIRST.indexOf(a.status) - SHOWN_FIRST.indexOf(b.status))[0]
}

// A moment by the company's clock, whatever the browser's.
export function scheduleTime(iso: string, timeZone: string, locale: string): string {
  return new Intl.DateTimeFormat(locale, { weekday: 'short', day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false, timeZone: timeZone || undefined }).format(new Date(iso))
}
