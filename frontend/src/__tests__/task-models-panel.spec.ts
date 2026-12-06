// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { reactive } from 'vue'
import TaskModelsPanel from '../components/ai-agents/TaskModelsPanel.vue'
import { parseProviderCredentials, resetAIModelCatalog } from '../composables/aiModelCatalog'

const mocks = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string, params?: Record<string, unknown>) => params ? `${key}:${JSON.stringify(params)}` : key }),
}))

const taskResponse = {
  default_provider: 'claude',
  default_model: 'claude-sonnet-4-6',
  tasks: [
    { key: 'message_intent', label: 'Phân loại ý định tin nhắn', group: 'Chatbot', capability: 'text', provider: '', model: '', fallbacks: [] as { provider: string; model: string }[] },
    { key: 'image_reader', label: 'Đọc ảnh khách gửi', group: 'Chatbot', capability: 'vision', provider: 'openai', model: 'gpt-5-mini', fallbacks: [] as { provider: string; model: string }[] },
    { key: 'cloudify_order_approval', label: 'Nhận diện duyệt đơn Cloudify', group: 'ERP', capability: 'text', provider: '', model: '', fallbacks: [] as { provider: string; model: string }[] },
  ],
}

const savedSettings = {
  ai_provider: 'claude',
  ai_model: 'claude-sonnet-4-6',
  ai_api_key_claude: '••••',
  ai_api_key_openai: '••••',
  ai_base_url_openai: 'https://proxy.example.com/v1',
}

function routeGet(overrides: Record<string, unknown> = {}) {
  return async (url: string) => {
    const table: Record<string, unknown> = {
      '/tenants/tenant-1/settings': { settings: savedSettings },
      '/tenants/tenant-1/settings/ai/tasks': structuredClone(taskResponse),
      '/tenants/tenant-1/settings/ai/flows': { flows: {} },
      ...overrides,
    }
    const value = table[url]
    if (value instanceof Error) throw value
    if (value && typeof value === 'object' && 'throw' in value) throw (value as { throw: unknown }).throw
    return { data: value ?? {} }
  }
}

const agents = [
  { id: 'a1', key: 'khach', name: 'Trợ lý khách hàng', description: '', audience: 'customer', runtime: 'langflow', langflow_flow_id: '', provider: '', model: '', tools: [], knowledge_tags: [], options: {}, is_active: true },
  { id: 'a2', key: 'cong-no', name: 'Bot công nợ', description: '', audience: 'staff', runtime: 'native', langflow_flow_id: '', provider: '9router', model: 'cx/gpt-5.6-luna', tools: [], knowledge_tags: [], options: {}, is_active: true },
  { id: 'a3', key: 'rieng', name: 'Agent flow riêng', description: '', audience: 'all', runtime: 'langflow', langflow_flow_id: 'flow-xyz', provider: '', model: '', tools: [], knowledge_tags: [], options: {}, is_active: false },
]

async function mountPanel(props: Record<string, unknown> = {}) {
  const wrapper = shallowMount(TaskModelsPanel, {
    props: { tenantId: 'tenant-1', canEdit: true, agents: [], ...props },
    global: {
      stubs: Object.fromEntries([
        'VAlert', 'VAutocomplete', 'VBtn', 'VCard', 'VChip', 'VCol', 'VCombobox', 'VDivider', 'VIcon',
        'VProgressLinear', 'VRow', 'VSelect', 'VTable', 'RouterLink',
      ].map(name => [name, true])),
      mocks: { $t: (key: string) => key },
      renderStubDefaultSlot: true,
    },
  })
  await flushPromises()
  return wrapper
}

