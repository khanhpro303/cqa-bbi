/** What the in-app chat's API sends (backend/api/handlers/app_chat.go). */
export interface Chat { id: string; title: string; created_at: string; updated_at: string }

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
  role: 'user' | 'assistant'
  status: 'running' | 'done' | 'failed' | 'stopped'
  text: string
  page?: string
  steps?: ChatStep[]
  charts?: Chart[]
  /** A code: why the answer failed. */
  error?: string
  created_at: string
}

export interface ChatCard {
  subject?: string
  fields?: { key: string; value: string }[]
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
  max_text: number
}

/** What the mascot shows. */
export type Mood = 'greet' | 'idle' | 'work' | 'happy' | 'sad' | 'petted'
