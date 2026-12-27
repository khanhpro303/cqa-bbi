// @vitest-environment happy-dom
import { beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import TeamTest from '../components/test-chat/TeamTest.vue'
import { useAuthStore } from '../stores/auth'
import { useTestChatStore } from '../stores/testChat'
import type { Agent, Audience, Team } from '../components/ai-agents/types'

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string) => key, te: (key: string) => key.startsWith('ag_test_') }),
}))

const agent = (id: string, key: string, audience: Audience = 'customer'): Agent => ({
  id, key, name: key, description: '', audience, runtime: 'langflow', langflow_flow_id: '', provider: '', model: '',
  tools: [], knowledge_tags: [], options: {}, is_active: true,
})
const team: Team = {
  id: 't1', name: 'Mặc định', persona_prompt: '', router_prompt: '', default_agent_id: 'a1', is_default: true, is_active: true, options: {},
  members: [agent('a1', 'ban-hang'), agent('a2', 'cong-no'), agent('a3', 'noi-bo', 'staff')],
  memberships: [
    { team_id: 't1', agent_id: 'a1', position: 0, enabled: true },
    { team_id: 't1', agent_id: 'a2', position: 1, enabled: true },
    { team_id: 't1', agent_id: 'a3', position: 2, enabled: true },
  ],
  channels: [], silent: [],
}

let teams: Team[] = [team]
/** The teams come from the API; the ERP contexts from here. */
const contexts = vi.fn()
beforeEach(() => {
  setActivePinia(createPinia())
  teams = [team]
  contexts.mockReset().mockResolvedValue({ data: { items: [] } })
  mocks.get.mockReset().mockImplementation((url: string, config: { params: { search: string } }) => (
    url.endsWith('/ai-teams') ? Promise.resolve({ data: { teams } }) : contexts(url, config)
  ))
  mocks.post.mockReset()
})

async function openTest(role = 'member') {
  useAuthStore().tenantPerms = { role, permissions: { ai_agent_management: 'rw' } } as never
  const wrapper = shallowMount(TeamTest, {
    props: { tenantId: 'tenant-1', skin: 'messenger' },
    global: {
      renderStubDefaultSlot: true,
      mocks: { $t: (key: string, params?: Record<string, unknown>) => [key, ...Object.values(params ?? {})].join(' ') },
      stubs: {
        TeamTurn: false,
        VAutocomplete: {
          props: ['items'],
          emits: ['update:modelValue', 'update:search'],
          template: `<div>
            <input @input="$emit('update:search', $event.target.value)" />
            <button v-for="item in items" :key="item.key" @click="$emit('update:modelValue', item)">{{ item.title }}</button>
          </div>`,
        },
        VSelect: {
          props: ['items'],
          emits: ['update:modelValue'],
          template: `<div><button v-for="item in items" :key="item.value ?? item" @click="$emit('update:modelValue', item.value ?? item)">{{ item.title ?? item }}</button></div>`,
        },
        VSwitch: {
          emits: ['update:modelValue'],
          template: `<button type="button" @click="$emit('update:modelValue', true)" />`,
        },
      },
    },
  })
  await flushPromises()
  const vm = wrapper.vm as unknown as {
    message: string, currentAgent: string, audience: string, reply: boolean, error: string, teamId: string
    lines: { from: string, text: string, label?: string }[], run: () => Promise<void>, result: { agent?: { key: string } } | null
  }
  return { wrapper, vm }
}

it('routes a message and continues the chat with the chosen agent', async () => {
  const { vm } = await openTest()
  mocks.post.mockResolvedValueOnce({ data: {
    agent: { id: 'a2', key: 'cong-no', name: 'cong-no' }, reason: 'router', router_reason: 'hỏi công nợ', routed: true,
    candidates: [{ id: 'a1', key: 'ban-hang', name: 'ban-hang' }, { id: 'a2', key: 'cong-no', name: 'cong-no' }],
  } })
  vm.message = 'em còn nợ bao nhiêu?'
  await vm.run()
  await flushPromises()
  expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/ai-agents/test', {
    team_id: 't1', audience: 'customer', message: 'em còn nợ bao nhiêu?', current_agent: '', reply: false, session_id: '',
  })
  expect(vm.result?.agent?.key).toBe('cong-no')
  expect(vm.currentAgent).toBe('cong-no')
  expect(vm.lines.at(-1)).toMatchObject({ from: 'system', text: 'ag_test_answered_by cong-no · ag_test_reason_router' })

  mocks.post.mockResolvedValueOnce({ data: {
    agent: { id: 'a2', key: 'cong-no', name: 'cong-no' }, reason: 'router_kept', candidates: [],
    reply: 'Dạ anh còn nợ...', session_id: '5d0e8f0e-1111-4c3a-9d55-0123456789ab',
    usage: { provider: 'claude', model: 'm', input_tokens: 10, output_tokens: 5, estimated: false, cost_usd: 0.001 },
  } })
  vm.reply = true
  vm.message = 'còn hạn thanh toán không?'
  await vm.run()
  await flushPromises()
  expect(mocks.post.mock.calls[1][1]).toMatchObject({ current_agent: 'cong-no', reply: true })
  expect(vm.lines.at(-1)).toMatchObject({ from: 'bot', text: 'Dạ anh còn nợ...', label: 'cong-no · ag_test_reason_router_kept' })
})

