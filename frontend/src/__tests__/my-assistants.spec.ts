// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, shallowMount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import MyAssistants from '../views/MyAssistants.vue'
import AssistantDialog from '../components/my-assistants/AssistantDialog.vue'
import ConfirmZaloDialog from '../components/my-assistants/ConfirmZaloDialog.vue'
import AgentTasksPanel from '../components/agent-tasks/AgentTasksPanel.vue'
import { useAuthStore } from '../stores/auth'
import { currentWork, type Assistant, type AssistantOptions, type AssistantWork } from '../components/my-assistants/types'

const mocks = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  put: vi.fn(),
  del: vi.fn(),
  live: vi.fn(),
  catalog: vi.fn(),
  replace: vi.fn(),
  route: { name: 'my-assistants', params: { tenantId: 'tenant-1' }, query: {} as Record<string, string>, path: '/tenant-1/my-assistants' },
}))

vi.mock('../api', () => ({ default: { get: mocks.get, post: mocks.post, put: mocks.put, delete: mocks.del } }))
vi.mock('../composables/useTenantEvents', () => ({ useTenantEventRefresh: mocks.live }))
vi.mock('../composables/aiModelCatalog', async original => ({ ...await original<object>(), ensureModelCatalog: mocks.catalog }))
vi.mock('vue-router', () => ({
  useRoute: () => mocks.route,
  useRouter: () => ({ replace: mocks.replace }),
  createRouter: vi.fn(),
  createWebHistory: vi.fn(),
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key, te: () => false, locale: { value: 'vi' } }) }))
vi.mock('vuetify', () => ({ useDisplay: () => ({ xs: { value: false } }) }))

const global = { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true }

function assistant(overrides: Partial<Assistant> = {}): Assistant {
  return {
    id: 'a1', name: 'Mai tồn kho', description: 'Tra tồn', system_prompt: 'Bạn lo tồn kho.', tools: ['inventory_by_sku'], knowledge_tags: [],
    provider: 'openai', model: 'model-a', budget_usd: 0, delegates: [], is_active: true, ...overrides,
  }
}
function options(overrides: Partial<AssistantOptions> = {}): AssistantOptions {
  return {
    tools: [
      { name: 'search_knowledge', group: 'knowledge', writes: false, needs: [] },
      { name: 'inventory_by_sku', group: 'products', writes: false, needs: [] },
      { name: 'lookup_order', group: 'orders', writes: false, needs: ['orders'] },
    ],
    providers: [{ provider: 'openai', default_model: 'model-a' }, { provider: 'gemini', default_model: 'model-b' }],
    enabled: true,
    limits: { agents: 3, open_tasks: 2, budget_usd: 1, max_budget_usd: 5 },
    ...overrides,
  }
}
const base = '/tenants/tenant-1/my-assistants'

beforeEach(() => {
  vi.clearAllMocks()
  setActivePinia(createPinia())
  useAuthStore().tenantPerms = { role: 'member', permissions: { personal_assistants: 'rw' } } as never
})

describe('currentWork', () => {
  it('shows what waits for the person before what runs or waits', () => {
    const at = (task_id: string, status: AssistantWork['status'], assistant_id = 'a1') => ({ assistant_id, task_id, root_id: task_id, title: task_id, status })
    const work = [at('q', 'queued'), at('r', 'running'), at('w', 'waiting_human'), at('other', 'waiting_human', 'a2')]
    expect(currentWork(work, 'a1')?.task_id).toBe('w')
    expect(currentWork(work, 'a3')).toBeUndefined()
  })
})

