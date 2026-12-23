// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { reactive } from 'vue'
import { flushPromises, shallowMount } from '@vue/test-utils'
import Settings from '../views/Settings.vue'
import SectionPage from '../components/SectionPage.vue'
import TaskModelsPanel from '../components/ai-agents/TaskModelsPanel.vue'
import WorkCalendarSettings from '../components/settings/WorkCalendarSettings.vue'
import { useGuideStore } from '../stores/guide'
import { resetAIModelCatalog, useAIModelCatalog } from '../composables/aiModelCatalog'

const mocks = vi.hoisted(() => ({
  get: vi.fn(), put: vi.fn(), post: vi.fn(), canEdit: vi.fn(), canView: vi.fn(),
  query: {} as Record<string, string>,
}))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ canEdit: mocks.canEdit, canView: mocks.canView, tenantPerms: { role: 'owner' } }) }))
vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { tenantId: 'tenant-1' }, query: mocks.query, hash: '#section' }),
}))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string, params?: Record<string, unknown>) => params ? `${key}:${JSON.stringify(params)}` : key }),
}))

let settings: Record<string, string> = {}

async function mountSettings() {
  mocks.query = reactive(mocks.query)
  const wrapper = shallowMount(Settings, {
    global: {
      stubs: Object.fromEntries([
        'VAlert', 'VBtn', 'VCard', 'VChip', 'VCol', 'VCombobox', 'VDivider', 'VIcon', 'VExpansionPanels', 'VExpansionPanel',
        'VExpansionPanelTitle', 'VExpansionPanelText', 'VList', 'VListItem', 'VRow', 'VSelect', 'VSnackbar',
        'VSwitch', 'VTable', 'VTextField', 'RouterLink', 'FacebookAccountManager',
      ].map(name => [name, true])),
      mocks: { $t: (key: string) => key },
      renderStubDefaultSlot: true,
    },
  })
  await flushPromises()
  return wrapper
}

