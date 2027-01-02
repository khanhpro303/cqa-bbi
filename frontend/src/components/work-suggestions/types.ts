/** What "Đề xuất hôm nay" gets (backend/api/handlers/work_suggestions.go). */
export interface SuggestionEvidence {
  /** Of a message: who wrote it, when and what. */
  message_id?: string
  from?: string
  at?: string
  text?: string
  files?: string[]
  /** A customer wrote it. */
  customer?: boolean
  /** The internal group it is from. */
  group?: string
  channel?: string
  channel_type?: string
  /** Of a page: its name, and what the AI saw there. */
  title?: string
  saw?: string
  /** Where to look at it, after the company in the address. */
  page?: string
}

export type SuggestionMark = 'done' | 'not_needed' | 'wrong' | 'open'

export interface Suggestion {
  id: string
  title: string
  reason: string
  todo: string
  /** What of the app does it: a tool of the in-app chat, or "app_do:" and a button of a page; '' when people have to. */
  tool: string
  at: string | null
  past: boolean
  unsure: boolean
  group: { id: string; name: string; channel: string; channel_type: string }
  conversation_id: string
  evidence: SuggestionEvidence[]
  /** The pages and groups it is from, each once. */
  sources: string[]
  /** Others have it in their list too. */
  shared: boolean
  /** Internal work that looks the same; without a title for who may not see it. */
  same_work: { id?: string; title?: string; status?: string } | null
  /** Who had the app prepare it lately. */
  taken_by?: string
  taken_by_me?: boolean
  /** The person's own word. */
  mark?: SuggestionMark
  done: boolean
  done_by?: string
  created_at: string
  seen_at: string
}

export interface ReadGroup { id: string; name: string; channel: string; problem: string; chosen: boolean; read_at: string | null }

/** Somebody the AI looks for: the owners and admins together ('' for a name), and every member with the right alone. */
export interface SuggestionLooker { name: string; looked_at: string | null; problem: string; pages: string[] }

/** How the looking stands for the person: with nothing in the list they have to know whether the AI looked at all. */
export interface SuggestionMine { on: boolean; looked_at: string | null; problem: string }

/** How the looking stands; only for owners and admins. */
export interface SuggestionReading {
  on: boolean
  /** The switch of all AI agents. */
  agents_on: boolean
  /** The AI may look through the whole app, and not only read the chosen groups. */
  app: boolean
  /** The company has set this up. */
  saved: boolean
  cron: string
  budget_usd: number
  spent_usd: number
  lookers: SuggestionLooker[]
  /** Zalo groups it leaves out until CRM says whose they are. */
  unsorted_groups: number
  last_run_at: string | null
  last_run_status: string
  last_run_error: string
  groups: ReadGroup[]
}

export type SuggestionPart = 'sure' | 'unsure' | 'same'
/** Under which heading it stands: what needs a closer look comes after what does not. */
export const partOf = (s: Suggestion): SuggestionPart => s.same_work ? 'same' : s.unsure ? 'unsure' : 'sure'

/** The first few, with how many more there are. */
export const someOf = (names: string[], most = 2): string => names.slice(0, most).join(', ') + (names.length > most ? ` +${names.length - most}` : '')

/** "T2 04/01, 09:00": the day of the week says more than the year. */
export function dayAndTime(iso: string, locale: string): string {
  const at = new Date(iso)
  return Number.isNaN(at.getTime()) ? '' : new Intl.DateTimeFormat(locale, { weekday: 'short', day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' }).format(at)
}

/** The hours of a schedule that runs every day on the hour, null for any other. */
export function hoursOf(cron: string): number[] | null {
  const hours = /^0 (\d{1,2}(?:,\d{1,2})*) \* \* \*$/.exec(cron.trim())?.[1]?.split(',').map(Number)
  return hours?.every(hour => hour < 24) ? [...new Set(hours)].sort((a, b) => a - b) : null
}
export const cronOf = (hours: number[]): string => `0 ${[...hours].sort((a, b) => a - b).join(',')} * * *`
