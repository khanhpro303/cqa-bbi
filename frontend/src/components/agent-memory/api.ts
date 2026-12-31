// Client for the AI's long-term memory (backend package agentmemory).
import api from '../../api'

export type MemoryScope = 'personal' | 'company'
export type MemoryOrigin = 'ai' | 'manual'

export interface AgentMemory {
  id: string
  short_id: string
  scope: MemoryScope
  content: string
  source_text?: string
  customer_codes: string[] | null
  topics: string[] | null
  guards_actions: boolean
  origin: MemoryOrigin
  channel: string
  author_name: string
  owner_name?: string
  mine: boolean
  /** Rewrite it: your own, or a company memory with the AI configuration grant. */
  can_edit: boolean
  /** Take it out of use: also anyone's, with the AI configuration grant. */
  can_archive?: boolean
  created_at: string
  updated_at: string
}

export interface MemoryInput {
  content: string
  customer_codes: string[]
  topics: string[]
  scope: MemoryScope
  guards_actions: boolean
}

export interface SavedMemory {
  data: AgentMemory
  existing?: boolean
  ignored_topics?: string[] | null
  /** Codes that are not customer codes, or past the limit. */
  ignored_codes?: string[] | null
  /** Automatic messages still go out in spite of it: you do not look after
   * these customers (none listed: any customer) in the CRM. */
  guard_gap?: boolean
  guard_gap_codes?: string[] | null
}

export interface MemoryQuery {
  customerCodes?: string[]
  topic?: string
  q?: string
  scope?: MemoryScope | ''
  origin?: MemoryOrigin | ''
  all?: boolean
  limit?: number
}

export interface GuideTopic {
  key: string
  description: string
}

export interface GuardDecision {
  id: string
  kind: string
  label: string
  customer_codes: string[] | null
  decision: 'allow' | 'hold'
  reason: string
  advice?: string
  memory_ids: string[] | null
  preview?: string
  notified: boolean
  created_at: string
}

const base = (tenantId: string) => `/tenants/${tenantId}/agent-memories`

export async function listMemories(tenantId: string, q: MemoryQuery = {}) {
  const params: Record<string, unknown> = {}
  if (q.customerCodes?.length) params.customer_code = q.customerCodes
  if (q.topic) params.topic = q.topic
  if (q.q?.trim()) params.q = q.q.trim()
  if (q.scope) params.scope = q.scope
  if (q.origin) params.origin = q.origin
  if (q.all) params.owner = 'all'
  if (q.limit) params.limit = q.limit
  // customer_code repeats (customer_code=A&customer_code=B): any of them.
  const { data } = await api.get<{ data: AgentMemory[] | null, total: number, manager: boolean }>(base(tenantId), {
    params, paramsSerializer: { indexes: null },
  })
  return { items: data.data || [], total: data.total || 0, manager: !!data.manager }
}

export async function saveMemory(tenantId: string, input: MemoryInput, id?: string): Promise<SavedMemory> {
  const { data } = id
    ? await api.put<SavedMemory>(`${base(tenantId)}/${encodeURIComponent(id)}`, input)
    : await api.post<SavedMemory>(base(tenantId), input)
  return data
}

export async function archiveMemory(tenantId: string, id: string) {
  await api.delete(`${base(tenantId)}/${encodeURIComponent(id)}`)
}

export async function listTopics(tenantId: string): Promise<GuideTopic[]> {
  const { data } = await api.get<{ data: GuideTopic[] | null }>(`${base(tenantId)}/topics`)
  return data.data || []
}

export async function listGuardDecisions(tenantId: string, onlyHeld: boolean): Promise<GuardDecision[]> {
  const { data } = await api.get<{ data: GuardDecision[] | null }>(`/tenants/${tenantId}/agent-guard-decisions`, {
    params: onlyHeld ? { decision: 'hold' } : {},
  })
  return data.data || []
}

// memoryErrorKey maps an API error code to its i18n key.
export function memoryErrorKey(err: unknown): string {
  const code = (err as { response?: { data?: { error?: string } } })?.response?.data?.error || ''
  const known = ['invalid_memory', 'invalid_customer_codes', 'company_scope_requires_admin', 'forbidden', 'memory_not_found', 'too_many_memories']
  return known.includes(code) ? `amem_err_${code}` : 'amem_err_generic'
}
