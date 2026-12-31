// @vitest-environment happy-dom
import { expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import AgentDirectory from '../components/ai-agents/AgentDirectory.vue'
import type { Agent } from '../components/ai-agents/types'

vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string, params?: Record<string, unknown>) => params ? `${key}:${JSON.stringify(params)}` : key }),
}))

const button = defineComponent({ setup: (_, { attrs, slots }) => () => h('button', attrs, slots.default?.()) })
const input = defineComponent({
  props: ['modelValue'],
  emits: ['update:modelValue'],
  setup: (props, { attrs, emit }) => () => h('input', {
    ...attrs, value: props.modelValue,
    onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value),
  }),
})
const global = {
  stubs: { VTextField: input, VSelect: input, VBtn: button, VIcon: true, VSpacer: true, AIProviderIcon: true, AIModelIcon: true },
}

function agent(over: Partial<Agent>): Agent {
  return {
    id: over.key || 'a', key: 'a', name: 'A', description: '', audience: 'customer', runtime: 'langflow',
    langflow_flow_id: '', provider: '', model: '', tools: [], knowledge_tags: [], options: {}, is_active: true,
    ...over,
  } as Agent
}
const agents = [
  agent({ key: 'kh', name: 'Trợ lý khách hàng', audience: 'customer', tools: ['a', 'b'] }),
  agent({ key: 'nb', name: 'Trợ lý nội bộ', audience: 'staff', runtime: 'native', tools: ['a'], options: { sepay_lookup: true } as Agent['options'] }),
  agent({ key: 'cn', name: 'Công nợ', audience: 'staff', is_active: false }),
]
const defaultTeam = { id: 'default', name: 'Mặc định', channels: [] }
const teams: Record<string, typeof defaultTeam[]> = { kh: [defaultTeam], nb: [defaultTeam] }

function mountDirectory() {
  return mount(AgentDirectory, {
    props: { agents, loaded: true, teamsOf: (id: string) => teams[id] || [], channelAvatarUrl: () => '' },
    global,
  })
}

it('groups agents by audience with a count per section', () => {
  const wrapper = mountDirectory()
  const sections = wrapper.findAll('.section-toggle')
  expect(sections.map(s => s.attributes('data-section'))).toEqual(['customer', 'staff'])
  expect(sections[1]!.find('.count').text()).toBe('2')
  expect(wrapper.get('[data-testid="agent-row-kh"] .team-chip').text()).toBe('Mặc định')
  expect(wrapper.get('[data-testid="agent-row-nb"]').text()).toContain('SePay')
  expect(wrapper.get('[data-testid="agent-row-cn"]').text()).toContain('ag_not_in_team')
})

it('marks the agents still on Langflow', () => {
  const wrapper = mountDirectory()
  expect(wrapper.get('[data-testid="agent-legacy-kh"]').text()).toBe('ag_badge_langflow')
  expect(wrapper.find('[data-testid="agent-legacy-nb"]').exists()).toBe(false)
})

it('filters by search text without accents and by agents outside any team', async () => {
  const wrapper = mountDirectory()
  await wrapper.get('[data-testid="agent-search"]').setValue('cong no')
  expect(wrapper.findAll('article').map(a => a.attributes('data-testid'))).toEqual(['agent-row-cn'])

  await wrapper.get('[data-testid="agent-search"]').setValue('')
  await wrapper.get('[data-testid="agent-no-team"]').trigger('click')
  expect(wrapper.findAll('article').map(a => a.attributes('data-testid'))).toEqual(['agent-row-cn'])
})

it('collapses a section and opens an agent from its row', async () => {
  const wrapper = mountDirectory()
  await wrapper.get('[data-section="staff"]').trigger('click')
  expect(wrapper.find('[data-testid="agent-row-nb"]').exists()).toBe(false)

  await wrapper.get('[data-testid="agent-row-kh"] .row-toggle').trigger('click')
  expect(wrapper.emitted('open')).toEqual([['kh']])
})
