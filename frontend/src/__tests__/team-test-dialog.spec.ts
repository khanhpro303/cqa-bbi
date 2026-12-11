// @vitest-environment happy-dom
import { beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import TeamTestDialog from '../components/ai-agents/TeamTestDialog.vue'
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

beforeEach(() => {
  mocks.get.mockReset().mockResolvedValue({ data: { items: [] } })
  mocks.post.mockReset()
})

function mountDialog(canStaff = false) {
  return shallowMount(TeamTestDialog, {
    props: { modelValue: false, tenantId: 'tenant-1', team, canStaff },
    global: {
      mocks: { $t: (key: string, params?: Record<string, unknown>) => [key, ...Object.values(params ?? {})].join(' ') },
      stubs: {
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
}

it('routes a message and continues the chat with the chosen agent', async () => {
  const wrapper = mountDialog()
  await wrapper.setProps({ modelValue: true })
  const vm = wrapper.vm as unknown as { message: string, currentAgent: string, reply: boolean, run: () => Promise<void>, result: { agent?: { key: string } } | null }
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
  expect(wrapper.get('[data-testid="test-reply-text"]').text()).toBe('Dạ anh còn nợ...')
})

it('tests as a selected Zalo group and renders the actual tool calls and returned SKUs', async () => {
  const wrapper = mountDialog(true)
  const vm = wrapper.vm as unknown as { message: string, reply: boolean, run: () => Promise<void> }
  mocks.get.mockImplementation((_url, { params }) => Promise.resolve({ data: { items: params.search ? [
    { id: 'zalo-1', type: 'group', name: 'Cửa hàng Việt', customer_codes: ['S007', 'S014'] },
  ] : [] } }))

  await wrapper.setProps({ modelValue: true })
  vm.reply = true
  vm.message = 'Mẫu này có size XL không?'
  await wrapper.vm.$nextTick()
  const picker = wrapper.get('[data-testid="test-context"]')
  await picker.get('input').setValue('Cửa hàng')
  await vi.waitFor(() => expect(picker.find('button').exists()).toBe(true))
  expect(mocks.get).toHaveBeenLastCalledWith('/tenants/tenant-1/ai-agents/test-contexts', expect.objectContaining({ params: { search: 'Cửa hàng' } }))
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
  const wrapper = mountDialog(true)
  const vm = wrapper.vm as unknown as { audience: string, message: string, reply: boolean, run: () => Promise<void> }
  mocks.get.mockResolvedValue({ data: { items: [{ id: 'customer-1', type: 'customer', name: 'Cửa hàng Việt', customer_codes: ['S007'] }] } })

  await wrapper.setProps({ modelValue: true })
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
  mocks.post.mockResolvedValueOnce({ data: { silent: true } })
  await vm.run()
  expect(mocks.post).toHaveBeenLastCalledWith('/tenants/tenant-1/ai-agents/test', {
    team_id: 't1', audience: 'staff', message: 'Cho hỏi mã hàng này', current_agent: '', reply: true, session_id: '',
  })
  wrapper.unmount()
})

it('keeps the routing result when the reply cannot run', async () => {
  const wrapper = mountDialog()
  await wrapper.setProps({ modelValue: true })
  const vm = wrapper.vm as unknown as { message: string, reply: boolean, run: () => Promise<void> }
  mocks.post.mockRejectedValueOnce({ response: { data: {
    error: 'console_flow_not_configured',
    routing: { agent: { id: 'a1', key: 'ban-hang', name: 'ban-hang' }, reason: 'team_default', candidates: [] },
  } } })
  vm.reply = true
  vm.message = 'chào shop'
  await vm.run()
  await flushPromises()
  expect(wrapper.get('[data-testid="test-error"]').text()).toBe('ag_test_err_console_flow_not_configured')
  expect(wrapper.get('[data-testid="test-agent"]').text()).toBe('ban-hang')
})

it('opts a reply into native budget feedback and shows its measurements', async () => {
  const wrapper = mountDialog()
  await wrapper.setProps({ modelValue: true })
  const vm = wrapper.vm as unknown as { message: string, reply: boolean, run: () => Promise<void> }
  vm.reply = true
  vm.message = 'đổi trả thế nào?'
  await wrapper.vm.$nextTick()
  expect(wrapper.find('[data-testid="test-budget-feedback"]').exists()).toBe(false)
  await wrapper.setProps({
    team: { ...team, members: [{ ...agent('a1', 'ban-hang'), runtime: 'native', tools: ['search_knowledge'] }] },
  })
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
