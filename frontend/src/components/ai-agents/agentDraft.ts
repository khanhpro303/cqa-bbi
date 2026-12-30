// What the agent editor knows of the agent being edited, apart from any screen:
// the rules between its fields, what changed, and what is sent to the server.
import type { Agent, AgentOptions, ToolInfo } from './types'
import { SALES_REQUIRED_TOOLS, SALES_TOOL_GROUP } from './types'
import {
  AGENT_KEY_PATTERN, FLOW_ID_PATTERN, MAX_PROMPT_CHARS, MAX_TASK_BUDGET_USD, SEPAY_LOOKUP_TOOL, normalizeTags, unusableTools,
} from './agentRules'

// The sections of the editor, in the order of its menu.
export type AgentSection = 'general' | 'prompt' | 'guides' | 'tools' | 'work' | 'runtime' | 'revisions'

const FIELD_SECTIONS: Record<string, AgentSection> = {
  kind: 'general', name: 'general', key: 'general', description: 'general', audience: 'general', is_active: 'general',
  'options.assignment_channel_id': 'general',
  system_prompt: 'prompt',
  'options.playbooks': 'guides', 'options.inline_guides': 'guides', knowledge_tags: 'guides',
  tools: 'tools', 'options.sepay_lookup': 'tools',
  'options.delegates': 'work', 'options.task_budget_usd': 'work',
  runtime: 'runtime', langflow_flow_id: 'runtime', provider: 'runtime', model: 'runtime',
  'options.max_tool_calls': 'runtime', 'options.temperature': 'runtime',
}

// sectionOfField names the section that holds a field, by the name the server
// uses for it in an error. A field the page does not know lands on the first
// section, where the message is shown.
export function sectionOfField(field: string): AgentSection {
  return FIELD_SECTIONS[field] ?? 'general'
}
export function isEditorField(field: string): boolean {
  return field in FIELD_SECTIONS
}

// fieldsOf lists an agent's values by the names the server gives its fields.
export function fieldsOf(agent: Agent): Record<string, unknown> {
  const { options, ...rest } = agent
  return {
    ...rest,
    tools: [...agent.tools].sort(),
    ...Object.fromEntries(Object.entries(options).map(([key, value]) => [`options.${key}`, value])),
  }
}

function isBlank(value: unknown): boolean {
  return value === '' || value === null || value === undefined || (Array.isArray(value) && value.length === 0)
}
// sameValue compares two values of a field; one left empty is the same as none.
export function sameValue(a: unknown, b: unknown): boolean {
  return isBlank(a) ? isBlank(b) : JSON.stringify(a) === JSON.stringify(b)
}

// changedSections names the sections whose fields differ between two agents.
export function changedSections(saved: Agent, draft: Agent): Set<AgentSection> {
  const [before, after] = [fieldsOf(saved), fieldsOf(draft)]
  const changed = [...new Set([...Object.keys(before), ...Object.keys(after)])]
    .filter(field => !sameValue(before[field], after[field]))
  return new Set(changed.map(sectionOfField))
}

export function copyAgent(agent: Agent): Agent {
  return JSON.parse(JSON.stringify(agent)) as Agent
}

// canRunTasks mirrors backend Agent.CanRunTasks: who takes tasks given on the app.
export function canRunTasks(agent: Pick<Agent, 'kind' | 'runtime' | 'audience' | 'is_active'>): boolean {
  return agent.is_active && agent.kind !== 'sales' && agent.runtime === 'native' && agent.audience !== 'customer'
}

// takesTasks: the agent would take tasks once it is on, so its settings for
// them count while it is off too.
export function takesTasks(agent: Agent): boolean {
  return canRunTasks({ ...agent, is_active: true })
}

// sepayEligible: only an agent that serves staff alone may read SePay.
export function sepayEligible(agent: Pick<Agent, 'kind' | 'audience'>): boolean {
  return agent.kind !== 'sales' && agent.audience === 'staff'
}

// selectedTools counts SePay, kept in the options, as one more tool.
export function selectedTools(agent: Agent): string[] {
  return agent.options.sepay_lookup === true ? [...agent.tools, SEPAY_LOOKUP_TOOL] : agent.tools
}

// withTools ticks or clears tools. SePay goes to its option.
export function withTools(agent: Agent, names: string[], on: boolean): Agent {
  const listed = names.filter(name => name !== SEPAY_LOOKUP_TOOL)
  const tools = on
    ? [...new Set([...agent.tools, ...listed])]
    : agent.tools.filter(name => !listed.includes(name))
  if (!names.includes(SEPAY_LOOKUP_TOOL)) return { ...agent, tools }
  const { sepay_lookup: _, ...options } = agent.options
  return { ...agent, tools, options: on && sepayEligible(agent) ? { ...options, sepay_lookup: true } : options }
}