describe('Task models panel (Agents AI)', () => {
  beforeEach(() => {
    resetAIModelCatalog()
    mocks.get.mockReset().mockImplementation(routeGet())
    mocks.put.mockReset().mockResolvedValue({ data: structuredClone(taskResponse) })
    mocks.post.mockReset().mockResolvedValue({ data: {} })
  })

  it('splits chatbot tasks from other business tasks', async () => {
    const wrapper = await mountPanel()
    const vm = wrapper.vm as any
    expect(vm.taskSections.map((s: any) => [s.id, s.groups.map((g: any) => g.name)])).toEqual([
      ['chatbot', ['Chatbot']],
      ['other', ['ERP']],
    ])
    expect(wrapper.find('[data-testid="tm-group-Chatbot"]').text()).toContain('Đọc ảnh khách gửi')
    expect(wrapper.find('[data-testid="tm-group-ERP"]').text()).toContain('Nhận diện duyệt đơn Cloudify')
    expect(wrapper.find('[data-testid="tm-section-other"]').exists()).toBe(true)
    wrapper.unmount()
  })

  it('loads the inline priorities and keeps a draft when credentials change the default', async () => {
    let response = structuredClone(taskResponse)
    const route = routeGet()
    mocks.get.mockImplementation(async (url: string) => url === '/tenants/tenant-1/settings/ai/tasks'
      ? { data: structuredClone(response) }
      : route(url))
    const credentials = reactive(parseProviderCredentials(savedSettings))
    const wrapper = await mountPanel({ tasksOnly: true, credentials })
    const vm = wrapper.vm as any
    const inheritedTask = vm.taskAISettings[0]
    vm.addTaskFallback(inheritedTask)
    await flushPromises()
    expect(wrapper.find('[data-testid="ai-task-message_intent-priority-2"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="tm-default"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="ai-flow-model-settings"]').exists()).toBe(false)
    const urls = mocks.get.mock.calls.map(([url]) => url)
    expect(urls.filter(url => url !== '/tenants/tenant-1/settings/ai/models')).toEqual(['/tenants/tenant-1/settings/ai/tasks'])
    // Live model lists only for the providers whose key is saved (Claude, OpenAI).
    expect(mocks.get.mock.calls.filter(([url]) => url === '/tenants/tenant-1/settings/ai/models').map(([, config]) => config.params.provider).sort())
      .toEqual(['claude', 'openai'])

    response = { ...response, default_provider: 'gemini', default_model: 'gemini-2.5-flash' }
    credentials.defaultProvider = 'gemini'
    credentials.defaultModel = 'gemini-2.5-flash'
    await flushPromises()

    expect(mocks.get.mock.calls.filter(([url]) => url === '/tenants/tenant-1/settings/ai/tasks')).toHaveLength(2)
    expect(inheritedTask.fallbacks).toEqual([{ provider: 'gemini', model: 'gemini-2.5-flash' }])
    expect(wrapper.find('[data-testid="ai-task-message_intent-duplicate-provider"]').exists()).toBe(true)
    wrapper.unmount()
  })

  it('uses the task API default model when a legacy provider has no explicit model', async () => {
    mocks.get.mockImplementation(routeGet({ '/tenants/tenant-1/settings/ai/tasks': {
      ...taskResponse, default_provider: 'openai', default_model: 'gpt-5-mini',
    } }))
    const credentials = reactive(parseProviderCredentials({}))
    const wrapper = await mountPanel({ tasksOnly: true, credentials })
    Object.assign(credentials, parseProviderCredentials({ ai_provider: 'openai' }))
    await flushPromises()
    expect((wrapper.vm as any).defaultSaved).toMatchObject({ provider: 'openai', model: 'gpt-5-mini' })
    wrapper.unmount()
  })

  it('re-reads a same-provider model change without replacing local drafts', async () => {
    let response = {
      ...structuredClone(taskResponse),
      default_provider: 'openrouter',
      default_model: 'openrouter/free',
    }
    const route = routeGet()
    mocks.get.mockImplementation(async (url: string) => url === '/tenants/tenant-1/settings/ai/tasks'
      ? { data: structuredClone(response) }
      : route(url))
    const credentials = reactive(parseProviderCredentials({
      ai_provider: 'openrouter',
      ai_model: 'openrouter/free',
      ai_api_key_openrouter: '••••',
    }))
    const wrapper = await mountPanel({ tasksOnly: true, credentials })
    const vm = wrapper.vm as any
    vm.defaultDraft.model = 'local-unsaved-model'
    vm.selectTaskProvider(vm.taskAISettings[0], 'gemini')

    response = { ...response, default_model: 'anthropic/claude-sonnet-4.6' }
    credentials.defaultModel = 'anthropic/claude-sonnet-4.6'
    await flushPromises()

    expect(mocks.get.mock.calls.filter(([url]) => url.endsWith('/settings/ai/tasks'))).toHaveLength(2)
    expect(vm.defaultSaved).toEqual({ provider: 'openrouter', model: 'anthropic/claude-sonnet-4.6' })
    expect(vm.defaultDraft).toEqual({ provider: 'openrouter', model: 'local-unsaved-model' })
    expect(vm.taskAISettings[0]).toEqual(expect.objectContaining({
      provider: 'gemini',
      model: 'gemini-2.5-flash',
    }))
    wrapper.unmount()
  })

  it('does not let an older full task load overwrite a newer default refresh', async () => {
    const credentials = reactive(parseProviderCredentials(savedSettings))
    const wrapper = await mountPanel({ tasksOnly: true, credentials })
    const vm = wrapper.vm as any
    let completeOlderLoad!: (response: { data: typeof taskResponse }) => void
    mocks.get.mockImplementationOnce(() => new Promise(resolve => { completeOlderLoad = resolve }))
      .mockResolvedValueOnce({ data: {
        ...structuredClone(taskResponse),
        default_provider: 'openai',
        default_model: 'gpt-5.4-mini',
      } })

    const olderLoad = vm.loadTaskAISettings()
    credentials.defaultProvider = 'openai'
    credentials.defaultModel = 'gpt-5.4-mini'
    await flushPromises()
    completeOlderLoad({ data: structuredClone(taskResponse) })
    await olderLoad

    expect(vm.defaultSaved).toEqual({ provider: 'openai', model: 'gpt-5.4-mini' })
    wrapper.unmount()
  })

  it('shows a safe default hint after refresh failure and recovers on reload', async () => {
    const credentials = reactive(parseProviderCredentials(savedSettings))
    const wrapper = await mountPanel({ tasksOnly: true, credentials })
    mocks.get.mockRejectedValueOnce(new Error('temporary failure'))

    credentials.defaultModel = 'claude-new-model'
    await flushPromises()

    expect(wrapper.get('[data-testid="ai-task-settings-error"]').text()).toContain('tm_tasks_load_failed')
    const inheritedModel = wrapper.get('[data-testid="ai-task-message_intent-priority-1"] v-combobox-stub')
    expect(inheritedModel.attributes('hint')).toBe('tm_use_default')
    expect(inheritedModel.attributes('placeholder')).toBe('tm_use_default')

    mocks.get.mockResolvedValueOnce({ data: {
      ...structuredClone(taskResponse),
      default_model: 'claude-new-model',
    } })
    await (wrapper.vm as any).loadTaskAISettings()
    await flushPromises()

    expect(wrapper.find('[data-testid="ai-task-settings-error"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('saves per-task provider and model overrides', async () => {
    const wrapper = await mountPanel()
    const vm = wrapper.vm as any
    vm.selectTaskProvider(vm.taskAISettings[0], 'gemini')
    expect(vm.taskAISettings[0].model).toBe('gemini-2.5-flash')
    await vm.saveTaskAISettings()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai/tasks', {
      tasks: [{ key: 'message_intent', provider: 'gemini', model: 'gemini-2.5-flash', fallbacks: [] }],
    })
    wrapper.unmount()
  })

  it('clears both override fields when a task returns to the default model', async () => {
    const wrapper = await mountPanel()
    const vm = wrapper.vm as any
    vm.selectTaskProvider(vm.taskAISettings[1], '')
    expect(vm.taskAISettings[1]).toEqual(expect.objectContaining({ provider: '', model: '' }))
    await vm.saveTaskAISettings()
    expect(mocks.put.mock.calls.at(-1)?.[1].tasks[0]).toEqual({ key: 'image_reader', provider: '', model: '', fallbacks: [] })
    wrapper.unmount()
  })

  it('adds, reorders, and saves fallback providers in priority order', async () => {
    const response = structuredClone(taskResponse)
    response.tasks[1].fallbacks = [
      { provider: 'openrouter', model: 'openrouter/free' },
      { provider: 'gemini', model: 'gemini-2.5-flash' },
    ]
    mocks.get.mockImplementation(routeGet({ '/tenants/tenant-1/settings/ai/tasks': response }))
    const wrapper = await mountPanel()
    const vm = wrapper.vm as any
    const task = vm.taskAISettings[1]

    expect(task.fallbacks.map((choice: any) => choice.provider)).toEqual(['openrouter', 'gemini'])
    expect(wrapper.findAll('[data-testid^="ai-task-image_reader-priority-"]')).toHaveLength(3)

    vm.moveTaskPriority(task, 1, 0)
    expect(task.provider).toBe('openrouter')
    expect(task.fallbacks.map((choice: any) => choice.provider)).toEqual(['openai', 'gemini'])
    await vm.saveTaskAISettings()

    expect(mocks.put.mock.calls.at(-1)?.[1].tasks).toEqual([{
      key: 'image_reader',
      provider: 'openrouter',
      model: 'openrouter/free',
      fallbacks: [
        { provider: 'openai', model: 'gpt-5-mini' },
        { provider: 'gemini', model: 'gemini-2.5-flash' },
      ],
    }])
    wrapper.unmount()
  })

  it('reorders explicit providers through DOM drag events', async () => {
    const response = structuredClone(taskResponse)
    response.tasks[1].fallbacks = [
      { provider: 'openrouter', model: 'openrouter/free' },
      { provider: 'gemini', model: 'gemini-2.5-flash' },
    ]
    mocks.get.mockImplementation(routeGet({ '/tenants/tenant-1/settings/ai/tasks': response }))
    const wrapper = await mountPanel()
    const dataTransfer = {
      effectAllowed: 'none',
      dropEffect: 'none',
      setData: vi.fn(),
      getData: vi.fn(),
    }

    const fallback = wrapper.get('[data-testid="ai-task-image_reader-priority-2"] .task-priority-handle')
    await fallback.trigger('dragstart', { dataTransfer })
    const primary = wrapper.get('[data-testid="ai-task-image_reader-priority-1"]')
    await primary.trigger('dragover', { dataTransfer })
    await primary.trigger('drop', { dataTransfer })

    const task = (wrapper.vm as any).taskAISettings[1]
    expect(dataTransfer.setData).toHaveBeenCalledWith('text/plain', 'image_reader:1')
    expect(task.provider).toBe('openrouter')
    expect(task.fallbacks.map((choice: any) => choice.provider)).toEqual(['openai', 'gemini'])
    wrapper.unmount()
  })

  it('keeps an inherited default at priority one and supports explicit fallback controls', async () => {
    const wrapper = await mountPanel()
    const vm = wrapper.vm as any
    const task = vm.taskAISettings[0]

    vm.addTaskFallback(task)
    expect(task.fallbacks).toEqual([{ provider: 'gemini', model: 'gemini-2.5-flash' }])
    expect(vm.moveTaskPriority(task, 1, 0)).toBeUndefined()
    expect(task.provider).toBe('')
    vm.selectPriorityProvider(task, 1, 'openrouter')
    expect(task.fallbacks[0]).toEqual({ provider: 'openrouter', model: 'openrouter/free' })
    vm.removeTaskFallback(task, 0)
    expect(task.fallbacks).toEqual([])
    wrapper.unmount()
  })

  it('blocks inheriting a provider already used as fallback and marks duplicates after a default change', async () => {
    const response = structuredClone(taskResponse)
    response.tasks[1].fallbacks = [{ provider: 'claude', model: 'claude-sonnet-4-6' }]
    response.tasks[0].fallbacks = [{ provider: 'openai', model: 'gpt-5-mini' }]
    mocks.get.mockImplementation(routeGet({ '/tenants/tenant-1/settings/ai/tasks': response }))
    mocks.put.mockResolvedValue({ data: { message: 'saved' } })
    const wrapper = await mountPanel()
    const vm = wrapper.vm as any

    vm.selectTaskProvider(vm.taskAISettings[1], '')
    expect(vm.taskAISettings[1].provider).toBe('openai')

    vm.selectDefaultProvider('openai')
    vm.defaultDraft.model = 'gpt-5-mini'
    await vm.saveDefault()
    await flushPromises()
    expect(wrapper.find('[data-testid="ai-task-message_intent-duplicate-provider"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="save-ai-task-settings"]').attributes('disabled')).toBeDefined()
    wrapper.unmount()
  })

  it('loads fallback catalogs after task settings recover', async () => {
    mocks.get.mockImplementation(routeGet({
      '/tenants/tenant-1/settings/ai/tasks': { throw: { response: { data: { error: 'temporary error' } } } },
    }))
    const wrapper = await mountPanel()
    const recovered = structuredClone(taskResponse)
    recovered.tasks[0].fallbacks = [{ provider: 'openrouter', model: 'openrouter/free' }]
    mocks.get.mockImplementation(routeGet({
      '/tenants/tenant-1/settings/ai/tasks': recovered,
      '/tenants/tenant-1/settings/ai/openrouter-models': { models: [] },
    }))

    await (wrapper.vm as any).loadTaskAISettings()
    await flushPromises()
    expect(mocks.get.mock.calls.some(([url]) => url.endsWith('/settings/ai/openrouter-models'))).toBe(true)
    wrapper.unmount()
  })

  it('saves the default model without resubmitting provider credentials', async () => {
    mocks.put.mockResolvedValue({ data: { message: 'saved' } })
    const wrapper = await mountPanel()
    const vm = wrapper.vm as any
    expect(vm.defaultDraft).toEqual({ provider: 'claude', model: 'claude-sonnet-4-6' })
    vm.selectDefaultProvider('openai')
    vm.defaultDraft.model = 'gpt-5-mini'
    await vm.saveDefault()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai', {
      provider: 'openai', model: 'gpt-5-mini', model_only: true,
    })
    expect(vm.defaultSaved).toEqual({ provider: 'openai', model: 'gpt-5-mini' })

    // A provider without a saved key cannot become the default.
    mocks.put.mockClear()
    vm.selectDefaultProvider('gemini')
    await vm.saveDefault()
    expect(mocks.put).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('requires a model for every default provider', async () => {
    const wrapper = await mountPanel()
    const vm = wrapper.vm as any
    vm.defaultDraft.model = ''
    await vm.saveDefault()
    expect(mocks.put).not.toHaveBeenCalled()
    expect(wrapper.get('[data-testid="tm-default-save"]').attributes('disabled')).toBeDefined()
    wrapper.unmount()
  })

  it('preserves an unsaved default model while task overrides are saved', async () => {
    const wrapper = await mountPanel()
    const vm = wrapper.vm as any
    vm.defaultDraft.model = 'claude-local-draft'
    vm.selectTaskProvider(vm.taskAISettings[0], 'gemini')
    await vm.saveTaskAISettings()
    expect(vm.defaultSaved.model).toBe('claude-sonnet-4-6')
    expect(vm.defaultDraft.model).toBe('claude-local-draft')
    wrapper.unmount()
  })

  it('keeps a newly saved default when an older task response finishes later', async () => {
    let completeTaskSave!: (response: { data: typeof taskResponse }) => void
    mocks.put.mockReturnValueOnce(new Promise(resolve => { completeTaskSave = resolve }))
      .mockResolvedValueOnce({ data: { message: 'saved' } })
    const wrapper = await mountPanel()
    const vm = wrapper.vm as any
    vm.selectTaskProvider(vm.taskAISettings[0], 'gemini')
    const taskSave = vm.saveTaskAISettings()
    vm.selectDefaultProvider('openai')
    await vm.saveDefault()
    completeTaskSave({ data: structuredClone(taskResponse) })
    await taskSave
    expect(vm.defaultSaved).toEqual({ provider: 'openai', model: 'gpt-5.4-mini' })
    expect(vm.defaultDraft).toEqual(vm.defaultSaved)
    wrapper.unmount()
  })

  it('ignores a default-model save response after the tenant changes', async () => {
    let completeSave!: (response: { data: { message: string } }) => void
    mocks.put.mockReturnValueOnce(new Promise(resolve => { completeSave = resolve }))
    mocks.get.mockImplementation(routeGet({
      '/tenants/tenant-1/settings/ai/tasks': {
        ...taskResponse, default_provider: 'openai', default_model: 'gpt-5-mini',
      },
      '/tenants/tenant-2/settings/ai/tasks': {
        ...taskResponse, default_provider: 'gemini', default_model: 'gemini-2.5-flash',
      },
    }))
    const credentials = reactive(parseProviderCredentials({
      ai_provider: 'openai',
      ai_model: 'gpt-5-mini',
      ai_api_key_openai: '••••',
    }))
    const wrapper = await mountPanel({ tasksOnly: true, credentials })
    const vm = wrapper.vm as any
    vm.defaultDraft.model = 'gpt-5.4-mini'
    const save = vm.saveDefault()

    await wrapper.setProps({ tenantId: 'tenant-2' })
    await flushPromises()
    completeSave({ data: { message: 'saved' } })
    await save

    expect(vm.defaultSaved).toEqual({ provider: 'gemini', model: 'gemini-2.5-flash' })
    expect(vm.defaultDraft).toEqual(vm.defaultSaved)
    wrapper.unmount()
  })

  it('renders an actionable error when task settings cannot be loaded', async () => {
    mocks.get.mockImplementation(routeGet({
      '/tenants/tenant-1/settings/ai/tasks': { throw: { response: { data: { error: 'Lang cấu hình tác vụ chưa sẵn sàng' } } } },
    }))
    const wrapper = await mountPanel()
    const error = wrapper.get('[data-testid="ai-task-settings-error"]')
    expect(error.text()).toContain('Lang cấu hình tác vụ chưa sẵn sàng')
    expect(error.text()).toContain('tm_reload')
    wrapper.unmount()
  })

  it('syncs the selected provider-model pair to Langflow and reloads the flow', async () => {
    const model = { name: 'gpt-5.4', provider: 'OpenAI' }
    const next = { name: 'gpt-4o-mini', provider: 'OpenAI' }
    const modelView = {
      role: 'internal', flow_id: 'flow-1', name: 'BBI_RAG_Bot_Int',
      model: model.name, provider: model.provider, managed: true,
      options: [model, next], shared_roles: ['internal', 'public'],
    }
    let flowReads = 0
    const base = routeGet()
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/settings/ai/flows')) {
        flowReads++
        const internal = { ...modelView, model: flowReads > 1 ? next.name : model.name }
        return { data: { flows: { internal, public: { ...internal, role: 'public', name: 'BBI_RAG_Bot_Ext' } } } }
      }
      return base(url)
    })
    mocks.put.mockResolvedValue({ data: { updated_roles: ['internal', 'public'] } })
    const wrapper = await mountPanel({ agents })
    const vm = wrapper.vm as any
    expect(wrapper.get('[data-testid="ai-flow-internal"]').text()).toContain('BBI_RAG_Bot_Int')
    vm.flowSelections.internal = next
    await vm.saveFlowAISetting('internal')
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai/flows/internal', {
      provider: next.provider, model: next.name,
    })
    expect(vm.flowSettings.public.model).toBe(next.name)
    expect(flowReads).toBe(2)

    // Agents show their model (native) or the flow they run on (Langflow).
    expect(vm.agentFlowLabel(agents[0])).toBe('BBI_RAG_Bot_Ext')
    expect(vm.agentFlowLabel(agents[2])).toContain('flow-xyz')
    expect(wrapper.get('[data-testid="tm-agent-cong-no"]').text()).toContain('9router / cx/gpt-5.6-luna')
    await wrapper.get('[data-testid="tm-agent-open-cong-no"]').trigger('click')
    expect(wrapper.emitted('open-agent')).toEqual([['a2']])
    wrapper.unmount()
  })

  it('suggests live 9router routes for tasks and filters vision models', async () => {
    const catalog = [
      { id: 'ag/gemini-4-neon', vision: true },
      { id: 'cx/gpt-5.6-luna', vision: true },
      { id: 'ag/claude-sonnet-5-5' },
    ]
    mocks.get.mockImplementation(routeGet({
      '/tenants/tenant-1/settings': { settings: { ...savedSettings, ai_api_key_9router: '••••', ai_base_url_9router: 'https://router.example.com/v1' } },
      '/tenants/tenant-1/settings/ai/9router-models': { models: catalog },
    }))
    const wrapper = await mountPanel()
    const vm = wrapper.vm as any
    vm.selectTaskProvider(vm.taskAISettings[1], '9router')
    await flushPromises()
    expect(vm.modelItems('9router', false).map((o: any) => o.title)).toEqual([
      'Codex', 'cx/gpt-5.6-luna', 'Gemini', 'ag/gemini-4-neon', 'Claude', 'ag/claude-sonnet-5-5',
    ])
    expect(vm.modelItems('9router', true).map((o: any) => o.title)).toEqual([
      'Codex', 'cx/gpt-5.6-luna', 'Gemini', 'ag/gemini-4-neon',
    ])
    // Picking 9router on another task reuses the loaded list.
    vm.selectTaskProvider(vm.taskAISettings[0], '9router')
    await flushPromises()
    expect(mocks.get.mock.calls.filter(([url]) => url.endsWith('/settings/ai/9router-models'))).toHaveLength(1)
    wrapper.unmount()
  })

  it('stays read-only for users without edit rights', async () => {
    const wrapper = await mountPanel({ canEdit: false })
    expect(wrapper.find('[data-testid="save-ai-task-settings"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="tm-default-save"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('uses outlined inputs, top-aligned task rows, and a padded sticky save bar on missing model', async () => {
    const flow = {
      role: 'internal', flow_id: 'flow-1', name: 'BBI_RAG_Bot_Int',
      model: 'gpt-5.4', provider: 'OpenAI', managed: true,
      options: [{ name: 'gpt-5.4', provider: 'OpenAI' }], shared_roles: [],
    }
    mocks.get.mockImplementation(routeGet({
      '/tenants/tenant-1/settings/ai/flows': { flows: { internal: flow } },
    }))
    const wrapper = await mountPanel()
    const vm = wrapper.vm as any

    expect(wrapper.get('[data-testid="tm-default-model"]').attributes('variant')).toBe('outlined')
    expect(wrapper.get('[data-testid="ai-flow-internal"] v-autocomplete-stub').attributes('variant')).toBe('outlined')

    const taskRow = wrapper.get('[data-testid="ai-task-message_intent"]')
    expect(taskRow.get('v-row-stub').attributes('align')).toBe('start')
    expect(taskRow.get('v-select-stub').attributes('variant')).toBe('outlined')
    expect(taskRow.get('v-combobox-stub').attributes('variant')).toBe('outlined')
    expect(taskRow.get('v-combobox-stub').attributes('error')).toBe('false')

    vm.selectTaskProvider(vm.taskAISettings[0], '9router')
    await flushPromises()

    expect(taskRow.get('v-combobox-stub').attributes('error')).toBe('true')
    const saveDock = wrapper.get('.tm-save-dock')
    const saveBar = saveDock.get('.tm-save-bar')
    expect(saveBar.classes()).toContain('px-4')
    expect(saveBar.get('[data-testid="save-ai-task-settings"]').attributes('disabled')).toBeDefined()
    expect(saveBar.text()).toContain('tm_model_required')
    wrapper.unmount()
  })

  it('suggests the models the provider returns for the saved key, else the built-in list', async () => {
    mocks.get.mockImplementation(async (url: string, config?: { params?: { provider?: string } }) => {
      if (url === '/tenants/tenant-1/settings/ai/models') {
        return config?.params?.provider === 'claude'
          ? { data: { provider: 'claude', source: 'live', models: [
            { id: 'claude-sonnet-4-6', name: 'Claude Sonnet 4.6', vision: true },
            { id: 'claude-text', name: 'Claude Text', vision: false },
          ] } }
          : { data: { provider: config?.params?.provider, source: 'none', reason: 'invalid_api_key', models: [] } }
      }
      return routeGet()(url)
    })
    const wrapper = await mountPanel()
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.modelItems('claude', false)).toEqual([
      { title: 'Claude Sonnet 4.6', value: 'claude-sonnet-4-6' },
      { title: 'Claude Text', value: 'claude-text' },
    ])
    expect(vm.modelItems('claude', true).map((item: any) => item.value)).toEqual(['claude-sonnet-4-6'])
    // OpenAI rejected the key: the built-in list stays, with a hint saying why.
    expect(vm.modelItems('openai', false).map((item: any) => item.value)).toContain('gpt-5.4-mini')
    expect(vm.providerHint('openai', false)).toContain('tm_models_key_rejected')
    wrapper.unmount()
  })
})