it('tests as a selected Zalo group and renders the actual tool calls and returned SKUs', async () => {
  const { wrapper, vm } = await openTest('owner')
  contexts.mockImplementation((_url, { params }) => Promise.resolve({ data: { items: params.search ? [
    { id: 'zalo-1', type: 'group', name: 'Cửa hàng Việt', customer_codes: ['S007', 'S014'] },
  ] : [] } }))

  vm.reply = true
  vm.message = 'Mẫu này có size XL không?'
  await wrapper.vm.$nextTick()
  const picker = wrapper.get('[data-testid="test-context"]')
  await picker.get('input').setValue('Cửa hàng')
  await vi.waitFor(() => expect(picker.find('button').exists()).toBe(true))
  expect(contexts).toHaveBeenLastCalledWith('/tenants/tenant-1/ai-agents/test-contexts', expect.objectContaining({ params: { search: 'Cửa hàng' } }))
  await picker.get('button').trigger('click')

  await vm.run()
  expect(mocks.post).not.toHaveBeenCalled()
  await wrapper.get('[data-testid="test-context-code"]').findAll('button')[1]!.trigger('click')
  mocks.post.mockResolvedValueOnce({ data: {
    agent: { id: 'a1', key: 'ban-hang', name: 'ban-hang' }, reply: 'Dạ có size XL.',
    tool_calls: [{ name: 'search_product_variants', status: 'ok', skus: ['FF800-XL'] }, { name: 'inventory_by_sku', status: 'blocked' }],
  } })

  await vm.run()
  expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/ai-agents/test', expect.objectContaining({
    context_type: 'group', context_id: 'zalo-1', customer_code: 'S014', reply: true,
  }))
  const trace = wrapper.get('[data-testid="test-tool-calls"]').text()
  expect(trace).toContain('search_product_variants')
  expect(trace).toContain('FF800-XL')
  expect(trace).toContain('inventory_by_sku')
  expect(trace).toContain('ag_test_tool_blocked')
  wrapper.unmount()
})

it('discards an in-flight ERP result when switching to staff', async () => {
  const { wrapper, vm } = await openTest('owner')
  contexts.mockResolvedValue({ data: { items: [{ id: 'customer-1', type: 'customer', name: 'Cửa hàng Việt', customer_codes: ['S007'] }] } })

  vm.reply = true
  vm.message = 'Cho hỏi mã hàng này'
  await wrapper.vm.$nextTick()
  const picker = wrapper.get('[data-testid="test-context"]')
  await vi.waitFor(() => expect(picker.find('button').exists()).toBe(true))
  await picker.get('button').trigger('click')

  let completeRequest: () => void = () => {}
  mocks.post.mockReturnValueOnce(new Promise(resolve => {
    completeRequest = () => resolve({ data: {
      agent: { id: 'a1', key: 'ban-hang', name: 'ban-hang' }, reply: 'Dạ có.', session_id: 'old-erp-session',
      tool_calls: [{ name: 'search_product_variants', status: 'ok', skus: ['FF800-XL'] }],
    } })
  }))
  const running = vm.run()
  expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/ai-agents/test', expect.objectContaining({
    context_type: 'customer', context_id: 'customer-1', customer_code: 'S007',
  }))
  vm.audience = 'staff'
  await wrapper.vm.$nextTick()
  completeRequest()
  await running

  expect(wrapper.find('[data-testid="test-context"]').exists()).toBe(false)
  expect(wrapper.find('[data-testid="test-tool-calls"]').exists()).toBe(false)
  // A new sender starts a new chat, empty box included.
  expect(vm.lines).toEqual([])
  vm.message = 'Cho hỏi mã hàng này'
  mocks.post.mockResolvedValueOnce({ data: { silent: true } })
  await vm.run()
  expect(mocks.post).toHaveBeenLastCalledWith('/tenants/tenant-1/ai-agents/test', {
    team_id: 't1', audience: 'staff', message: 'Cho hỏi mã hàng này', current_agent: '', reply: true, session_id: '',
  })
  wrapper.unmount()
})

