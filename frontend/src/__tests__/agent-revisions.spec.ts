import { describe, expect, it } from 'vitest'
import { draftFromRevision, revisionDifferences } from '../components/ai-agents/revisions'
import type { Agent, AgentRevision } from '../components/ai-agents/types'

const draft: Agent = {
  id: 'a1', key: 'kho', name: 'Kho', description: 'mới', audience: 'customer', runtime: 'native', langflow_flow_id: '',
  provider: 'openai', model: 'm-2', system_prompt: 'Mới', tools: ['inventory_by_sku', 'lookup_order'], knowledge_tags: ['kho'],
  options: { playbooks: { 'tra-ton': { description: 'Tra tồn', content: 'Bản mới' } } }, is_active: true,
}
const base: AgentRevision = {
  id: 'r1', agent_id: 'a1', name: 'Kho cũ', description: '', system_prompt: 'Cũ', edited_by: '', created_at: '2026-12-01T00:00:00Z',
}
const complete: AgentRevision = {
  ...base, complete: true, audience: 'all', runtime: 'native', langflow_flow_id: '', provider: 'openai', model: 'm-1',
  tools: ['lookup_order', 'inventory_by_sku', 'retired_tool'], knowledge_tags: [],
  options: { temperature: 0.2, playbooks: { 'tra-ton': { description: 'Tra tồn', content: 'Bản cũ' } } },
}
const catalog = ['inventory_by_sku', 'lookup_order']

describe('agent revisions', () => {
  it('puts a complete revision back whole, without tools that are gone', () => {
    const next = draftFromRevision(draft, complete, catalog)
    expect(next).toMatchObject({
      id: 'a1', key: 'kho', is_active: true, name: 'Kho cũ', description: '', system_prompt: 'Cũ', audience: 'all', model: 'm-1',
      tools: ['lookup_order', 'inventory_by_sku'], knowledge_tags: [], options: complete.options,
    })
    next.options.playbooks!['tra-ton'].content = 'đang sửa'
    expect(complete.options!.playbooks!['tra-ton'].content).toBe('Bản cũ')
    expect(draft.name).toBe('Kho')
  })

  it('puts back only the texts of a revision saved before the setup was kept', () => {
    const old = { ...base, complete: false, tools: [], knowledge_tags: [], options: {}, runtime: '', model: '' }
    expect(draftFromRevision(draft, old, catalog)).toEqual({ ...draft, name: 'Kho cũ', description: '', system_prompt: 'Cũ' })
    expect(revisionDifferences(old, draft)).toEqual([])
  })

  it('names what else differs from the draft', () => {
    expect(revisionDifferences(complete, draft)).toEqual(['audience', 'model', 'tools', 'knowledge_tags', 'playbooks', 'temperature'])
    expect(revisionDifferences({ ...complete, options: { ...complete.options, inline_guides: true } }, draft)).toContain('other')
  })

  it('does not call the same setup different', () => {
    const same = { ...base, ...draft, id: 'r2', complete: true, tools: ['lookup_order', 'inventory_by_sku'], options: { ...draft.options, inline_guides: false, delegates: [] } }
    expect(revisionDifferences(same, draft)).toEqual([])
  })
})