describe('MyAssistants', () => {
  function serve(list: Assistant[], work: AssistantWork[] = [], opts = options()) {
    mocks.get.mockImplementation(async (url: string) => ({ data: url === base ? { assistants: list, work } : opts }))
  }

  it('shows each assistant with its work and opens the task', async () => {
    serve([assistant({ delegates: ['a2'] }), assistant({ id: 'a2', name: 'Lan', is_active: false })],
      [{ assistant_id: 'a1', task_id: 'child', root_id: 'root', title: 'Tra kho', status: 'running' }])
    const wrapper = shallowMount(MyAssistants, { global })
    await flushPromises()
    expect(wrapper.find('[data-testid="assistant-a1"]').text()).toContain('Mai tồn kho')
    expect(wrapper.find('[data-testid="assistant-work-a1"]').text()).toContain('Tra kho')
    expect(wrapper.find('[data-testid="assistant-a2"]').text()).toContain('ma_paused')
    // One that is off takes no work.
    expect(wrapper.find('[data-testid="assistant-give-a2"]').attributes('disabled')).toBe('true')
    expect(wrapper.find('[data-testid="assistant-give-a1"]').attributes('disabled')).toBe('false')
    expect(wrapper.findComponent(AgentTasksPanel).props()).toMatchObject({ mine: true, canEdit: true })
  })

  it('follows the work through the task list, on one stream', async () => {
    serve([assistant()])
    const wrapper = shallowMount(MyAssistants, { global })
    await flushPromises()
    expect(mocks.live).not.toHaveBeenCalled()
    serve([assistant()], [{ assistant_id: 'a1', task_id: 'root', root_id: 'root', title: 'Tra kho', status: 'running' }])
    wrapper.findComponent(AgentTasksPanel).vm.$emit('live')
    await flushPromises()
    expect(wrapper.find('[data-testid="assistant-work-a1"]').text()).toContain('Tra kho')
  })

  it('invites to make the first one, and stops at the limit', async () => {
    serve([])
    const empty = shallowMount(MyAssistants, { global })
    await flushPromises()
    expect(empty.find('[data-testid="assistants-empty"]').exists()).toBe(true)
    // Work given before stays in reach.
    expect(empty.findComponent(AgentTasksPanel).exists()).toBe(true)

    serve(['a1', 'a2', 'a3'].map(id => assistant({ id })), [], options({ enabled: false }))
    const full = shallowMount(MyAssistants, { global })
    await flushPromises()
    expect(full.find('[data-testid="assistant-create"]').attributes('disabled')).toBe('true')
    expect(full.find('[data-testid="assistants-off"]').exists()).toBe(true)
    expect(full.find('[data-testid="assistant-give-a1"]').attributes('disabled')).toBe('true')
  })

  it('only shows them to a person without the edit grant', async () => {
    useAuthStore().tenantPerms = { role: 'member', permissions: { personal_assistants: 'r' } } as never
    serve([assistant()])
    const wrapper = shallowMount(MyAssistants, { global })
    await flushPromises()
    for (const id of ['assistant-create', 'assistant-give-a1', 'assistant-menu-a1']) expect(wrapper.find(`[data-testid="${id}"]`).exists()).toBe(false)
    expect(wrapper.findComponent(AgentTasksPanel).props('canEdit')).toBe(false)
  })

  it('deletes one after asking', async () => {
    serve([assistant()])
    mocks.del.mockResolvedValue({ data: {} })
    const wrapper = shallowMount(MyAssistants, { global })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.removing = assistant()
    serve([])
    await vm.remove()
    await flushPromises()
    expect(mocks.del).toHaveBeenCalledWith(`${base}/a1`)
    expect(vm.assistants).toEqual([])
    expect(vm.removing).toBeNull()
  })
})