it('keeps the routing result when the reply cannot run', async () => {
  const { wrapper, vm } = await openTest()
  mocks.post.mockRejectedValueOnce({ response: { data: {
    error: 'console_flow_not_configured',
    routing: { agent: { id: 'a1', key: 'ban-hang', name: 'ban-hang' }, reason: 'team_default', candidates: [] },
  } } })
  vm.reply = true
  vm.message = 'chào shop'
  await vm.run()
  await flushPromises()
  expect(vm.error).toBe('ag_test_err_console_flow_not_configured')
  expect(wrapper.get('[data-testid="test-agent"]').text()).toBe('ban-hang')
})

it('opts a reply into native budget feedback and shows its measurements', async () => {
  const { wrapper, vm } = await openTest()
  vm.reply = true
  vm.message = 'đổi trả thế nào?'
  await wrapper.vm.$nextTick()
  expect(wrapper.find('[data-testid="test-budget-feedback"]').exists()).toBe(false)
  teams = [{ ...team, members: [{ ...agent('a1', 'ban-hang'), runtime: 'native', tools: ['search_knowledge'] }] }]
  useTestChatStore().open('team', team.id)
  await flushPromises()
  vm.message = 'đổi trả thế nào?'
  await wrapper.get('[data-testid="test-budget-feedback"]').trigger('click')

  mocks.post.mockResolvedValueOnce({ data: {
    agent: { id: 'a1', key: 'ban-hang', name: 'ban-hang' },
    reply: 'Dạ em gửi chính sách.',
    runtime: 'native',
    usage: { provider: '9router', model: 'gpt-6.1-sol', input_tokens: 100, output_tokens: 20, estimated: false, cost_usd: 0, cost_source: 'unavailable' },
    meter: { feedback: true, elapsed_ms: 1400, model_rounds: 3, usage_rounds: 2, tool_calls: 2, tool_call_limit: 8, last_input_tokens: 360 },
  } })
  await vm.run()
  await flushPromises()
  expect(mocks.post.mock.calls[0][1]).toMatchObject({ reply: true, budget_feedback: true })
  const meter = wrapper.get('[data-testid="test-meter"]')
  expect(meter.text()).toContain('ag_test_meter_feedback')
  expect(meter.text()).toContain('ag_test_meter_last_input')
  expect(meter.text()).toContain('ag_test_meter_partial_usage')
  expect(wrapper.get('[data-testid="test-cost-unavailable"]').text()).toContain('ag_test_cost_unavailable')
  expect(wrapper.text()).not.toContain('$0.0000')
})

it('starts with the team the page asked for, and leaves out Sales teams and empty ones', async () => {
  teams = [team, { ...team, id: 't2', name: 'Tối', is_default: false }, { ...team, id: 't3', kind: 'sales' } as Team, { ...team, id: 't4', members: [] }]
  useTestChatStore().teamId = 't2'
  const { wrapper, vm } = await openTest()
  expect(vm.teamId).toBe('t2')
  expect(wrapper.get('[data-testid="test-team"]').findAll('button').map(button => button.text())).toEqual(['Mặc định', 'Tối'])
})

it('gives a message back to the box when nobody could answer it', async () => {
  const { vm } = await openTest()
  mocks.post.mockRejectedValueOnce({ response: { data: { error: 'boom' } } })
  vm.message = 'chào shop'
  const running = vm.run()
  vm.message = 'có ai không'
  await running
  expect(vm.lines).toEqual([])
  expect(vm.message).toBe('chào shop\ncó ai không')
})

it('starts over when a page asks to try the same team again', async () => {
  const { vm } = await openTest()
  mocks.post.mockResolvedValueOnce({ data: { agent: { id: 'a2', key: 'cong-no', name: 'cong-no' }, reason: 'router', candidates: [] } })
  vm.message = 'em còn nợ bao nhiêu?'
  await vm.run()
  expect(vm.currentAgent).toBe('cong-no')
  // From the menu the chat goes on, unless its agent has left the team.
  useTestChatStore().open('team')
  await flushPromises()
  expect(vm.currentAgent).toBe('cong-no')
  useTestChatStore().open('team', team.id)
  await flushPromises()
  expect(vm.currentAgent).toBe('')
  expect(vm.lines).toEqual([])
})

it('does not write to another team when the one asked for did not load', async () => {
  const { wrapper, vm } = await openTest()
  expect(vm.teamId).toBe('t1')
  // Made after this list was read.
  teams = [team, { ...team, id: 't2', name: 'Tối', is_default: false }]
  mocks.get.mockRejectedValueOnce(new Error('offline'))
  useTestChatStore().open('team', 't2')
  await flushPromises()
  expect(wrapper.find('[data-testid="test-teams-failed"]').exists()).toBe(true)
  expect(wrapper.getComponent({ name: 'TestPhone' }).props('closed')).toBe(true)
  useTestChatStore().open('team')
  await flushPromises()
  expect(vm.teamId).toBe('t2')
  expect(wrapper.getComponent({ name: 'TestPhone' }).props('closed')).toBe(false)
})
