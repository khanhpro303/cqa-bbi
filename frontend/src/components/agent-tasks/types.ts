// Agent tasks: work a person gives an agent on the app, which the agent may
// split into sub-tasks for its teammates (backend agenttask).

// Whose tasks a list shows: the company's (none), the viewer's own with
// their personal assistants, or everyone's with theirs.
export type TaskScope = '' | 'mine' | 'personal'

export type TaskStatus = 'queued' | 'running' | 'waiting_human' | 'sending_action' | 'waiting_children' | 'succeeded' | 'failed' | 'cancelled'

export const OPEN_STATUSES: TaskStatus[] = ['queued', 'running', 'waiting_human', 'sending_action', 'waiting_children']

export interface TaskRef {
  kind: 'user' | 'agent' | 'system' | string
  id: string
  name?: string
}

// What a task waits for from a person.
export interface TaskQuestion {
  kind: 'question' | 'approval' | 'budget'
  text: string
  options?: string[]
  action?: { id: string, tool: string, summary: string, items?: TaskReply[] }
  at: string
  until?: string
  // The whole tree's, on a budget question.
  budget_usd?: number
  spent_usd?: number
}

/** A message an agent drafted for a conversation (backend agenttask.ActionItem). */
export interface TaskReply {
  key: string
  conversation_id: string
  name: string
  channel: string
  channel_type: string
  /** Whose Zalo it goes out from: that of who gave the task, or the company's. */
  account?: 'mine' | 'company' | 'staff'
  text: string
  max_text: number
  files?: string[]
  warnings?: string[]
  /** The latest message of the conversation that this page shows the approver. */
  last_id?: string
  /** What the customer wrote last before the draft, what came after it, and whether the first of that is left out. */
  asked?: { sender: string, text: string }
  newer?: { sender: string, text: string }[]
  more_newer?: boolean
}

/** The channel takes the words: some, when no file goes along, and no more than it can. */
export const replyFits = (item: TaskReply, text: string) => [...text.trim()].length <= item.max_text && (!!text.trim() || !!item.files?.length)

export interface TaskConversation {
  id: string
  name: string
  channel_name: string
  channel_type: string
}

export interface AgentTask {
  id: string
  root_id: string
  parent_id?: string
  depth: number
  title: string
  goal: string
  expected?: string
  inputs?: unknown
  status: TaskStatus
  result?: string
  error?: string
  question?: TaskQuestion
  runs: number
  budget_usd?: number
  spent_usd: number
  agent: TaskRef
  assigner: TaskRef
  created_at: string
  updated_at: string
  ended_at?: string
  /** The viewer may approve or reject the held action: the person who gave the tree, or the owner. */
  can_decide?: boolean
  /** The viewer may answer what the task asks; a personal assistant's question is its owner's. */
  can_answer?: boolean
  /** The viewer may not read what the tree holds: only the task as it was given is here, and of someone's personal assistant not even that (no goal; no title when it only repeats the goal). */
  restricted?: boolean
  /** Company work about a customer conversation: which, only for who may read messages. */
  about_conversation?: boolean
  conversation?: TaskConversation
}

/** The name of a task whose own the viewer may not read, as an i18n key. */
export const unnamedTask = (task: AgentTask) => (task.about_conversation ? 'at_conversation_title' : 'at_private_title')

/** The page of a conversation. */
export const conversationPath = (tenantId: string, id: string) => `/${tenantId}/messages?conv=${encodeURIComponent(id)}`

export interface TaskEvent {
  id: number
  task_id: string
  kind: string
  actor: TaskRef
  text?: string
  data?: Record<string, unknown> | null
  at: string
}

export interface TaskFile {
  id: string
  task_id: string
  name: string
  content_type: string
  size: number
  created_at: string
  /** The person who gave the task sent it; else an agent made it. */
  uploaded?: boolean
}

export interface TaskTree {
  root_id: string
  tasks: AgentTask[]
  events: TaskEvent[]
  files: TaskFile[]
}

// An agent a task can be given to.
export interface TaskAgent {
  id: string
  key: string
  name: string
  description: string
  delegates: string[]
  // What a task gets when the person sets no budget.
  budget_usd: number
}

// A task being written, before it is given.
export interface TaskDraft {
  agent_id: string
  title: string
  goal: string
  expected: string
  budget_usd: number | ''
  // The task whose words fill() put in the form.
  again_of: string
  // The conversation the task is about, from the one given again.
  conversation: TaskConversation | null
  // They go along where the agents are the person's own assistants.
  files: File[]
  // On its way to the server.
  sending: boolean
}

export function emptyDraft(): TaskDraft {
  return { agent_id: '', title: '', goal: '', expected: '', budget_usd: '', again_of: '', conversation: null, files: [], sending: false }
}

export interface TaskLimits {
  max_depth: number
  max_children: number
  max_tree: number
  max_runs: number
  run_tool_calls: number
  human_wait_hours: number
  budget_usd: number
  personal_agents: number
  personal_open: number
  personal_budget_usd: number
  /** Bots do not write first to the people who give their assistants work by chat. */
  personal_notices_off?: boolean
  personal_schedules: number
  /** No schedule of a personal assistant runs. */
  personal_schedules_off?: boolean
  email_route_id?: string
}

export interface TaskLimitsView {
  limits: TaskLimits
  default: TaskLimits
  custom: boolean
  // Approved emails have a route to go through.
  email_ready: boolean
  // This server runs tasks (Redis is configured).
  runner_ready: boolean
}

export function isOpen(status: string): boolean {
  return (OPEN_STATUSES as string[]).includes(status)
}

export const STATUS_COLOR: Record<string, string> = {
  queued: 'grey',
  // Not the brand red: beside a red error it read as one.
  running: 'info',
  waiting_human: 'warning',
  sending_action: 'info',
  waiting_children: 'info',
  succeeded: 'success',
  failed: 'error',
  cancelled: 'grey',
}

// How a status moves on screen: work that goes on, work that calls for a
// person, or neither.
export function statusMotion(status: string): '' | 'working' | 'waiting' {
  if (status === 'waiting_human') return 'waiting'
  return isOpen(status) && status !== 'queued' ? 'working' : ''
}

// The classes of a status in words (.cqa-pill).
export function statusPill(status: string): string[] {
  const color = STATUS_COLOR[status]
  return [color && color !== 'grey' ? `is-${color}` : 'is-quiet', statusMotion(status) ? 'is-live' : '']
}

// A task tree in display order: each task followed by its sub-tasks.
export function treeOrder(tasks: AgentTask[]): AgentTask[] {
  const byParent = new Map<string, AgentTask[]>()
  for (const task of tasks) {
    const key = task.parent_id || ''
    byParent.set(key, [...(byParent.get(key) || []), task])
  }
  const out: AgentTask[] = []
  const walk = (parent: string) => {
    const children = (byParent.get(parent) || []).sort((a, b) => a.created_at.localeCompare(b.created_at))
    for (const child of children) {
      out.push(child)
      walk(child.id)
    }
  }
  walk('')
  // A task whose parent is not in the list still shows.
  for (const task of tasks) if (!out.includes(task)) out.push(task)
  return out
}

export function formatUSD(value: number | undefined): string {
  return `$${(value || 0).toFixed(value && value < 0.1 ? 3 : 2)}`
}

export function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`
}
