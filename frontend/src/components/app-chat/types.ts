/** What the in-app chat's API sends (backend/api/handlers/app_chat.go). */
export interface Chat {
  id: string
  title: string
  created_at: string
  updated_at: string
  /** It goes on in Telegram too. */
  telegram?: boolean
  /** The customer's conversation it stands beside, and the message it began at. */
  conversation_id?: string
  conversation_name?: string
  anchor_message_id?: string
}
/** The person's own Telegram bot (backend/api/handlers/app_chat_telegram.go). */
export interface TelegramStatus {
  /** The owner lets them use the chat there. */
  allowed: boolean
  bot: null | {
    username: string
    name: string
    /** They opened it: it answers `account`. */
    paired: boolean
    account: string
    /** Opens the bot; until `until` it also tells the bot who they are. */
    link: string
    until?: string
    problem?: 'blocked' | 'token'
  }
}

/** A file sent with a question; it has no id until the server has it. */
export interface ChatFile { id: string; name: string; content_type?: string; size: number }
/** An agent tagged in a question: one of the person's own assistants, or one of the company's agents. */
export interface ChatMention { id: string; name: string; personal: boolean }
/** An agent the person can tag. */
export interface ChatAgent extends ChatMention { description: string }

export type ReportKind = 'done' | 'failed' | 'cancelled' | 'question' | 'approval' | 'budget' | 'unsent' | 'unsure' | 'suggestions'
/** Of a message to a customer that was scheduled here, not of an agent's work. */
export const ofScheduled = (kind?: ReportKind): boolean => kind === 'unsent' || kind === 'unsure'
/** What the app itself reports, not an agent: under which name, and with which icon. */
export const appNotice = (kind?: ReportKind): { from: string; icon: string } | null =>
  ofScheduled(kind) ? { from: 'apc_report_scheduled', icon: 'mdi-clock-alert-outline' }
    : kind === 'suggestions' ? { from: 'apc_report_from_suggestions', icon: 'mdi-calendar-star' } : null
/** What an agent tells of work it was given in the chat (backend/appchat/reports.go); the message has the text. */
export interface ChatReport {
  kind: ReportKind
  agent: string
  title: string
  personal: boolean
  options?: string[]
  files?: ChatFile[]
  /** The text is only the beginning. */
  cut?: boolean
  /** The person may no longer read the work. */
  hidden?: boolean
  /** It still waits for the person. */
  open?: boolean
  task_id: string
  root_id: string
  /** Where an unsent message was to go; missing when the person cannot open it. */
  conversation_id?: string
}
/** A chat with a report the person has not seen. */
export interface ChatNews { id: string; title: string; news_at: string; kind?: ReportKind; agent: string; work: string }

export interface ChatStep { tool: string; status: 'running' | 'done' | 'error' | 'waiting'; ms?: number }

export type ChartType = 'column' | 'bar' | 'line' | 'area' | 'combo' | 'pie' | 'doughnut' | 'polar_area' | 'radar' | 'scatter' | 'bubble' | 'funnel' | 'waterfall' | 'heatmap'
export interface ChartPoint { x: number; y: number; size?: number; label?: string }
export interface ChartSeries { name?: string; as?: 'column' | 'line'; values?: (number | null)[]; points?: ChartPoint[] }
/** A chart of an answer, checked by the server (backend/appchat/chart.go): data without looks. */
export interface Chart {
  type: ChartType
  title: string
  note?: string
  unit?: string
  x_title?: string
  y_title?: string
  stack?: 'stacked' | 'percent'
  labels?: string[]
  series: ChartSeries[]
}

export interface ChatMessage {
  id: string
  chat_id: string
  role: 'user' | 'assistant' | 'report'
  status: 'running' | 'done' | 'failed' | 'stopped'
  text: string
  page?: string
  steps?: ChatStep[]
  charts?: Chart[]
  files?: ChatFile[]
  mentions?: ChatMention[]
  report?: ChatReport
  /** A code: why the answer failed. */
  error?: string
  created_at: string
}

export interface ChatCard {
  /** What it does on a page of the app (apc_a_<action>). */
  action?: string
  /** Names it in place of `action`, where that says too little. */
  title?: string
  subject?: string
  /** A coded value is one the app has words for (apc_v_<value>). */
  fields?: { key: string; value: string; coded?: boolean }[]
  body?: string
}

export type ActionStatus = 'pending' | 'executing' | 'done' | 'failed' | 'unknown' | 'dismissed' | 'expired'

/** Something the assistant prepared; it happens only when the person confirms. */
export interface ChatAction {
  id: string
  message_id: string
  tool: string
  status: ActionStatus
  result?: string
  card: ChatCard
  expires_at: string
}

export interface ChatAbilities {
  ready: boolean
  /** A code: why it cannot answer. */
  problem: string
  tools: { name: string; writes: boolean }[]
  /** What can be done on the pages of the app, by the same rights as there. */
  actions?: { name: string; module: string }[]
  /** The pages it finds things on. */
  pages?: string[]
  /** Order tools that are closed to the person, and why. */
  orders_blocked?: { tool: string; why: string }[]
  /** They may use the chat in Telegram, or have a bot from when they could. */
  telegram?: boolean
  max_text: number
  /** How many seconds they can speak for in place of typing; 0 where the server cannot write speech down. */
  voice?: number
}

/** What the mascot shows. */
export type Mood = 'greet' | 'idle' | 'work' | 'happy' | 'sad' | 'petted'
