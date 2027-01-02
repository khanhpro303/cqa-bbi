/** What "Đề xuất hôm nay" gets (backend/api/handlers/work_suggestions.go). */
export interface SuggestionEvidence { message_id: string; from: string; at: string; text: string; files?: string[] }

export type SuggestionMark = 'done' | 'not_needed' | 'wrong' | 'open'

export interface Suggestion {
  id: string
  title: string
  reason: string
  todo: string
  /** The tool of the in-app chat that does it, '' when people have to. */
  tool: string
  at: string | null
  past: boolean
  unsure: boolean
  group: { id: string; name: string; channel: string; channel_type: string }
  conversation_id: string
  evidence: SuggestionEvidence[]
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

/** How the reading stands; only for owners and admins. */
export interface SuggestionReading {
  on: boolean
  /** The switch of all AI agents. */
  agents_on: boolean
  cron: string
  budget_usd: number
  last_run_at: string | null
  last_run_status: string
  last_run_error: string
  groups: ReadGroup[]
}

export type SuggestionPart = 'sure' | 'unsure' | 'same'
/** Under which heading it stands: what needs a closer look comes after what does not. */
export const partOf = (s: Suggestion): SuggestionPart => s.same_work ? 'same' : s.unsure ? 'unsure' : 'sure'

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