// withAgentRules puts an agent in line with its kind and audience: a Sales
// agent serves customers and has the mission tools; no other agent has them or
// a mission channel; SePay is for staff agents. It returns the same agent when
// nothing is out of line.
export function withAgentRules(agent: Agent, catalog: ToolInfo[]): Agent {
  const { sepay_lookup, assignment_channel_id, ...rest } = agent.options
  const sales = agent.kind === 'sales'
  const options: AgentOptions = {
    ...rest,
    ...(sepay_lookup !== undefined && sepayEligible(agent) ? { sepay_lookup } : {}),
    ...(assignment_channel_id !== undefined && sales ? { assignment_channel_id } : {}),
  }
  const salesTools = catalog.filter(tool => tool.group === SALES_TOOL_GROUP).map(tool => tool.name)
  const tools = sales
    ? [...agent.tools, ...SALES_REQUIRED_TOOLS.filter(name => !agent.tools.includes(name))]
    : agent.tools.filter(name => !salesTools.includes(name))
  const audience = sales ? 'customer' : agent.audience
  const same = audience === agent.audience && tools.length === agent.tools.length
    && Object.keys(options).length === Object.keys(agent.options).length
  return same ? agent : { ...agent, audience, tools, options }
}

function budgetInRange(budget: number): boolean {
  return budget >= 0 && budget <= MAX_TASK_BUDGET_USD
}

type Translate = (key: string, values?: Record<string, unknown>) => string

// draftErrors finds what the server would refuse, by field, so the message
// shows at the field without a round trip.
export function draftErrors(draft: Agent, catalog: ToolInfo[], isNew: boolean, t: Translate): Record<string, string> {
  const native = draft.runtime === 'native'
  const unusable = unusableTools(catalog, draft.tools, draft.audience)
  const budget = draft.options.task_budget_usd || 0
  const checks: [string, boolean, string][] = [
    ['name', !draft.name.trim(), t('ag_err_name')],
    ['key', isNew && !AGENT_KEY_PATTERN.test(draft.key.trim()), t('ag_err_key')],
    ['langflow_flow_id', !native && !FLOW_ID_PATTERN.test((draft.langflow_flow_id || '').trim()), t('ag_err_flow')],
    ['system_prompt', native && !(draft.system_prompt || '').trim(), t('ag_field_prompt_native_required')],
    ['system_prompt', promptLength(draft) > MAX_PROMPT_CHARS, t('ag_err_prompt_long', { n: MAX_PROMPT_CHARS.toLocaleString('vi-VN') })],
    ['tools', unusable.length > 0, t('ag_err_tools', { tools: unusable.join(', ') })],
    ['options.task_budget_usd', takesTasks(draft) && !budgetInRange(budget), t('ag_err_task_budget', { max: MAX_TASK_BUDGET_USD })],
  ]
  return Object.fromEntries(checks.filter(([, wrong]) => wrong).map(([field, , message]) => [field, message]))
}

// promptLength counts characters as people do, and as the server does.
export function promptLength(agent: Agent): number {
  return [...(agent.system_prompt || '')].length
}

// agentPayload is what is sent to save the draft: texts trimmed, and only the
// options that hold a value and count for this agent. A cost limit is kept on
// an agent that takes no tasks for now, whose page does not show it.
export function agentPayload(draft: Agent): Agent {
  const { sepay_lookup, temperature, max_tool_calls, delegates, task_budget_usd, ...rest } = draft.options
  const native = draft.runtime === 'native'
  return {
    ...draft,
    key: draft.key.trim(),
    name: draft.name.trim(),
    langflow_flow_id: (draft.langflow_flow_id || '').trim(),
    provider: native ? draft.provider : '',
    model: native ? (draft.model || '').trim() : '',
    knowledge_tags: normalizeTags(draft.knowledge_tags),
    options: {
      ...rest,
      ...(sepay_lookup && sepayEligible(draft) ? { sepay_lookup } : {}),
      ...(isBlank(temperature) ? {} : { temperature }),
      ...(isBlank(max_tool_calls) ? {} : { max_tool_calls }),
      ...(takesTasks(draft) && delegates?.length ? { delegates } : {}),
      ...(task_budget_usd && budgetInRange(task_budget_usd) ? { task_budget_usd } : {}),
    },
  }
}