describe('Settings > AI configuration', () => {
  beforeEach(() => {
    resetAIModelCatalog()
    mocks.canEdit.mockReset().mockImplementation((resource: string) => ['ai_configuration', 'settings'].includes(resource))
    mocks.canView.mockReset().mockReturnValue(true)
    mocks.query = {}
    settings = {
      ai_provider: 'openai',
      ai_model: 'gpt-5-mini',
      ai_api_key: 'legacy-key',
      ai_api_key_openai: 'masked-openai-key',
      ai_api_key_9router: '••••••••',
      ai_base_url_9router: 'https://router.example.com/v1',
    }
    mocks.get.mockReset().mockImplementation(async (url: string) => {
      if (url.endsWith('/settings')) return { data: { settings } }
      if (url.endsWith('/settings/ai/9router-models')) return { data: { models: [{ id: 'cx/gpt-5.6-luna' }, { id: 'ag/gemini-4-neon', vision: true }] } }
      if (url.endsWith('/settings/ai/openrouter-models')) return { data: { models: [{ id: 'a/b:free', name: 'B' }] } }
      return { data: {} }
    })
    mocks.put.mockReset().mockResolvedValue({ data: { message: 'saved' } })
    mocks.post.mockReset().mockResolvedValue({ data: { provider: 'openai', message: 'API key works' } })
  })

  it('opens the guide for new users from the help section, whatever the person may edit', async () => {
    mocks.canEdit.mockReturnValue(false)
    mocks.query = { tab: 'guide' }
    const wrapper = await mountSettings()
    expect(wrapper.getComponent(SectionPage).props('groups').flatMap(group => group.items.map(item => item.key))).toContain('guide')
    await wrapper.get('[data-testid="settings-guide-open"]').trigger('click')
    expect(useGuideStore().view).toBe('home')
    wrapper.unmount()
  })

  it('shows the OpenRouter model field and mounts task priorities inline', async () => {
    const wrapper = await mountSettings()
    const priorities = wrapper.get('#ai-task-provider-priorities').getComponent(TaskModelsPanel)
    expect(priorities.props()).toMatchObject({ tenantId: 'tenant-1', tasksOnly: false, canEdit: true })
    expect(priorities.props('credentials')?.apiKeys['9router']).toBe(settings.ai_api_key_9router)
    expect(wrapper.get('a[href="#ai-task-provider-priorities"]').text()).toBe('tm_priority_title')
    const modelInput = wrapper.get('[data-testid="ai-provider-openrouter"]').get('[data-testid="ai-model-openrouter"]')
    expect(modelInput.attributes('item-title')).toBe('value')
    for (const provider of ['claude', 'gemini', 'openai', 'openrouter', '9router']) {
      expect(wrapper.find(`[data-testid="ai-provider-${provider}"]`).exists()).toBe(true)
    }
    wrapper.unmount()
  })

  it('passes read-only AI configuration permission to task priorities', async () => {
    mocks.canEdit.mockReturnValue(false)
    const wrapper = await mountSettings()
    expect(wrapper.getComponent(TaskModelsPanel).props('canEdit')).toBe(false)
    wrapper.unmount()
  })

  it('opens the work calendar from its deep link and passes edit permission', async () => {
    mocks.query = { tab: 'work-calendar' }
    const wrapper = await mountSettings()
    expect(wrapper.getComponent(WorkCalendarSettings).props()).toMatchObject({
      tenantId: 'tenant-1',
      canEdit: true,
    })
    wrapper.unmount()
  })

  it('follows the tab in the URL and opens the first one the user may see', async () => {
    mocks.query = { tab: 'ai', source: 'crm' }
    const wrapper = await mountSettings()
    const page = wrapper.getComponent(SectionPage)
    expect(page.props()).toMatchObject({ param: 'tab', active: 'ai' })
    mocks.query.tab = 'work-calendar'
    await wrapper.vm.$nextTick()
    expect(page.props('active')).toBe('work-calendar')
    expect(wrapper.findComponent(WorkCalendarSettings).exists()).toBe(true)
    wrapper.unmount()

    mocks.canView.mockImplementation((resource: string) => resource === 'settings')
    const limited = await mountSettings()
    mocks.query.tab = 'ai'
    await limited.vm.$nextTick()
    expect(limited.getComponent(SectionPage).props('active')).toBe('notifications')
    expect(limited.find('[data-testid="ai-provider-settings"]').exists()).toBe(false)
    limited.unmount()
  })

  it('keeps unsaved drafts for other providers when one key is saved', async () => {
    const wrapper = await mountSettings()
    const vm = wrapper.vm as any
    vm.drafts.gemini.apiKey = 'draft-g'
    vm.drafts.openai.apiKey = 'edited-o'
    await vm.saveProvider('openai')
    expect(vm.drafts.gemini.apiKey).toBe('draft-g')
    expect(vm.drafts.openai.apiKey).toBe(settings.ai_api_key_openai)
    wrapper.unmount()
  })

  it('keeps edits made to the saved provider while its request is pending', async () => {
    let finishSave!: () => void
    mocks.put.mockImplementationOnce(() => new Promise(resolve => {
      finishSave = () => resolve({ data: { message: 'saved' } })
    }))
    const wrapper = await mountSettings()
    const vm = wrapper.vm as any
    vm.drafts.openai.apiKey = 'submitted-o'
    const saving = vm.saveProvider('openai')
    await Promise.resolve()
    vm.drafts.openai.apiKey = 'newer-o'
    finishSave()
    await saving
    expect(vm.drafts.openai.apiKey).toBe('newer-o')
    expect(vm.providerNotices.openai).toMatchObject({ dirty: true, notice: null })
    wrapper.unmount()
  })

  it('saves a key as credentials only and keeps per-provider keys apart', async () => {
    const wrapper = await mountSettings()
    const vm = wrapper.vm as any
    expect(vm.drafts.openai.apiKey).toBe('masked-openai-key')
    expect(vm.drafts['9router'].apiKey).toBe('••••••••')
    expect(vm.drafts.claude.apiKey).toBe('')

    vm.drafts.openai.apiKey = 'sk-new'
    await vm.saveProvider('openai')
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai', {
      provider: 'openai', api_key: 'sk-new', base_url: '', credentials_only: true,
    })
    wrapper.unmount()
  })

  it('makes the first provider with a key the default when the default has none', async () => {
    settings = { ai_provider: 'claude' }
    const wrapper = await mountSettings()
    const vm = wrapper.vm as any
    vm.drafts.gemini.apiKey = 'g-key'
    await vm.saveProvider('gemini')
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai', {
      provider: 'gemini', api_key: 'g-key', base_url: '', model: 'gemini-2.5-flash',
    })
    wrapper.unmount()
  })

  it('tests an edited OpenRouter model before save and reloads the scoped model afterward', async () => {
    settings.ai_api_key_openrouter = '••••••••'
    settings.ai_model_openrouter = 'vendor/previous:free'
    const wrapper = await mountSettings()
    const vm = wrapper.vm as any
    expect(vm.drafts.openrouter.model).toBe('vendor/previous:free')

    await wrapper.getComponent({ name: 'v-combobox' }).vm.$emit('update:modelValue', ' meta-llama/llama-3.3-70b-instruct ')
    await vm.testProvider('openrouter')
    const connection = { provider: 'openrouter', api_key: '••••••••', base_url: '', model: 'meta-llama/llama-3.3-70b-instruct' }
    expect(mocks.post).toHaveBeenLastCalledWith('/tenants/tenant-1/settings/ai/test', connection)

    settings.ai_model_openrouter = connection.model
    await vm.saveProvider('openrouter')
    expect(mocks.put).toHaveBeenLastCalledWith('/tenants/tenant-1/settings/ai', { ...connection, credentials_only: true })
    expect(vm.drafts.openrouter.model).toBe(connection.model)
    expect(vm.creds.defaultProvider).toBe('openai')
    wrapper.unmount()
  })

  it('shows the existing tenant default when OpenRouter is active and the free router on first setup', async () => {
    settings = { ai_provider: 'openrouter', ai_model: 'vendor/current:free', ai_api_key_openrouter: '••••••••' }
    const existing = await mountSettings()
    expect((existing.vm as any).drafts.openrouter.model).toBe('vendor/current:free')
    existing.unmount()

    settings = { ai_provider: 'claude' }
    const fresh = await mountSettings()
    const vm = fresh.vm as any
    expect(vm.drafts.openrouter.model).toBe('openrouter/free')
    vm.drafts.openrouter.apiKey = 'new-key'
    vm.drafts.openrouter.model = 'vendor/selected:free'
    await vm.saveProvider('openrouter')
    expect(mocks.put).toHaveBeenLastCalledWith('/tenants/tenant-1/settings/ai', {
      provider: 'openrouter', api_key: 'new-key', base_url: '', model: 'vendor/selected:free',
    })
    fresh.unmount()
  })

  it('requires the 9router endpoint and checks the token by listing its models', async () => {
    const wrapper = await mountSettings()
    const vm = wrapper.vm as any
    const catalog = useAIModelCatalog()

    vm.drafts['9router'].baseUrl = ''
    await vm.saveProvider('9router')
    expect(mocks.put).not.toHaveBeenCalled()

    // An unsaved token cannot be checked.
    vm.drafts['9router'].baseUrl = 'https://router.example.com/v1'
    vm.drafts['9router'].apiKey = 'new-token'
    const before = mocks.get.mock.calls.length
    await vm.testProvider('9router')
    expect(mocks.get.mock.calls.length).toBe(before)

    vm.drafts['9router'].apiKey = '••••••••'
    await vm.testProvider('9router')
    expect(catalog.nineRouterStatus).toBe('loaded')
    expect(catalog.nineRouter).toHaveLength(2)
    expect(mocks.post).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('checks other keys with a one-line call, using the saved default model for the default provider', async () => {
    const wrapper = await mountSettings()
    const vm = wrapper.vm as any
    await vm.testProvider('openai')
    expect(mocks.post).toHaveBeenLastCalledWith('/tenants/tenant-1/settings/ai/test', {
      provider: 'openai', api_key: settings.ai_api_key_openai, base_url: '', model: '',
    })
    expect(vm.providerNotices.openai.notice.status).toBe('active')
    vm.drafts.openai.apiKey = 'sk-new'
    expect(vm.providerNotices.openai.notice).toBeNull()
    await vm.testProvider('openai')
    expect(vm.providerNotices.openai.notice.status).toBe('replace')
    vm.drafts.gemini.apiKey = 'g-key'
    await vm.testProvider('gemini')
    expect(mocks.post).toHaveBeenLastCalledWith('/tenants/tenant-1/settings/ai/test', {
      provider: 'gemini', api_key: 'g-key', base_url: '', model: 'gemini-2.5-flash',
    })
    expect(vm.providerNotices.gemini.notice.status).toBe('unsaved')
    mocks.post.mockRejectedValueOnce({ response: { data: { error: 'api_test_failed', details: 'bad key' } } })
    await vm.testProvider('gemini')
    expect(vm.providerNotices.gemini.notice).toEqual({ status: 'test_failed', detail: 'bad key' })
    wrapper.unmount()
  })

  it('refreshes the shared model lists that feed the task model dropdowns', async () => {
    const wrapper = await mountSettings()
    const vm = wrapper.vm as any
    const catalog = useAIModelCatalog()
    expect(catalog.nineRouterStatus).toBe('loaded')
    await vm.refreshCatalogs()
    const calls = mocks.get.mock.calls.map(([url, config]) => [url, config])
    expect(calls.filter(([url]) => url.endsWith('/9router-models'))).toHaveLength(2)
    expect(calls.filter(([url]) => url.endsWith('/openrouter-models')).at(-1)?.[1]).toEqual({ params: { refresh: 1 } })
    expect(wrapper.get('[data-testid="ai-catalog-9router"]').text()).toContain('nine_router_models_count')
    // Claude/Gemini/OpenAI lists are re-read only for saved keys.
    const keyed = calls.filter(([url]) => url.endsWith('/settings/ai/models'))
    const savedKeyed = ['claude', 'gemini', 'openai'].filter(p => vm.creds.apiKeys[p])
    expect(savedKeyed.length).toBeGreaterThan(0)
    expect(keyed.filter(([, config]) => config?.params?.refresh === 1).map(([, config]) => config.params.provider).sort()).toEqual(savedKeyed.sort())
    wrapper.unmount()
  })
})