describe('AssistantDialog', () => {
  function open(extra: Partial<{ assistant: Assistant | null, all: Assistant[], options: AssistantOptions }> = {}) {
    const wrapper = mount(AssistantDialog, {
      props: { modelValue: true, tenantId: 'tenant-1', assistant: null, all: [], options: options(), ...extra }, global, shallow: true,
    })
    return { wrapper, vm: wrapper.vm as any }
  }

  it("makes one with the person's own prompt, tools, model, budget and team", async () => {
    mocks.post.mockResolvedValue({ data: assistant({ id: 'new' }) })
    const { wrapper, vm } = open({ all: [assistant()] })
    expect(vm.ready).toBe(false)
    expect(vm.form).toMatchObject({ provider: 'openai', model: 'model-a' })
    Object.assign(vm.form, { name: 'Điều phối', system_prompt: 'Chia việc.' })
    vm.setTool('search_knowledge', true)
    vm.form.provider = 'gemini'
    vm.pickProvider('gemini')
    vm.form.budget_usd = 2
    vm.form.delegates = ['a1']
    expect(vm.mates).toEqual([{ title: 'Mai tồn kho', value: 'a1' }])
    await vm.save()
    expect(mocks.post).toHaveBeenCalledWith(base, expect.objectContaining({
      name: 'Điều phối', system_prompt: 'Chia việc.', tools: ['search_knowledge'], provider: 'gemini', model: 'model-b', budget_usd: 2, delegates: ['a1'], is_active: true,
    }))
    expect(wrapper.emitted('saved')?.[0]).toEqual([assistant({ id: 'new' })])
    expect(wrapper.emitted('update:modelValue')?.[0]).toEqual([false])
  })

  it('locks a tool the person has no right to, unless it is already ticked', async () => {
    const { wrapper } = open()
    expect(wrapper.find('[data-testid="assistant-tool-lookup_order"]').attributes('disabled')).toBe('true')
    expect(wrapper.find('[data-testid="assistant-tool-inventory_by_sku"]').attributes('disabled')).toBe('false')
    const ticked = open({ assistant: assistant({ tools: ['lookup_order'] }) })
    expect(ticked.wrapper.find('[data-testid="assistant-tool-lookup_order"]').attributes('disabled')).toBe('false')
  })

  it('edits a copy, never itself as a teammate, and shows which field was refused', async () => {
    const own = assistant()
    const { wrapper, vm } = open({ assistant: own, all: [own, assistant({ id: 'a2', name: 'Lan' })] })
    vm.setTool('search_knowledge', true)
    expect(own.tools).toEqual(['inventory_by_sku'])
    expect(vm.mates.map((m: { value: string }) => m.value)).toEqual(['a2'])
    mocks.put.mockRejectedValueOnce({ response: { status: 400, data: { error: 'invalid_agent', field: 'name', message: 'Tên đã có' } } })
    await vm.save()
    expect(mocks.put).toHaveBeenCalledWith(`${base}/a1`, expect.objectContaining({ tools: ['inventory_by_sku', 'search_knowledge'] }))
    expect(vm.errors).toEqual({ name: 'Tên đã có' })
    expect(wrapper.emitted('saved')).toBeUndefined()
  })

  it('holds the cost under the company cap and keeps a provider that lost its key', async () => {
    const { vm } = open({ assistant: assistant({ provider: 'claude', budget_usd: 6 }) })
    expect(vm.ready).toBe(false)
    vm.form.budget_usd = 5
    expect(vm.ready).toBe(true)
    expect(vm.providerItems.map((p: { value: string }) => p.value).sort()).toEqual(['claude', 'gemini', 'openai'])
  })
})

describe('ConfirmZaloDialog', () => {
  const link = `${base}/chats/chat-1`
  const chat = { id: 'chat-1', channel: 'Zalo OA', confirmed_at: null }
  function open() {
    return shallowMount(ConfirmZaloDialog, { props: { tenantId: 'tenant-1', chatId: 'chat-1' }, global })
  }

  it('confirms only when the person says the account is theirs', async () => {
    mocks.get.mockResolvedValue({ data: chat })
    mocks.post.mockResolvedValue({ data: { ...chat, confirmed_at: '2026-12-24T00:00:00Z' } })
    const wrapper = open()
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith(link)
    expect(mocks.post).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('ma_zalo_warn')
    await wrapper.find('[data-testid="zalo-confirm"]').trigger('click')
    await flushPromises()
    expect(mocks.post).toHaveBeenCalledWith(`${link}/confirm`)
    expect(wrapper.find('[data-testid="zalo-confirmed"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="zalo-confirm"]').exists()).toBe(false)
  })

  it('says to sign in with the right account when the link is not theirs', async () => {
    mocks.get.mockRejectedValue({ response: { status: 404 } })
    const wrapper = open()
    await flushPromises()
    expect(wrapper.find('[data-testid="zalo-error"]').text()).toBe('ma_zalo_not_found')
    expect(wrapper.find('[data-testid="zalo-confirm"]').exists()).toBe(false)
  })

  it('opens from the link and drops it from the address on close', async () => {
    mocks.route.query = { zalo: 'chat-1' }
    mocks.get.mockImplementation(async (url: string) => ({ data: url === link ? chat : url === base ? { assistants: [], work: [] } : options() }))
    const wrapper = shallowMount(MyAssistants, { global })
    await flushPromises()
    const dialog = wrapper.findComponent(ConfirmZaloDialog)
    expect(dialog.props('chatId')).toBe('chat-1')
    dialog.vm.$emit('close')
    expect(mocks.replace).toHaveBeenCalledWith({ query: { zalo: undefined } })
    mocks.route.query = {}
  })
})
