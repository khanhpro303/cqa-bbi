import type { ChatAbilities } from './types'

/** A first question. It needs one of its tools, and comes first on the pages it belongs to. */
interface Suggestion { key: string; tool: string | string[]; pages: string[] }

const SUGGESTIONS: Suggestion[] = [
  { key: 'apc_ask_my_work', tool: 'internal_work_find', pages: ['', 'chat-memory'] },
  { key: 'apc_ask_complaints', tool: 'cqa_list_complaints', pages: ['', 'chat-memory', 'service-quality'] },
  { key: 'apc_ask_stock', tool: 'inventory_by_sku', pages: ['recommendations', 'crm'] },
  { key: 'apc_ask_quality', tool: 'cqa_search_violations', pages: ['service-quality', 'jobs', 'messages'] },
  { key: 'apc_ask_order', tool: 'lookup_order', pages: ['crm', 'dropship'] },
  { key: 'apc_ask_stats', tool: 'cqa_get_stats', pages: ['', 'messages', 'channels'] },
  { key: 'apc_ask_new_order', tool: 'draft_order_create', pages: ['crm'] },
  { key: 'apc_ask_shipment', tool: 'lookup_shipment', pages: ['dropship'] },
  { key: 'apc_ask_debt', tool: 'lookup_customer_debt', pages: ['crm'] },
  { key: 'apc_ask_ops', tool: 'cqa_get_ops_report', pages: ['ops-reports'] },
  { key: 'apc_ask_jobs', tool: 'cqa_list_jobs', pages: ['jobs', 'notifications', 'activity-logs'] },
  { key: 'apc_ask_knowledge', tool: ['search_knowledge', 'search_drive'], pages: ['knowledge'] },
  { key: 'apc_ask_train', tool: 'second_brain_draft', pages: ['knowledge'] },
  { key: 'apc_ask_law', tool: 'search_law', pages: ['knowledge'] },
  { key: 'apc_ask_give_work', tool: 'internal_work_plan', pages: ['users', 'sales-missions'] },
  { key: 'apc_ask_assistants', tool: 'my_assistant_work', pages: ['my-assistants', 'ai-agents'] },
  { key: 'apc_ask_incoming', tool: 'lookup_incoming_stock', pages: ['recommendations'] },
  { key: 'apc_ask_promo', tool: 'lookup_b2b_promotions', pages: ['crm'] },
]

/** Up to four questions this person can have answered, on this page of the company. */
export function suggestionsFor(abilities: ChatAbilities | null, page: string): string[] {
  const has = new Set(abilities?.tools.map(tool => tool.name))
  const open = SUGGESTIONS.filter(({ tool }) => [tool].flat().some(name => has.has(name)))
  return [...open.filter(s => s.pages.includes(page)), ...open.filter(s => !s.pages.includes(page))].slice(0, 4).map(s => s.key)
}
