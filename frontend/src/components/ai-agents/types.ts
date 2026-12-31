// Shapes of the specialist agent API (docs/admin/agents.md).

export type Audience = 'customer' | 'staff' | 'all'
export type Tier = 'public' | 'private'
// '' is an ordinary agent or team; 'sales' a Sales agent or the sales
// coordinator ("Bộ điều phối bán hàng").
export type AgentKind = '' | 'sales'

// Tools every Sales agent has (backend agents.SalesRequiredTools); no other
// agent may have them.
export const SALES_REQUIRED_TOOLS = ['sales_mission_ask_manager', 'sales_mission_close', 'sales_mission_offer']
export const SALES_TOOL_GROUP = 'sales'

export interface AgentOptions {
  max_tool_calls?: number
  temperature?: number | null
  sepay_lookup?: boolean
  // Personal Zalo account used by staff to assign missions to this Sales agent.
  assignment_channel_id?: string
  // Topics the agent reads on demand (backend agents.Playbook).
  playbooks?: Record<string, Playbook>
  // Put the AI Engine rules back in the prompt instead of reading guides.
  inline_guides?: boolean
  // Agents (ids) this one may give sub-tasks to on a task given on the app.
  delegates?: string[]
  // The most a task given to this agent may cost when the person who gives it
  // sets no budget. 0 or none: the tenant's own limit.
  task_budget_usd?: number
}

// Who chose a topic's tools: the tenant's AI (kept current by the server)
// or an administrator.
export type GuideToolsSource = 'ai' | 'manual'

// One topic of an agent's guide: the prompt lists its key and description;
// the content is read on demand, or comes with the first result of a tool.
export interface Playbook {
  description: string
  content: string
  tools?: string[]
  tools_source?: GuideToolsSource
  tools_fingerprint?: string
}

// A built-in guide; a topic with its key extends it.
export interface BuiltinGuide {
  key: string
  title: string
}

// Limits the backend enforces on topics (agents.validatePlaybooks).
export const MAX_PLAYBOOKS = 16
export const MAX_PLAYBOOK_DESCRIPTION = 100
export const MAX_PLAYBOOK_CONTENT = 12_000
export const MAX_ROLE_WITH_PLAYBOOKS = 2_000
export const SECTION_GUIDE_PREFIX = 'quy-tac-'

export interface Agent {
  id: string
  tenant_id?: string
  kind?: AgentKind
  key: string
  name: string
  description: string
  audience: Audience
  runtime: string
  langflow_flow_id: string
  provider: string
  model: string
  system_prompt?: string
  tools: string[]
  knowledge_tags: string[]
  options: AgentOptions
  is_active: boolean
}

// An AI Engine rule an agent's prompt gets (see /ai-agent-tools tool_rules).
export interface ToolRuleRef {
  key: string
  title: string
  // tool | shared | custom
  source: string
}

export interface ToolInfo {
  name: string
  group: string
  tiers: Tier[]
  writes: boolean
  // Not ticked on an agent: `comes` says when the system brings it.
  hidden?: boolean
  comes?: ToolComes[]
  // Works on tasks given on the app (no chat needed).
  tasks?: boolean
  // Works on given tasks and in no chat of an agent.
  tasks_only?: boolean
}

// When the system brings a tool nobody ticks (backend agents.Comes*): on every
// given task, on a personal assistant's task, in a verified staff member's own
// chat, in the in-app chat "Hỏi CQA", with an agent that has guides to open.
export type ToolComes = 'task' | 'own_task' | 'staff_chat' | 'app_chat' | 'guides'

export interface AgentRevision {
  id: string
  agent_id: string
  name: string
  description: string
  system_prompt: string
  edited_by: string
  created_at: string
  // False on a revision saved before the whole setup was kept: the fields
  // below are then empty.
  complete?: boolean
  audience?: Audience
  runtime?: string
  langflow_flow_id?: string
  provider?: string
  model?: string
  tools?: string[]
  knowledge_tags?: string[]
  options?: AgentOptions
}

// How Sales agents work with the person in charge of a mission (sales
// coordinator only).
export interface SalesOptions {
  no_manager_questions?: boolean
  question_hours?: number
  report?: 'key' | 'all' | 'none' | ''
  contact_channel_id?: string
  context_off?: boolean
  context_tools?: string[]
}

export interface TeamOptions {
  sticky_minutes?: number
  disable_handoff?: boolean
  sales?: SalesOptions
}

export interface TeamMembership {
  team_id: string
  agent_id: string
  position: number
  enabled: boolean
}

export interface TeamChannel {
  id: string
  name: string
  channel_type: string
  avatar_url?: string
  // The team the channel itself points at; empty when it follows the default.
  ai_team_id: string
}

export interface Team {
  id: string
  kind?: AgentKind
  name: string
  persona_prompt: string
  router_prompt: string
  default_agent_id: string
  is_default: boolean
  is_active: boolean
  options: TeamOptions
  members: Agent[]
  memberships: TeamMembership[]
  channels: TeamChannel[]
  silent: string[]
}

export interface MemberInput {
  agent_id: string
  position: number
  enabled: boolean
}

export interface TeamInput {
  name: string
  persona_prompt: string
  router_prompt: string
  default_agent_id: string
  is_active: boolean
  options: TeamOptions
  members: MemberInput[]
}

// A document tag and how many chatbot documents carry it.
export interface KnowledgeTag {
  tag: string
  documents: number
}

export interface AgentSettings {
  enabled: boolean
  has_agents: boolean
}

// A 400 from the agents API names the field to show the message next to.
export interface FieldError {
  field: string
  message: string
}

export function fieldErrorOf(err: unknown): FieldError | null {
  const data = (err as { response?: { status?: number, data?: { error?: string, field?: string, message?: string } } })?.response
  if (data?.status === 400 && data.data?.error === 'invalid_agent' && data.data.field) {
    return { field: data.data.field, message: data.data.message || '' }
  }
  return null
}

export function errorCodeOf(err: unknown): string {
  return (err as { response?: { data?: { error?: string } } })?.response?.data?.error || ''
}

// What the server would start a new agent on: the company's default AI model.
// It names Langflow where only a flow can answer; nothing here starts there.
export type NewAgentRuntime = Pick<Agent, 'runtime' | 'provider' | 'model'>

export function emptyAgent(): Agent {
  return {
    id: '', key: '', name: '', description: '', audience: 'customer', runtime: 'native',
    langflow_flow_id: '', provider: '', model: '', system_prompt: '', tools: [], knowledge_tags: [],
    options: {}, is_active: true,
  }
}
