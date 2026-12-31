// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import AgentModelFields from '../components/ai-agents/AgentModelFields.vue'
import NativeMoveCard from '../components/ai-agents/NativeMoveCard.vue'

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('../composables/aiModelCatalog', () => ({
  ensureModelCatalog: vi.fn(), isAIProvider: () => true, isModelCatalogLoading: () => false, modelOptionsFor: () => [],
}))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string, params?: Record<string, unknown>) => params ? `${key}:${JSON.stringify(params)}` : key }),
}))

const URL = '/tenants/t1/ai-agents/native-move'
const row = (over: Record<string, unknown> = {}) => ({
  id: 'a1', key: 'khach', name: 'Trợ lý khách hàng', audience: 'customer', kind: '', is_active: true,
  flow_model: 'gpt-5.4', provider: 'openai', model: 'gpt-5.4', same_model: true, blockers: [], ...over,
})
const VBtn = { props: ['disabled', 'loading'], template: `<button type="button" :disabled="disabled || loading"><slot /></button>` }

async function open(agents: ReturnType<typeof row>[], native_available = true) {
  mocks.get.mockResolvedValue({ data: { agents: structuredClone(agents), native_available } })
  const wrapper = mount(NativeMoveCard, {
    props: { tenantId: 't1', count: agents.length, version: 0 },
    global: { stubs: { VBtn, AgentModelFields: true } },
  })
  await flushPromises()
  return wrapper
}
type Wrapper = Awaited<ReturnType<typeof open>>
const at = (wrapper: Wrapper, id: string) => wrapper.get<HTMLButtonElement>(`[data-testid="native-move-${id}"]`)
const has = (wrapper: Wrapper, id: string) => wrapper.find(`[data-testid="native-move-${id}"]`).exists()
const chooseModel = async (wrapper: Wrapper, index: number, model: string) => {
  wrapper.findAllComponents(AgentModelFields)[index]!.vm.$emit('update:model', model)
  await flushPromises()
}

beforeEach(() => {
  mocks.get.mockReset()
  mocks.post.mockReset()
})

describe('Moving agents off Langflow', () => {
  it('moves one agent with the model shown for it', async () => {
    const wrapper = await open([row(), row({ id: 'a2', key: 'noi-bo', name: 'Trợ lý nội bộ', audience: 'staff' })])
    mocks.post.mockResolvedValue({ data: { results: [{ id: 'a1', name: 'Trợ lý khách hàng', ok: true }] } })
    await chooseModel(wrapper, 0, ' gpt-5-mini ')
    await at(wrapper, 'one-khach').trigger('click')
    await flushPromises()
    expect(mocks.post).toHaveBeenCalledExactlyOnceWith(URL, { agents: [{ id: 'a1', provider: 'openai', model: 'gpt-5-mini' }] })
    expect(has(wrapper, 'khach')).toBe(false)
    expect(has(wrapper, 'noi-bo')).toBe(true)
    expect(wrapper.emitted('moved')).toHaveLength(1)
    expect(wrapper.emitted('notify')).toEqual([['nm_moved:{"n":1}', 'success']])
  })

  it('moves every agent that is ready, and says why one was refused', async () => {
    const wrapper = await open([row(), row({ id: 'a2', key: 'noi-bo', name: 'Nội bộ' }), row({ id: 'a3', key: 'trong', name: 'Trống', blockers: ['prompt'] })])
    mocks.post.mockResolvedValue({ data: { results: [
      { id: 'a1', name: 'Trợ lý khách hàng', ok: true, warning: 'browser_grant' },
      { id: 'a2', name: 'Nội bộ', ok: false, error: 'quota' },
    ] } })
    expect(at(wrapper, 'all').text()).toBe('nm_move_all:{"n":2}')
    await at(wrapper, 'all').trigger('click')
    await flushPromises()
    expect(mocks.post.mock.calls[0]![1].agents.map((a: { id: string }) => a.id)).toEqual(['a1', 'a2'])
    expect(at(wrapper, 'problem-noi-bo').text()).toBe('nm_err_quota')
    expect(at(wrapper, 'problem-noi-bo').attributes('role')).toBe('alert')
    expect(wrapper.emitted('notify')!.map(([text]) => text)).toEqual(['nm_some_failed:{"ok":1,"n":2}', 'nm_browser_grant:{"names":"Trợ lý khách hàng"}'])
  })

  it('opens an agent without a prompt instead of moving it', async () => {
    const wrapper = await open([row({ blockers: ['prompt'] })])
    expect(at(wrapper, 'problem-khach').text()).toBe('nm_err_prompt')
    expect(has(wrapper, 'one-khach')).toBe(false)
    await at(wrapper, 'open-khach').trigger('click')
    expect(wrapper.emitted('open')).toEqual([['a1']])
  })

  it('waits for browser tasks, and looks again when asked', async () => {
    const wrapper = await open([row({ blockers: ['browser_tasks'] })])
    expect(at(wrapper, 'problem-khach').text()).toBe('nm_err_browser_tasks')
    mocks.get.mockResolvedValue({ data: { agents: [row()], native_available: true } })
    await at(wrapper, 'again-khach').trigger('click')
    await flushPromises()
    expect(at(wrapper, 'one-khach').element.disabled).toBe(false)
  })

  it('lets another model replace one that has no key', async () => {
    const wrapper = await open([row({ blockers: ['key'] })])
    expect(at(wrapper, 'one-khach').element.disabled).toBe(true)
    expect(at(wrapper, 'problem-khach').text()).toBe('nm_err_key')
    await chooseModel(wrapper, 0, 'khac')
    expect(at(wrapper, 'one-khach').element.disabled).toBe(false)
    expect(has(wrapper, 'problem-khach')).toBe(false)
  })

  it('keeps a chosen model when the page changed elsewhere', async () => {
    const wrapper = await open([row(), row({ id: 'a2', key: 'noi-bo' })])
    await chooseModel(wrapper, 1, 'cua-toi')
    await wrapper.setProps({ version: 1 })
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledTimes(2)
    expect(wrapper.findAllComponents(AgentModelFields).map(field => field.props('model'))).toEqual(['gpt-5.4', 'cua-toi'])
  })

  it('changes nothing when the request fails', async () => {
    const wrapper = await open([row()])
    mocks.post.mockRejectedValue(new Error('offline'))
    await at(wrapper, 'one-khach').trigger('click')
    await flushPromises()
    expect(has(wrapper, 'khach')).toBe(true)
    expect(at(wrapper, 'one-khach').element.disabled).toBe(false)
    expect(wrapper.emitted('moved')).toBeUndefined()
    expect(wrapper.emitted('notify')).toEqual([['nm_failed', 'error']])
  })

  it('says when the list cannot be read, and when the server is too old', async () => {
    mocks.get.mockRejectedValue(new Error('offline'))
    const wrapper = mount(NativeMoveCard, { props: { tenantId: 't1', count: 2, version: 0 }, global: { stubs: { VBtn, AgentModelFields: true } } })
    await flushPromises()
    expect(at(wrapper, 'error').text()).toContain('nm_load_failed')
    const old = await open([row()], false)
    expect(old.text()).toContain('ag_runtime_native_missing')
    expect(at(old, 'one-khach').element.disabled).toBe(true)
  })

  it('tells that staff agents take tasks once moved, only when there are some', async () => {
    expect((await open([row()])).text()).not.toContain('nm_tasks')
    expect((await open([row({ audience: 'staff' })])).text()).toContain('nm_tasks')
  })
})
