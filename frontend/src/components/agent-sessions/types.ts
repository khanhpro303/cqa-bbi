// Shapes of GET /tenants/:id/agent-sessions (backend/agentsession).

export interface SessionRef {
  id?: string
  name?: string
  type?: string
}

export interface SessionPerson {
  id?: string
  name?: string
  kind?: 'customer' | 'staff' | 'user' | string
  avatar?: string
}

export interface SessionWork {
  id: string
  kind: 'complaint' | 'internal_work' | string
  title: string
  status?: string
  code?: string
}

export interface SessionPlanItem {
  key: string
  title: string
  status: string
  detail?: string
  data?: unknown
  attempts?: number
  tool_calls?: number
  current?: boolean
}

export interface SessionActionInput {
  field: string
  max: number
  required: boolean
}

export interface SessionAction {
  key: string
  style?: 'primary' | 'danger' | 'warning' | string
  method: string
  path: string
  body?: Record<string, unknown>
  input?: SessionActionInput
}

export interface AgentSession {
  id: string
  source: string
  runtime?: string
  status: string
  title: string
  brief?: string
  answer?: string
  error?: string
  // setup: id of what the agent was given for this run (same id, same setup).
  agent: { id?: string, key?: string, name?: string, model?: string, tier?: string, setup?: string }
  requester?: SessionPerson
  // Asked in a group chat. Without it `group` is the CRM group a customer who
  // wrote alone buys for.
  in_group?: boolean
  group?: SessionRef
  channel?: SessionRef
  customer_code?: string
  works: SessionWork[]
  tool_calls: number
  tool_errors: number
  usage?: { input_tokens?: number, output_tokens?: number, total_tokens?: number, cost_usd?: number }
  started_at: string
  updated_at: string
  ended_at?: string
  target?: { url?: string }
  plan?: SessionPlanItem[]
  actions?: SessionAction[]
  // The viewer may delete this run now (ended, and theirs to manage).
  deletable?: boolean
  // Retention dropped the run's steps; its request and outcome remain.
  steps_pruned?: boolean
}

// Photos of a run (GET /agent-sessions/photos, by run id): who asked, and the group.
export interface SessionFaces {
  requester?: string
  group?: string
}

export interface SessionEvent {
  id: string
  at: string
  kind: string
  name?: string
  tool?: string
  status?: string
  duration_ms?: number
  text?: string
  input?: unknown
  output?: string
  step?: string
}

export interface SessionSource {
  key: string
  can_create?: boolean
}

export interface SessionCursor {
  at: string
  id: string
}

export interface SessionPage {
  sessions: AgentSession[]
  next: SessionCursor | null
  sources: SessionSource[]
}

// A browser agent and the start pages it may open (GET /browser-tasks).
export interface BrowserGrant {
  agent_id: string
  entries: string[]
  open_sites?: boolean
}

// How long a tenant keeps runs (GET/PUT /agent-sessions/retention): steps
// (reasoning, tool calls, browser log) first, then the run itself.
export interface RetentionPolicy {
  steps_days: number
  runs_days: number
}

export interface RetentionView {
  policy: RetentionPolicy
  default: RetentionPolicy
  custom: boolean
  max_days: number
}

// POST /agent-sessions/delete-matching: how many runs it removed (or would,
// with dry_run), and whether more match past the cap.
export interface BulkDelete {
  count: number
  more?: boolean
}

// What POST .../agent-sessions/review answers (backend/agentreview).
export interface ReviewRule {
  title: string
  text: string
}

export interface ReviewFinding {
  cause: string
  title: string
  detail: string
  fix: string
  runs: string[]
  rule?: ReviewRule
}

export interface ReviewReport {
  summary: string
  findings: ReviewFinding[]
}
