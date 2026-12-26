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
  limits: { agents: number, open_tasks: number, budget_usd: number, max_budget_usd: number }
}

// What each assistant is on: the work that runs or waits for the person
// comes before the work that waits for a sub-task or a turn.
const SHOWN_FIRST: TaskStatus[] = ['waiting_human', 'running', 'sending_action', 'waiting_children', 'queued']

export function currentWork(work: AssistantWork[], assistantId: string): AssistantWork | undefined {
  return work.filter(w => w.assistant_id === assistantId)
    .sort((a, b) => SHOWN_FIRST.indexOf(a.status) - SHOWN_FIRST.indexOf(b.status))[0]
}
