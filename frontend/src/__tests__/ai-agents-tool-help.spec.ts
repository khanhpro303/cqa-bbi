/// <reference types="node" />
// @vitest-environment happy-dom
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it, vi } from 'vitest'
import { shallowMount } from '@vue/test-utils'
import viMessages from '../i18n/ai-agents-vi'
import enMessages from '../i18n/ai-agents-en'
import ToolHelp from '../components/ai-agents/ToolHelp.vue'
import { OPTION_TOOLS, toolHelpKey, toolLabelKey } from '../components/ai-agents/agentRules'

vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) => params ? `${key}:${JSON.stringify(params)}` : key,
    te: (key: string) => key in viMessages,
  }),
}))

// The tool list the agent editor shows comes from backend/agents/catalog.go
// (GET /ai-agent-tools). Read it here so a new backend tool without a
// plain-language explanation fails this test.
function catalogToolNames(): string[] {
  const source = readFileSync(resolve(process.cwd(), '../backend/agents/catalog.go'), 'utf8')
  const start = source.indexOf('var toolCatalog = []ToolInfo{')
  const end = source.indexOf('\n}\n', start)
  expect(start).toBeGreaterThan(-1)
  return [...source.slice(start, end).matchAll(/Name:\s*(?:"([a-z0-9_]+)"|([A-Za-z][A-Za-z0-9]*))/g)].map(match => {
    if (match[1]) return match[1]
    const definition = source.match(new RegExp(`\\b${match[2]}\\s*=\\s*"([a-z0-9_]+)"`))
    expect(definition, `missing string value for ${match[2]}`).not.toBeNull()
    return definition![1]!
  })
}

const vi_ = viMessages as Record<string, string>
const en_ = enMessages as Record<string, string>

describe('MCP tool explanations', () => {
  // The editor also lists SePay, which is kept as an agent option.
  const names = [...catalogToolNames(), ...OPTION_TOOLS]

  it('reads the backend tool catalog', () => {
    expect(names.length).toBeGreaterThanOrEqual(10)
    expect(names).toContain('search_products')
    expect(names).toContain('complaint_record')
  })

  it.each([['vi', vi_], ['en', en_]])('every tool has a name and an explanation in %s', (_, messages) => {
    const missing = names.flatMap(name => [toolLabelKey(name), toolHelpKey(name)])
      .filter(key => !messages[key]?.trim())
    expect(missing).toEqual([])
  })

  it('has no explanation left for a tool that no longer exists', () => {
    const known = new Set(names.map(toolHelpKey))
    const stale = Object.keys(vi_)
      .filter(key => key.startsWith('ag_tool_help_') && key !== 'ag_tool_help_aria' && !known.has(key))
    expect(stale).toEqual([])
  })

  it('keeps explanations short enough for a small popover', () => {
    const long = names.filter(name => (vi_[toolHelpKey(name)] || '').length > 220)
    expect(long).toEqual([])
  })
})

describe('ToolHelp', () => {
  const stubs = { global: { renderStubDefaultSlot: true } }

  it('renders an info button and the explanation for a known tool', () => {
    const wrapper = shallowMount(ToolHelp, { props: { name: 'lookup_debt' }, ...stubs })
    const html = wrapper.html()
    expect(html).toContain('ag_tool_help_lookup_debt')
    expect(html).toContain('data-testid="tool-help-card-lookup_debt"')
    expect((wrapper.vm as any).label).toBe('ag_tool_lookup_debt')
  })

  it('renders nothing for a tool without an explanation', () => {
    const wrapper = shallowMount(ToolHelp, { props: { name: 'not_a_tool' }, ...stubs })
    expect(wrapper.html()).not.toContain('tool-help')
  })
})
