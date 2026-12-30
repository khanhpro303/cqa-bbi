import type { Agent, AgentRevision } from './types'

// What a complete revision holds besides its name, description and prompt.
const SETUP_FIELDS = ['audience', 'runtime', 'langflow_flow_id', 'provider', 'model', 'tools', 'knowledge_tags'] as const
// Settings with a label of their own; any other option counts as "other".
const OPTION_FIELDS = ['playbooks', 'max_tool_calls', 'temperature'] as const

export type RevisionField = typeof SETUP_FIELDS[number] | typeof OPTION_FIELDS[number] | 'other'

function sameValue(a: unknown, b: unknown): boolean {
  return JSON.stringify(canonical(a)) === JSON.stringify(canonical(b))
}

// Lists of names have no order here, and an empty value is the same as none
// (0 is a value: temperature 0 is not the provider's default).
function canonical(value: unknown): unknown {
  if (value === '' || value === false || value === null) return undefined
  if (Array.isArray(value)) return value.length ? [...value].sort() : undefined
  if (typeof value !== 'object') return value
  const entries = Object.entries(value).map(([key, v]) => [key, canonical(v)] as const).filter(([, v]) => v !== undefined)
  return entries.length ? Object.fromEntries(entries.sort(([a], [b]) => a.localeCompare(b))) : undefined
}

// revisionDifferences names what else differs from the draft, beyond the
// name, description and prompt the page already compares.
export function revisionDifferences(rev: AgentRevision, draft: Agent): RevisionField[] {
  if (!rev.complete) return []
  const setup = SETUP_FIELDS.filter(field => !sameValue(rev[field], draft[field]))
  const options = OPTION_FIELDS.filter(field => !sameValue(rev.options?.[field], draft.options[field]))
  const rest = (o: Agent['options'] = {}) => Object.fromEntries(Object.entries(o).filter(([key]) => !(OPTION_FIELDS as readonly string[]).includes(key)))
  return [...setup, ...options, ...(sameValue(rest(rev.options), rest(draft.options)) ? [] : ['other' as const])]
}

// draftFromRevision is the draft with a revision put back in it. A tool that
// no longer exists stays out. A revision saved before the whole setup was
// kept puts back its name, description and prompt only.
export function draftFromRevision(draft: Agent, rev: AgentRevision, toolNames: string[]): Agent {
  const texts = { name: rev.name, description: rev.description || '', system_prompt: rev.system_prompt || '' }
  if (!rev.complete) return { ...draft, ...texts }
  return {
    ...draft,
    ...texts,
    audience: rev.audience ?? draft.audience,
    runtime: rev.runtime ?? draft.runtime,
    langflow_flow_id: rev.langflow_flow_id ?? '',
    provider: rev.provider ?? '',
    model: rev.model ?? '',
    tools: (rev.tools ?? []).filter(name => toolNames.includes(name)),
    knowledge_tags: [...(rev.knowledge_tags ?? [])],
    // A copy: editing the draft must not change the revision on the page.
    options: JSON.parse(JSON.stringify(rev.options ?? {})),
  }
}

// revisionTime is when a revision was saved, as people read it.
export function revisionTime(iso: string): string {
  const date = new Date(iso)
  return Number.isNaN(date.getTime()) ? iso : date.toLocaleString('vi-VN', { dateStyle: 'short', timeStyle: 'short' })
}
