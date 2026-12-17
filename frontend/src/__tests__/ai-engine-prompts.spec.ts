// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import TaskPromptsCard from '../components/TaskPromptsCard.vue'
import AIEngines from '../views/AIEngines.vue'

const mocks = vi.hoisted(() => ({ get: vi.fn(), patch: vi.fn(), editable: true, agents: true, query: {} as Record<string, string> }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ tenantPerms: { role: 'owner' }, canEdit: () => mocks.editable, canView: (name: string) => name !== 'ai_agent_management' || mocks.agents }) }))
vi.mock('vue-router', () => ({ useRouter: () => ({ replace: vi.fn() }), useRoute: () => ({ params: { tenantId: 'tenant-1' }, query: mocks.query }) }))
vi.mock('vuetify', () => ({ useTheme: () => ({ global: { current: { value: { dark: false } } } }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

async function mountSettings() {
  const wrapper = shallowMount(AIEngines, {
    global: {
      stubs: Object.fromEntries([
        'VCard', 'VCardTitle', 'VCardText', 'VCardActions', 'VIcon', 'VSpacer', 'VDivider',
        'VBtn', 'VTextField', 'VTextarea', 'VDialog', 'VAlert', 'VSwitch', 'VCheckbox',
        'VSelect', 'VChip', 'VTooltip', 'VExpansionPanels', 'VExpansionPanel',
        'VExpansionPanelTitle', 'VExpansionPanelText', 'VSnackbar', 'VTable',
        'VAutocomplete', 'VRow', 'VCol', 'VList', 'VListItem',
      ].map(name => [name, true])),
      mocks: { $t: (key: string) => key },
      renderStubDefaultSlot: true,
    },
  })
  await flushPromises()
  return wrapper
}

describe('Messenger insights prompt settings', () => {
  beforeEach(() => {
    mocks.editable = true
    mocks.agents = true
    mocks.query = { section: 'prompts' }
    mocks.get.mockReset().mockImplementation(async (url: string) => ({
      data: url.endsWith('/settings') ? { settings: {
        ai_engine_langflow_flow_id: 'saved-flow',
        astradb_product_collection: 'products',
        ai_engine_system_prompt: 'public prompt',
        ai_engine_system_prompt_internal: 'internal prompt',
        ai_engine_system_prompt_crm_analysis: 'Zalo prompt',
        ai_engine_system_prompt_messenger_insights: 'Messenger override',
        ai_engine_system_prompt_messenger_insights_default: 'Default {{rules}}',
      } } : [],
    }))
    mocks.patch.mockReset().mockResolvedValue({ data: {} })
  })

  it('keeps edits in the modal until confirmed, then persists the distinct prompt', async () => {
    const wrapper = await mountSettings()
    const langflowSection = wrapper.get('[data-testid="langflow-config"]')
    expect(wrapper.find('[data-testid="crm-system-prompts"]').exists()).toBe(false)
    const catalog = wrapper.getComponent(TaskPromptsCard)
    expect(catalog.props('enginePrompts')!.map((p: { group: string }) => p.group)).toEqual(['chatbot', 'chatbot', 'crm', 'crm'])
    expect(langflowSection.findAll('v-text-field-stub')).toHaveLength(4)
    expect(langflowSection.text()).toContain('test_connection')
    const vm = wrapper.vm as any
    vm.openPromptModal('messenger_insights')
    expect(vm.promptModalText).toBe('Messenger override')
    vm.promptModalText = 'Edited {{rules}}'
    vm.promptModalOpen = false
    vm.openPromptModal('messenger_insights')
    expect(vm.promptModalText).toBe('Messenger override')
    vm.promptModalText = 'Edited {{rules}}'
    vm.langflow.flowId = 'unsaved-draft'
    await vm.savePromptModal()
    expect(mocks.patch).toHaveBeenCalledTimes(1)
    expect(vm.langflow.flowId).toBe('unsaved-draft')
    expect(mocks.patch).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai-engines', {
      system_prompt_messenger_insights: 'Edited {{rules}}',
    })
    wrapper.unmount()
  })

  it('restores the backend default in the editor and allows clearing the override', async () => {
    const wrapper = await mountSettings()
    const vm = wrapper.vm as any
    vm.openPromptModal('messenger_insights')
    await wrapper.vm.$nextTick()
    const restore = wrapper.findAll('v-btn-stub').find(button => button.text() === 'messenger_insights_restore_default')
    expect(restore).toBeDefined()
    await restore!.trigger('click')
    expect(vm.promptModalText).toBe('Default {{rules}}')
    expect(vm.langflow.systemPromptMessengerInsights).toBe('Messenger override')
    await vm.savePromptModal()
    expect(mocks.patch.mock.calls.at(-1)?.[1].system_prompt_messenger_insights).toBe('Default {{rules}}')
    vm.openPromptModal('messenger_insights')
    vm.promptModalText = ''
    await vm.savePromptModal()
    expect(mocks.patch.mock.calls.at(-1)?.[1].system_prompt_messenger_insights).toBe('')
    wrapper.unmount()
  })

  it('opens an unedited CRM prompt on the backend default and keeps following it', async () => {
    mocks.get.mockReset().mockImplementation(async (url: string) => ({
      data: url.endsWith('/settings') ? { settings: {
        ai_engine_system_prompt_crm_analysis_default: 'CRM default',
      } } : [],
    }))
    const wrapper = await mountSettings()
    const vm = wrapper.vm as any
    vm.openPromptModal('crm_analysis')
    expect(vm.promptModalText).toBe('CRM default')
    await vm.savePromptModal()
    expect(mocks.patch.mock.calls.at(-1)?.[1].system_prompt_crm_analysis).toBe('')
    vm.openPromptModal('crm_analysis')
    vm.promptModalText = 'CRM edited'
    await vm.savePromptModal()
    expect(mocks.patch.mock.calls.at(-1)?.[1].system_prompt_crm_analysis).toBe('CRM edited')
    vm.openPromptModal('crm_analysis')
    await wrapper.vm.$nextTick()
    await wrapper.get('[data-testid="crm-prompt-restore-default"]').trigger('click')
    expect(vm.promptModalText).toBe('CRM default')
    wrapper.unmount()
  })

  it('saves each connection independently and preserves prompts across subsequent saves', async () => {
    const view = await mountSettings()
    const vm = view.vm as any
    vm.langflow.flowId = 'new-flow'
    const masked = '••••••••'
    vm.langflow.token = masked
    vm.astradb.collection = 'new-memory'
    vm.astradb.token = masked
    vm.openPromptModal('internal')
    vm.promptModalText = 'Updated staff prompt'
    await vm.savePromptModal()
    expect(mocks.patch.mock.calls[0][1]).toEqual({ system_prompt_internal: 'Updated staff prompt' })
    await vm.save('memory')
    expect(mocks.patch.mock.calls[1][1]).toEqual({
      astradb_collection: 'new-memory', astradb_token: masked, astradb_keyspace: '', astradb_api_endpoint: '',
    })
    await vm.save('langflow')
    expect(mocks.patch.mock.calls[2][1]).toEqual({
      langflow_flow_id: 'new-flow', langflow_token: masked, langflow_base_url: '', langflow_public_flow_id: '',
    })
    vm.langflow.flowId = null
    await vm.save('langflow')
    expect(mocks.patch.mock.calls[3][1].langflow_flow_id).toBe('')
    view.unmount()
  })

  it('shows retry when ERP filters fail on direct navigation and opens permissions for missing groups', async () => {
    mocks.query = { section: 'erp' }
    mocks.get.mockRejectedValueOnce(new Error('offline'))
    const view = await mountSettings()
    const vm = view.vm as any
    await view.get('[data-testid="erp-options-retry"]').trigger('click')
    await flushPromises()
    expect(view.find('[data-testid="erp-options-retry"]').exists()).toBe(false)
    await vm.saveERP()
    expect(vm.erpCard.showAdvanced).toBe(true)
    view.unmount()
  })

  it('locks only the chatbot originals while agents answer and keeps failed saves editable', async () => {
    mocks.get.mockResolvedValueOnce({ data: { settings: { ai_agents_enabled: 'true' } } })
    const view = await mountSettings()
    const vm = view.vm as any
    for (const key of ['public', 'internal']) {
      vm.openPromptModal(key)
      expect(vm.promptModalReadonly).toBe(true)
      await vm.savePromptModal()
    }
    expect(mocks.patch).not.toHaveBeenCalled()
    vm.openPromptModal('crm_analysis')
    expect(vm.promptModalReadonly).toBe(false)
    vm.promptModalText = 'retry this'
    mocks.patch.mockRejectedValueOnce(new Error('offline'))
    await vm.savePromptModal()
    expect(vm.promptModalOpen).toBe(true)
    expect(vm.promptModalText).toBe('retry this')
    expect(vm.langflow.systemPromptCrmAnalysis).toBe('')
    view.unmount()
  })

  it('retains a draft and locks the originals if agents start answering mid-edit', async () => {
    const view = await mountSettings()
    const vm = view.vm as any
    vm.openPromptModal('public')
    vm.promptModalText = 'my draft'
    mocks.patch.mockRejectedValueOnce({ response: { status: 409, data: { error: 'chatbot_prompt_managed_by_agents' } } })
    await vm.savePromptModal()
    expect(vm.promptModalOpen).toBe(true)
    expect(vm.promptModalReadonly).toBe(true)
    expect(vm.promptModalText).toBe('my draft')
    expect(vm.langflow.systemPrompt).toBe('public prompt')
    view.unmount()
  })

  it('offers the shared browser settings only as a fallback and respects view-only access', async () => {
    mocks.editable = false
    mocks.agents = false
    const view = await mountSettings()
    expect(view.find('[data-testid="engine-nav-browser"]').exists()).toBe(true)
    expect(view.find('[data-testid="engine-agents"]').exists()).toBe(false)
    const vm = view.vm as any
    vm.openPromptModal('crm_analysis')
    expect(vm.promptModalReadonly).toBe(true)
    await vm.savePromptModal()
    expect(mocks.patch).not.toHaveBeenCalled()
    view.unmount()
  })

  it('selects SePay on OAuth return, and avoids writes when engine settings failed to load', async () => {
    mocks.query = { code: 'callback', state: 'state' }
    mocks.get.mockRejectedValueOnce(new Error('offline'))
    const view = await mountSettings()
    expect(view.get('[data-testid="engine-nav-sepay"]').attributes('aria-current')).toBe('page')
    expect(view.find('[data-testid="engine-nav-browser"]').exists()).toBe(false)
    expect(view.find('[data-testid="langflow-config"]').exists()).toBe(false)
    await (view.vm as any).save()
    expect(mocks.patch).not.toHaveBeenCalled()
    view.unmount()
  })
})
