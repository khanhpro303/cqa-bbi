import { describe, expect, it } from 'vitest'
import {
  agentPayload, changedSections, copyAgent, draftErrors, isEditorField, sectionOfField, selectedTools, withAgentRules, withTools,
} from '../components/ai-agents/agentDraft'
import { TOOL_GROUP_ICONS, TOOL_GROUP_ORDER, builtinTools } from '../components/ai-agents/agentRules'
import { type Agent, type ToolInfo, SALES_REQUIRED_TOOLS, emptyAgent } from '../components/ai-agents/types'

const both: ToolInfo['tiers'] = ['public', 'private']
const catalog: ToolInfo[] = [
  { name: 'lookup_debt', group: 'debt', tiers: both, writes: false },
  { name: 'propose_order', group: 'orders', tiers: ['private'], writes: true, tasks_only: true },
  ...SALES_REQUIRED_TOOLS.map(name => ({ name, group: 'sales', tiers: both, writes: true })),
  { name: 'finish_task', group: 'teamwork', tiers: ['private'], writes: true, hidden: true, comes: ['task'] },
  { name: 'app_read', group: 'app', tiers: ['private'], writes: false, hidden: true, comes: ['task', 'staff_chat', 'app_chat'] },
  { name: 'read_agent_playbook', group: 'knowledge', tiers: both, writes: false, hidden: true, comes: ['guides'] },
  { name: 'draw_chart', group: 'app', tiers: ['private'], writes: false, hidden: true, comes: ['app_chat'] },
  { name: 'read_file', group: 'teamwork', tiers: ['private'], writes: false, hidden: true, comes: ['own_task', 'app_chat'] },
  { name: 'retired', group: 'orders', tiers: both, writes: false, hidden: true },
]
const agent = (over: Partial<Agent> = {}): Agent => ({ ...emptyAgent(), id: 'a1', key: 'bot', name: 'Bot', ...over })
// One still on Langflow, from before every agent called its model itself.
const legacy = (over: Partial<Agent> = {}) => agent({ runtime: 'langflow', ...over })
const native = (over: Partial<Agent> = {}) => agent({ runtime: 'native', audience: 'staff', provider: 'openai', model: 'm-1', system_prompt: 'Vai trò.', ...over })
const t = (key: string) => key

describe('changedSections', () => {
  it('names the section of every changed field, options included', () => {
    const saved = native()
    const draft = { ...copyAgent(saved), name: 'Khác', model: 'm-2', options: { delegates: ['a2'], playbooks: { x: { description: 'd', content: 'c' } } } }
    expect([...changedSections(saved, draft)].sort()).toEqual(['general', 'guides', 'runtime', 'work'])
  })

  it('ignores the order of tools and a field emptied again, but not a zero or a switch', () => {
    const saved = native({ tools: ['a', 'b'] })
    const cleared = { ...saved, tools: ['b', 'a'], options: { delegates: [], temperature: '' as unknown as number } }
    expect(changedSections(saved, cleared).size).toBe(0)
    expect([...changedSections(saved, { ...saved, options: { temperature: 0 } })]).toEqual(['runtime'])
    expect([...changedSections(saved, { ...saved, is_active: !saved.is_active })]).toEqual(['general'])
  })

  it('knows every field an agent has', () => {
    const { id: _id, tenant_id: _tenant, created_at: _created, updated_at: _updated, options: _options, ...fields } = native() as Agent & Record<string, unknown>
    expect(Object.keys(fields).filter(field => !isEditorField(field))).toEqual([])
    expect(sectionOfField('options.delegates')).toBe('work')
    expect(isEditorField('team_id')).toBe(false)
  })
})

describe('tools of an agent', () => {
  it('keeps SePay in the options and only on staff agents', () => {
    const staff = withTools(native(), ['lookup_debt', 'sepay_lookup'], true)
    expect(staff.tools).toEqual(['lookup_debt'])
    expect(selectedTools(staff)).toEqual(['lookup_debt', 'sepay_lookup'])
    expect(withTools(staff, ['sepay_lookup'], false).options).toEqual({})
    expect(withTools(agent(), ['sepay_lookup'], true).options).toEqual({})
    expect(withAgentRules({ ...staff, audience: 'all' }, catalog).options).toEqual({})
  })

  it('gives a Sales agent its mission tools and takes them back from any other', () => {
    const sales = withAgentRules(agent({ kind: 'sales', audience: 'staff', tools: ['lookup_debt'] }), catalog)
    expect(sales).toMatchObject({ audience: 'customer', tools: ['lookup_debt', ...SALES_REQUIRED_TOOLS] })
    const normal = withAgentRules({ ...sales, kind: '', options: { assignment_channel_id: 'pz' } }, catalog)
    expect(normal).toMatchObject({ tools: ['lookup_debt'], options: {} })
    expect(withAgentRules(normal, catalog)).toBe(normal)
  })

  it('says when the system brings a tool nobody ticks, and which it keeps elsewhere', () => {
    expect(builtinTools(catalog, { runsTasks: true, chatsWithStaff: true })).toEqual([
      { when: 'task', tools: ['finish_task', 'app_read'] },
      { when: 'staff_chat', tools: ['app_read'] },
      { when: 'guides', tools: ['read_agent_playbook'] },
      { when: 'elsewhere', tools: ['draw_chart', 'read_file'] },
    ])
    expect(builtinTools(catalog, { runsTasks: false, chatsWithStaff: false }).map(group => group.when)).toEqual(['guides', 'elsewhere'])
  })

  it('orders every group that has an icon', () => {
    expect(Object.keys(TOOL_GROUP_ICONS).filter(group => !TOOL_GROUP_ORDER.includes(group))).toEqual([])
  })
})

describe('saving', () => {
  it('sends only what counts for the agent', () => {
    const options = { delegates: ['a2'], task_budget_usd: 5, max_tool_calls: '' as unknown as number, temperature: null, sepay_lookup: true }
    expect(agentPayload(native({ name: ' Bot ', knowledge_tags: ['Công Nợ', 'công nợ'], options }))).toMatchObject({
      name: 'Bot', knowledge_tags: ['công nợ'], provider: 'openai', options: { delegates: ['a2'], task_budget_usd: 5, sepay_lookup: true },
    })
    // Off for now, it still keeps its teammates.
    expect(agentPayload(native({ is_active: false, options })).options).toMatchObject({ delegates: ['a2'] })
    const customer = agentPayload(native({ audience: 'customer', runtime: 'langflow', langflow_flow_id: ' f-1 ', options }))
    expect(customer).toMatchObject({ langflow_flow_id: 'f-1', provider: '', model: '' })
    // Its cost limit waits for the day it takes work again.
    expect(customer.options).toEqual({ task_budget_usd: 5 })
    // One out of range cannot be seen there to be put right, and is left out.
    expect(agentPayload(agent({ options: { task_budget_usd: 101 } })).options).toEqual({})
  })

  it('finds what the server would refuse, by field', () => {
    expect(draftErrors(native(), catalog, false, t)).toEqual({})
    expect(Object.keys(draftErrors(legacy({ name: ' ', key: 'Bad Key', langflow_flow_id: 'a/b' }), catalog, true, t))).toEqual(['name', 'key', 'langflow_flow_id'])
    expect(draftErrors(agent(), catalog, true, t)).toEqual({ system_prompt: 'ag_field_prompt_native_required' })
    expect(draftErrors(native({ system_prompt: ' ' }), catalog, false, t)).toEqual({ system_prompt: 'ag_field_prompt_native_required' })
    expect(draftErrors(native({ system_prompt: 'x'.repeat(120_001) }), catalog, false, t)).toEqual({ system_prompt: 'ag_err_prompt_long' })
    expect(draftErrors(legacy({ tools: ['propose_order'] }), catalog, false, t)).toEqual({ tools: 'ag_err_tools' })
    expect(draftErrors(native({ options: { task_budget_usd: 101 } }), catalog, false, t)).toEqual({ 'options.task_budget_usd': 'ag_err_task_budget' })
    // A budget this agent would not send is not held against it.
    expect(draftErrors(legacy({ options: { task_budget_usd: 101 } }), catalog, false, t)).toEqual({})
  })
})
