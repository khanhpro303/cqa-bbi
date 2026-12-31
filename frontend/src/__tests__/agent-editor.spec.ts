// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import AgentEditorDialog from '../components/ai-agents/AgentEditorDialog.vue'
import AgentGuidesEditor from '../components/ai-agents/AgentGuidesEditor.vue'
import AgentRevisionsSection from '../components/ai-agents/AgentRevisionsSection.vue'
import BrowserAgentSettings from '../components/ai-agents/BrowserAgentSettings.vue'
import ChannelSelect from '../components/channels/ChannelSelect.vue'
import { useAuthStore } from '../stores/auth'
import { SALES_REQUIRED_TOOLS, type Agent, type ToolInfo } from '../components/ai-agents/types'

const mocks = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn(), delete: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('../composables/aiModelCatalog', () => ({
  ensureModelCatalog: vi.fn(), isAIProvider: () => true, isModelCatalogLoading: () => false, modelOptionsFor: () => [],
}))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) => params ? `${key}:${JSON.stringify(params)}` : key,
    te: (key: string) => key.startsWith('ag_tool_') || key.startsWith('ag_group_'),
  }),
}))

const both: ToolInfo['tiers'] = ['public', 'private']
const catalog: ToolInfo[] = [
  { name: 'search_product_by_image', group: 'products', tiers: both, writes: false },
  { name: 'lookup_debt', group: 'debt', tiers: both, writes: false },
  { name: 'find_customer', group: 'customers', tiers: both, writes: false },
  { name: 'complaint_record', group: 'complaints', tiers: both, writes: true },
  { name: 'retired', group: 'orders', tiers: both, writes: true, hidden: true },
  { name: 'finish_task', group: 'teamwork', tiers: ['private'], writes: true, hidden: true, comes: ['task'] },
  { name: 'draw_chart', group: 'app', tiers: ['private'], writes: false, hidden: true, comes: ['app_chat'] },
]
const proposeOrder: ToolInfo = { name: 'propose_order', group: 'orders', tiers: ['private'], writes: true, tasks: true, tasks_only: true }
const debtAgent = {
  id: 'a3', key: 'cong-no', name: 'Bot công nợ', description: '', audience: 'customer', runtime: 'langflow', langflow_flow_id: '',
  provider: '', model: '', tools: ['lookup_debt'], knowledge_tags: [], options: {}, is_active: true,
  system_prompt: 'Chỉ trả lời công nợ.\nDòng 2',
} as unknown as Agent
const AGENT_URL = '/tenants/tenant-1/ai-agents/a3'
const versions = [
  { id: 'r2', agent_id: 'a3', name: 'Bot công nợ', description: '', system_prompt: debtAgent.system_prompt, edited_by: 'u1', created_at: '2026-11-28T03:00:00Z' },
  { id: 'r1', agent_id: 'a3', name: 'Bot nợ', description: 'cũ', system_prompt: 'Bản cũ', edited_by: '', created_at: '2026-11-27T03:00:00Z' },
]

function routeGet(overrides: Record<string, unknown> = {}) {
  return async (url: string) => {
    const table: Record<string, unknown> = {
      [AGENT_URL]: debtAgent,
      [`${AGENT_URL}/revisions`]: { revisions: versions },
      '/tenants/tenant-1/sales-templates': { templates: [{ key: 'a', title: 'Mẫu', field: 'agent_prompt', text: 'Vai trò mẫu.' }, { key: 'b', title: 'Khác', field: 'opening', text: '' }] },
      '/tenants/tenant-1/sales-missions/options': { contact_channels: [
        { id: 'oa', name: 'OA BBI', channel_type: 'zalo_oa' }, { id: 'pz', name: 'Zalo Lan', channel_type: 'personal_zalo_import' },
      ] },
      ...overrides,
    }
    if (!(url in table)) throw new Error(`unexpected GET ${url}`)
    // Its own copy, as from the server: the editor edits what it gets.
    return { data: structuredClone(table[url]) }
  }
}

const VCheckbox = {
  props: ['modelValue', 'disabled'],
  emits: ['update:modelValue'],
  template: `<label><input type="checkbox" :disabled="disabled" :checked="modelValue" @change="$emit('update:modelValue', $event.target.checked)" /><slot name="label" /></label>`,
}
const VBtn = { props: ['disabled'], template: `<button type="button" :disabled="disabled"><slot /></button>` }
const VTextField = {
  props: ['modelValue', 'errorMessages', 'hint', 'label'],
  emits: ['update:modelValue'],
  template: `<label><input :value="modelValue" @input="$emit('update:modelValue', $event.target.value)" /><em>{{ errorMessages }}</em></label>`,
}

async function open(props: Record<string, unknown> = {}, stubs: Record<string, unknown> = {}) {
  const wrapper = mount(AgentEditorDialog, {
    props: { tenantId: 'tenant-1', catalog, runtimes: ['langflow', 'native'], teamNames: [], modelValue: true, agentId: '', ...props },
    global: {
      mocks: { $t: (key: string) => key },
      stubs: { VCheckbox, VBtn, VTextField, BrowserAgentSettings: true, PromptPreviewDialog: true, ChannelSelect: true, ...stubs },
    },
  })
  await flushPromises()
  return { wrapper, vm: wrapper.vm as any }
}
type Wrapper = Awaited<ReturnType<typeof open>>['wrapper']
const at = (wrapper: Wrapper, id: string) => wrapper.get(`[data-testid="${id}"]`)
const has = (wrapper: Wrapper, id: string) => wrapper.find(`[data-testid="${id}"]`).exists()
const shown = (wrapper: Wrapper) => wrapper.findAll<HTMLElement>('.cqa-section').filter(node => node.element.style.display !== 'none').map(node => node.get('h3').text())
const box = (wrapper: Wrapper, tool: string) => wrapper.get<HTMLInputElement>(`[data-testid="tool-${tool}"] input`)
const groups = (wrapper: Wrapper) => wrapper.findAll('.tool-panel').filter(node => (node.element as HTMLElement).style.display !== 'none')
  .map(node => node.attributes('data-testid')!.replace('tool-group-', ''))
const openPanels = (wrapper: Wrapper) => wrapper.get('[data-testid="tool-panels"]').attributes('modelvalue') ?? wrapper.get('[data-testid="tool-panels"]').attributes('model-value') ?? ''
const nativeStaff = { audience: 'staff', runtime: 'native', provider: 'openai', model: 'gpt-5-mini', system_prompt: 'Trả lời ngắn.' }

beforeEach(() => {
  setActivePinia(createPinia())
  useAuthStore().tenantPerms = { role: 'owner', permissions: {} }
  mocks.get.mockReset().mockImplementation(routeGet())
  for (const verb of [mocks.put, mocks.post, mocks.delete]) verb.mockReset().mockResolvedValue({ data: { id: 'a3', name: 'Bot nợ' } })
})

describe('Agent editor: sections', () => {
  it('opens one section at a time and tells a new agent what comes next', async () => {
    const { wrapper } = await open()
    expect(shown(wrapper)).toEqual(['ag_section_general'])
    expect(has(wrapper, 'agent-section-revisions')).toBe(false)
    await at(wrapper, 'agent-next').trigger('click')
    expect(shown(wrapper)).toEqual(['ag_field_prompt'])
    await at(wrapper, 'agent-section-runtime').trigger('click')
    expect(shown(wrapper)).toEqual(['ag_section_runtime'])
    // The last one: nothing is next.
    expect(has(wrapper, 'agent-next')).toBe(false)
  })

  it('names the agent it opens, also while it cannot be read', async () => {
    mocks.get.mockImplementation(async () => { throw new Error('offline') })
    const teammates = [debtAgent]
    const { wrapper } = await open({ agentId: 'a3', teammates })
    expect(wrapper.text()).toContain('ag_load_failed')
    expect(wrapper.get('#agent-editor-title').text()).toBe('Bot công nợ')
    expect((await open({ teammates })).wrapper.get('#agent-editor-title').text()).toBe('ag_new_agent')
  })

  it('says which sections are not saved yet', async () => {
    const { wrapper, vm } = await open({ agentId: 'a3' })
    const state = () => at(wrapper, 'agent-unsaved').text()
    expect(state()).toBe('')
    vm.draft.name = 'Bot nợ'
    vm.draft.system_prompt = 'Khác'
    await box(wrapper, 'find_customer').setValue(true)
    expect(state()).toBe('ag_unsaved_sections:{"sections":"ag_section_general, ag_field_prompt, ag_field_tools"}')
    expect(at(wrapper, 'agent-section-tools').find('.is-warning').exists()).toBe(true)
    expect(at(wrapper, 'agent-section-tools').get('small').text()).toBe('2')
    await box(wrapper, 'find_customer').setValue(false)
    expect(at(wrapper, 'agent-section-tools').find('.is-warning').exists()).toBe(false)
  })

  it('goes to the first section with an error, and drops an error once its field changes', async () => {
    const { wrapper, vm } = await open()
    vm.draft.name = 'X'
    vm.draft.key = 'x'
    await vm.save()
    expect(mocks.post).not.toHaveBeenCalled()
    expect(vm.errors).toEqual({ system_prompt: 'ag_field_prompt_native_required' })
    expect(shown(wrapper)).toEqual(['ag_field_prompt'])
    expect(at(wrapper, 'agent-section-prompt').find('.is-error').exists()).toBe(true)
    expect(at(wrapper, 'agent-unsaved').text()).toContain('ag_wrong_sections')
    vm.draft.system_prompt = 'Vai trò.'
    await flushPromises()
    expect(vm.errors).toEqual({})
    expect(at(wrapper, 'agent-unsaved').text()).toBe('')
  })

  it('lets someone who may only look read every section and change nothing', async () => {
    const { wrapper } = await open({ agentId: 'a3', readonly: true })
    expect(wrapper.text()).toContain('ag_readonly_hint')
    for (const id of ['agent-save', 'agent-delete', 'tools-select-all', 'tool-group-toggle-debt']) expect(has(wrapper, id)).toBe(false)
    expect(box(wrapper, 'lookup_debt').element.disabled).toBe(true)
    expect(wrapper.findAll('fieldset').every(node => node.attributes('disabled') !== undefined)).toBe(true)
    expect(has(wrapper, 'agent-section-revisions')).toBe(true)
  })
})

describe('Agent editor: saving', () => {
  it('creates an agent with a key made from its name and only the chosen tools', async () => {
    mocks.post.mockResolvedValue({ data: { ...debtAgent, id: 'new' } })
    const { wrapper, vm } = await open()
    await at(wrapper, 'agent-name').get('input').setValue('Bot công nợ')
    await box(wrapper, 'lookup_debt').setValue(true)
    await box(wrapper, 'find_customer').setValue(true)
    Object.assign(vm.draft, { provider: 'openai', model: 'gpt-5-mini', system_prompt: 'Vai trò.' })
    await at(wrapper, 'agent-save').trigger('click')
    await flushPromises()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/ai-agents', expect.objectContaining({
      key: 'bot-cong-no', name: 'Bot công nợ', audience: 'customer', runtime: 'native', tools: ['lookup_debt', 'find_customer'], provider: 'openai', model: 'gpt-5-mini',
    }))
    expect(wrapper.emitted('saved')?.[0]?.[0]).toMatchObject({ id: 'new' })
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([false])
  })

  it('starts a new agent where the server says, and leaves a saved one on its runtime', async () => {
    const newAgent = { runtime: 'native', provider: 'openai', model: 'gpt-5-mini' }
    const { wrapper, vm } = await open({ newAgent })
    expect(vm.draft).toMatchObject(newAgent)
    expect(vm.dirty).toBe(false)
    await at(wrapper, 'agent-name').get('input').setValue('Bot công nợ')
    // It has no flow whose prompt could stand in.
    await at(wrapper, 'agent-save').trigger('click')
    expect(vm.errors).toEqual({ system_prompt: 'ag_field_prompt_native_required' })
    expect(vm.section).toBe('prompt')
    vm.draft.system_prompt = 'Chỉ trả lời công nợ.'
    await at(wrapper, 'agent-save').trigger('click')
    await flushPromises()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/ai-agents', expect.objectContaining(newAgent))

    const saved = await open({ agentId: 'a3', newAgent })
    expect(saved.vm.draft).toMatchObject({ runtime: 'langflow', provider: '', model: '' })
    expect(saved.vm.dirty).toBe(false)
  })

  it('keeps a key typed by hand when the name changes', async () => {
    const { wrapper, vm } = await open()
    await at(wrapper, 'agent-key').get('input').setValue('ke-toan')
    await at(wrapper, 'agent-name').get('input').setValue('Bot công nợ')
    expect(vm.draft.key).toBe('ke-toan')
  })

  it('shows a field error of the server at its field', async () => {
    const message = 'Langflow không trả lời với flow của agent này.'
    mocks.put.mockRejectedValue({ response: { status: 400, data: { error: 'invalid_agent', field: 'langflow_flow_id', message } } })
    const { wrapper, vm } = await open({ agentId: 'a3' })
    vm.draft.name = 'Bot nợ'
    await vm.save()
    await flushPromises()
    expect(mocks.put).toHaveBeenCalledWith(AGENT_URL, expect.objectContaining({ name: 'Bot nợ', key: 'cong-no' }))
    expect(vm.errors).toEqual({ langflow_flow_id: message })
    expect(shown(wrapper)).toEqual(['ag_section_runtime'])
    expect(wrapper.get('[aria-labelledby="agent-section-runtime"] [role="alert"]').text()).toBe(message)
    expect(wrapper.emitted('saved')).toBeUndefined()
  })

  it('moves an agent off Langflow, and offers no way onto it', async () => {
    const { wrapper, vm } = await open({ agentId: 'a3' })
    await at(wrapper, 'agent-section-runtime').trigger('click')
    expect(at(wrapper, 'agent-runtime-legacy').text()).toContain('ag_runtime_legacy')
    expect(has(wrapper, 'agent-model')).toBe(false)
    await at(wrapper, 'agent-runtime-move').trigger('click')
    expect(has(wrapper, 'agent-runtime-legacy')).toBe(false)
    expect(has(wrapper, 'agent-model')).toBe(true)
    Object.assign(vm.draft, { provider: 'openai', model: 'gpt-5-mini' })
    await vm.save()
    expect(mocks.put).toHaveBeenCalledWith(AGENT_URL, expect.objectContaining({ runtime: 'native', provider: 'openai', model: 'gpt-5-mini' }))
  })

  it('leaves an agent on Langflow alone where the server cannot run it, or for someone who may only look', async () => {
    const old = await open({ agentId: 'a3', runtimes: ['langflow'] })
    expect(at(old.wrapper, 'agent-runtime-legacy').text()).toContain('ag_runtime_native_missing')
    expect(has(old.wrapper, 'agent-runtime-move')).toBe(false)
    expect(has((await open({ agentId: 'a3', readonly: true })).wrapper, 'agent-runtime-move')).toBe(false)
  })

  it('says a refusal out loud when no field here holds it', async () => {
    mocks.put.mockRejectedValue({ response: { status: 400, data: { error: 'invalid_agent', field: 'team_id', message: 'Bộ điều phối không còn.' } } })
    const { wrapper, vm } = await open({ agentId: 'a3' })
    vm.draft.name = 'Khác'
    await vm.save()
    expect(wrapper.emitted('notify')?.at(-1)).toEqual(['Bộ điều phối không còn.', 'error'])
  })

  it('keeps a late agent load out of the next editor identity', async () => {
    let finishOld!: (value: { data: unknown }) => void
    const playbooks = { service: { description: 'Mới', content: 'Nội dung mới' } }
    const next = { ...debtAgent, id: 'b1', name: 'Agent mới', system_prompt: 'Prompt mới', options: { playbooks } }
    mocks.get.mockImplementation((url: string) => url === AGENT_URL
      ? new Promise(resolve => { finishOld = resolve }) : routeGet({ '/tenants/tenant-2/ai-agents/b1': next })(url))
    const { wrapper, vm } = await open({ agentId: 'a3', canPreview: true })
    expect(has(wrapper, 'agent-prompt-preview')).toBe(false)
    await vm.save()
    expect(mocks.put).not.toHaveBeenCalled()

    await wrapper.setProps({ tenantId: 'tenant-2', agentId: 'b1' })
    await flushPromises()
    expect(has(wrapper, 'agent-prompt-preview')).toBe(true)
    finishOld({ data: { ...debtAgent, system_prompt: 'PROMPT CŨ' } })
    await flushPromises()
    expect(vm.draft).toMatchObject({ id: 'b1', system_prompt: 'Prompt mới', options: { playbooks } })
    await vm.save()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-2/ai-agents/b1', expect.objectContaining({ id: 'b1', system_prompt: 'Prompt mới', options: { playbooks } }))
  })

  it('blocks save and prompt preview after a load fails, and can try again', async () => {
    mocks.get.mockRejectedValueOnce(new Error('load failed'))
    const { wrapper, vm } = await open({ agentId: 'a3', canPreview: true })
    expect(wrapper.text()).toContain('ag_load_failed')
    expect(has(wrapper, 'agent-prompt-preview')).toBe(false)
    await vm.save()
    expect(mocks.put).not.toHaveBeenCalled()
    await vm.$.setupState.load()
    await flushPromises()
    expect(vm.draft.name).toBe('Bot công nợ')
    expect(has(wrapper, 'agent-prompt-preview')).toBe(true)
  })

  it('refuses topics that cannot be saved and opens their section', async () => {
    const { wrapper, vm } = await open({ agentId: 'a3' })
    ;(wrapper.getComponent(AgentGuidesEditor).vm as any).addTopic()
    await vm.save()
    await flushPromises()
    expect(mocks.put).not.toHaveBeenCalled()
    expect(vm.errors['options.playbooks']).toBeTruthy()
    expect(shown(wrapper)).toEqual(['ag_section_guides'])
  })

  it('offers the document tags and saves them in their stored form', async () => {
    const { wrapper, vm } = await open({ agentId: 'a3', knowledgeTags: [{ tag: 'công nợ', documents: 3 }] })
    expect(at(wrapper, 'agent-tags').attributes('hint')).toBe('ag_field_tags_hint_live')
    vm.draft.knowledge_tags = ['Công Nợ', 'công nợ', ' Bảo hành ']
    await vm.save()
    expect(mocks.put.mock.calls[0]![1].knowledge_tags).toEqual(['bảo hành', 'công nợ'])
  })

  it('asks before discarding unsaved edits', async () => {
    const { wrapper, vm } = await open({ agentId: 'a3' })
    vm.requestClose()
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([false])
    vm.draft.system_prompt = 'sửa'
    vm.requestClose()
    expect(vm.confirmDiscard).toBe(true)
    expect(wrapper.emitted('update:modelValue')).toHaveLength(1)
  })

  it('deletes an agent, but not one that is in a team', async () => {
    const inTeam = await open({ agentId: 'a3', teamNames: ['Công nợ'] })
    expect(at(inTeam.wrapper, 'agent-delete').attributes('disabled')).toBeDefined()
    expect(at(inTeam.wrapper, 'agent-delete-line').text()).toContain('ag_delete_in_team:{"teams":"Công nợ"}')
    const { wrapper } = await open({ agentId: 'a3' })
    await at(wrapper, 'agent-delete').trigger('click')
    await at(wrapper, 'agent-delete-confirm').trigger('click')
    await flushPromises()
    expect(mocks.delete).toHaveBeenCalledWith(AGENT_URL)
    expect(wrapper.emitted('deleted')).toEqual([['a3']])
  })
})

describe('Agent editor: tools', () => {
  it('says what every listed tool does, and lists no retired one', async () => {
    const { wrapper } = await open()
    const names = wrapper.findAll('.tool-help').map(node => node.attributes('data-testid')!.replace('tool-help-', ''))
    expect(names.sort()).toEqual(['complaint_record', 'find_customer', 'lookup_debt', 'search_product_by_image', 'sepay_lookup'])
    expect(at(wrapper, 'tool-help-lookup_debt').text()).toContain('ag_tool_help_lookup_debt')
    expect(box(wrapper, 'lookup_debt').element.closest('[aria-describedby]')?.getAttribute('aria-describedby')).toBe(at(wrapper, 'tool-help-lookup_debt').attributes('id'))
  })

  it('ticks a whole group, everything, or nothing', async () => {
    const { wrapper, vm } = await open()
    vm.draft.audience = 'staff'
    await flushPromises()
    expect(groups(wrapper)).toEqual(['products', 'customers', 'debt', 'internal_finance', 'complaints', 'browser'])
    await at(wrapper, 'tool-group-toggle-internal_finance').trigger('click')
    expect(vm.draft.options.sepay_lookup).toBe(true)
    expect(at(wrapper, 'tool-group-summary-internal_finance').text()).toBe('ag_tool_sepay_lookup')
    expect(at(wrapper, 'tool-group-count-internal_finance').text()).toBe('1/1')
    await at(wrapper, 'tool-group-toggle-internal_finance').trigger('click')
    expect(at(wrapper, 'tool-group-summary-internal_finance').text()).toBe('ag_tools_group_none')
    await at(wrapper, 'tools-select-all').trigger('click')
    expect(at(wrapper, 'agent-tools-count').text()).toContain('"n":5')
    expect([...vm.draft.tools].sort()).toEqual(['complaint_record', 'find_customer', 'lookup_debt', 'search_product_by_image'])
    await at(wrapper, 'tools-clear').trigger('click')
    expect(vm.draft.tools).toEqual([])
    expect(vm.draft.options.sepay_lookup).toBeUndefined()
  })

  it('finds tools by name, code or group and opens what is left', async () => {
    const { wrapper } = await open()
    const search = (text: string) => at(wrapper, 'tool-search').get('input').setValue(text)
    expect(openPanels(wrapper)).toBe('')
    await search('LOOKUP_DEBT')
    expect(groups(wrapper)).toEqual(['debt'])
    expect(openPanels(wrapper)).toBe('debt')
    // What a search opened can be closed, until the next one.
    await at(wrapper, 'tool-panels-toggle').trigger('click')
    expect(openPanels(wrapper)).toBe('')
    await search('sepay')
    expect(groups(wrapper)).toEqual(['internal_finance'])
    expect(openPanels(wrapper)).toBe('internal_finance')
    await search('trinh duyet mcp')
    expect(groups(wrapper)).toEqual(['browser'])
    expect(has(wrapper, 'tool-search-empty')).toBe(false)
    await search('không có đâu')
    expect(at(wrapper, 'tool-search-empty').text()).toContain('không có đâu')
    await search('')
    await at(wrapper, 'tool-panels-toggle').trigger('click')
    expect(openPanels(wrapper).split(',')).toHaveLength(6)
  })

  it('shows the ticked tools alone, and keeps one cleared by mistake in sight', async () => {
    const { wrapper } = await open({ agentId: 'a3' })
    await at(wrapper, 'tool-view').findAll('button')[1]!.trigger('click')
    expect(groups(wrapper)).toEqual(['debt'])
    await box(wrapper, 'lookup_debt').setValue(false)
    expect(groups(wrapper)).toEqual(['debt'])
    expect(box(wrapper, 'lookup_debt').element.checked).toBe(false)
    // What is ticked from there on joins the list.
    await at(wrapper, 'tools-select-all').trigger('click')
    expect(groups(wrapper)).toEqual(['products', 'customers', 'debt', 'complaints'])
  })

  it('says which tools also work on given tasks, on an agent that takes them', async () => {
    const { wrapper, vm } = await open({ catalog: [...catalog.map(tool => ({ ...tool, tasks: tool.name === 'lookup_debt' })), proposeOrder] })
    expect(at(wrapper, 'tool-lookup_debt').text()).not.toContain('ag_tool_tasks')
    Object.assign(vm.draft, nativeStaff)
    await flushPromises()
    expect(at(wrapper, 'tool-lookup_debt').findAll('.cqa-pill').map(pill => pill.text())).toEqual(['ag_tool_tasks'])
    expect(at(wrapper, 'tool-propose_order').findAll('.cqa-pill').map(pill => pill.text())).toEqual(['ag_tool_writes', 'ag_tool_tasks_only'])
    expect(at(wrapper, 'tool-find_customer').findAll('.cqa-pill')).toEqual([])
  })

  it('offers SePay to staff agents only, on either runtime', async () => {
    const { wrapper, vm } = await open()
    const sepay = () => box(wrapper, 'sepay_lookup').element
    // A customer agent sees that it exists but cannot tick it.
    expect(sepay().disabled).toBe(true)
    Object.assign(vm.draft, nativeStaff, { name: 'Bot nội bộ', key: 'bot-noi-bo' })
    await flushPromises()
    expect(sepay().disabled).toBe(false)
    await box(wrapper, 'sepay_lookup').setValue(true)
    vm.draft.options.max_tool_calls = 3
    await vm.save()
    expect(mocks.post.mock.calls[0]![1].options).toEqual({ sepay_lookup: true, max_tool_calls: 3 })
    vm.draft.audience = 'all'
    await flushPromises()
    expect(sepay().checked).toBe(false)
    await vm.save()
    expect(mocks.post.mock.calls[1]![1].options).toEqual({ max_tool_calls: 3 })
  })

  it('offers a tool for given tasks, and warns while the agent takes none', async () => {
    const { wrapper, vm } = await open({ catalog: [...catalog, proposeOrder] })
    Object.assign(vm.draft, { audience: 'staff', runtime: 'langflow' })
    await flushPromises()
    expect(at(wrapper, 'tool-propose_order').text()).toContain('ag_tool_tasks_only')
    // Selecting everything leaves out what this agent could not use.
    await at(wrapper, 'tools-select-all').trigger('click')
    expect(vm.draft.tools).not.toContain('propose_order')
    await box(wrapper, 'propose_order').setValue(true)
    expect(at(wrapper, 'agent-tools-idle').text()).toContain('ag_tool_propose_order')
    // Ticked all the same, it stays when the rest is ticked, and goes with its group.
    await at(wrapper, 'tools-select-all').trigger('click')
    expect(vm.draft.tools).toContain('propose_order')
    await at(wrapper, 'tools-clear').trigger('click')
    expect(vm.draft.tools).toEqual([])
    vm.draft.runtime = 'native'
    await flushPromises()
    expect(has(wrapper, 'agent-tools-idle')).toBe(false)
    await at(wrapper, 'tools-clear').trigger('click')
    await at(wrapper, 'tools-select-all').trigger('click')
    expect(vm.draft.tools).toContain('propose_order')
  })

  it('shows what the system brings by itself', async () => {
    const { wrapper, vm } = await open()
    // A customer agent: nothing comes by itself, and the page says where the rest is.
    expect(has(wrapper, 'agent-builtin-task')).toBe(false)
    expect(at(wrapper, 'agent-builtin-elsewhere').text()).toContain('ag_tool_draw_chart')
    Object.assign(vm.draft, nativeStaff)
    await flushPromises()
    expect(at(wrapper, 'agent-builtin-task').text()).toContain('ag_tool_finish_task')
    expect(at(wrapper, 'agent-builtin-elsewhere').text()).not.toContain('ag_tool_finish_task')
  })
})

describe('Agent editor: Sales agents', () => {
  const sales = [...catalog, ...SALES_REQUIRED_TOOLS.map(name => ({ name, group: 'sales', tiers: both, writes: true })),
    { name: 'recommend_products', group: 'products', tiers: both, writes: false }]

  it('locks its audience and mission tools and takes no given tasks', async () => {
    const { wrapper, vm } = await open({ kinds: ['', 'sales'], catalog: sales })
    expect(groups(wrapper)).not.toContain('sales')
    await at(wrapper, 'agent-section-work').trigger('click')
    await wrapper.get('[data-testid="agent-kind-sales"]').trigger('change')
    await flushPromises()
    expect(vm.draft).toMatchObject({ kind: 'sales', audience: 'customer', tools: SALES_REQUIRED_TOOLS })
    expect(has(wrapper, 'agent-sales-badge')).toBe(true)
    expect(has(wrapper, 'agent-section-work')).toBe(false)
    expect(shown(wrapper)).toEqual(['ag_section_general'])
    expect(box(wrapper, SALES_REQUIRED_TOOLS[0]!).element.disabled).toBe(true)
    await at(wrapper, 'agent-sales-context-tick').trigger('click')
    expect(vm.draft.tools).toContain('recommend_products')
    await at(wrapper, 'tools-clear').trigger('click')
    expect(vm.draft.tools).toEqual(SALES_REQUIRED_TOOLS)
  })

  it('offers only personal Zalo accounts for its missions, and its prompt templates', async () => {
    const { wrapper, vm } = await open({ kinds: ['sales'], catalog: sales })
    expect(wrapper.getComponent(ChannelSelect).props('items')).toEqual([{ title: 'Zalo Lan', value: 'pz', channel_type: 'personal_zalo_import' }])
    wrapper.getComponent(ChannelSelect).vm.$emit('update:modelValue', 'pz')
    expect(vm.draft.options.assignment_channel_id).toBe('pz')
    expect(has(wrapper, 'agent-kind')).toBe(false)
    expect(wrapper.html()).toContain('Mẫu')
    expect(wrapper.html()).not.toContain('title="Khác"')
  })
})

describe('Agent editor: given tasks', () => {
  const mate = (id: string, over: Partial<Agent>) => ({ ...debtAgent, id, name: id, runtime: 'native', audience: 'staff', ...over }) as Agent

  it('lets a staff agent on the native runtime pass work on, within a budget', async () => {
    const teammates = [mate('ke-toan', {}), mate('cskh', { audience: 'customer' }), mate('da-tat', { is_active: false })]
    const { wrapper, vm } = await open({ teammates })
    // A customer agent never takes given tasks.
    expect(has(wrapper, 'agent-work-off')).toBe(true)
    expect(has(wrapper, 'agent-delegates')).toBe(false)
    Object.assign(vm.draft, nativeStaff, { name: 'Trưởng nhóm', key: 'truong-nhom' })
    await flushPromises()
    const delegates = wrapper.findAllComponents({ name: 'AgentWorkSection' })[0]!.vm as any
    expect(delegates.$.setupState.delegateItems.map((item: { value: string }) => item.value)).toEqual(['ke-toan'])
    delegates.$.setupState.delegates = ['ke-toan']
    await at(wrapper, 'agent-task-budget').get('input').setValue('101')
    await vm.save()
    expect(mocks.post).not.toHaveBeenCalled()
    expect(shown(wrapper)).toEqual(['ag_section_work'])
    await at(wrapper, 'agent-task-budget').get('input').setValue('5')
    await vm.save()
    expect(mocks.post.mock.calls.at(-1)![1].options).toEqual({ delegates: ['ke-toan'], task_budget_usd: 5 })
    // Back on Langflow the agent takes no tasks: it has no teammates, and its
    // cost limit waits for the day it takes work again.
    vm.draft.runtime = 'langflow'
    await flushPromises()
    await vm.save()
    expect(mocks.post.mock.calls.at(-1)![1].options).toEqual({ task_budget_usd: 5 })
  })
})

describe('Agent editor: versions', () => {
  const openVersions = async (props: Record<string, unknown> = {}) => {
    const opened = await open({ agentId: 'a3', userNames: { u1: 'Lan' }, ...props })
    expect(mocks.get).not.toHaveBeenCalledWith(`${AGENT_URL}/revisions`)
    await at(opened.wrapper, 'agent-section-revisions').trigger('click')
    await flushPromises()
    return opened
  }

  it('compares a version with the draft and puts it back in the draft', async () => {
    const { wrapper, vm } = await openVersions()
    // The previous version is selected, not the one in use.
    expect(at(wrapper, 'revision-1').attributes('aria-current')).toBe('true')
    expect(at(wrapper, 'revision-0').text()).toContain('Lan')
    // Saved before versions kept the whole setup: the page says so.
    expect(has(wrapper, 'revision-partial')).toBe(true)
    expect(wrapper.findAll('.diff-del').map(line => line.text())).toEqual(['− Bản cũ'])
    await at(wrapper, 'revision-restore').trigger('click')
    expect(vm.draft).toMatchObject({ system_prompt: 'Bản cũ', name: 'Bot nợ' })
    expect(shown(wrapper)).toEqual(['ag_section_general'])
    expect(vm.dirty).toBe(true)
    expect(mocks.put).not.toHaveBeenCalled()
  })

  it('puts a whole version back in the draft', async () => {
    mocks.get.mockImplementation(routeGet({ [`${AGENT_URL}/revisions`]: { revisions: [{
      ...versions[1], complete: true, audience: 'staff', runtime: 'native', langflow_flow_id: '', provider: 'openai', model: 'm-1',
      tools: ['lookup_debt', 'gone_tool'], knowledge_tags: ['no'], options: { playbooks: { 'nhac-no': { description: 'Nhắc nợ', content: 'Nhắc nhẹ.' } } },
    }] } }))
    const { wrapper, vm } = await openVersions()
    expect(has(wrapper, 'revision-partial')).toBe(false)
    expect(at(wrapper, 'revision-other-fields').text()).toContain('ag_revision_field_playbooks')
    // Without the tool catalog every tool would look retired.
    await wrapper.setProps({ catalog: [] })
    expect(at(wrapper, 'revision-restore').attributes('disabled')).toBeDefined()
    await wrapper.setProps({ catalog })
    await at(wrapper, 'revision-restore').trigger('click')
    expect(vm.draft).toMatchObject({ audience: 'staff', runtime: 'native', model: 'm-1', knowledge_tags: ['no'], is_active: true, tools: ['lookup_debt'] })
    expect(vm.draft.options.playbooks['nhac-no'].content).toBe('Nhắc nhẹ.')
  })

  it('drops the versions of an agent that is no longer open', async () => {
    let answer: (value: unknown) => void = () => {}
    const route = routeGet({ '/tenants/tenant-1/ai-agents/a1': { ...debtAgent, id: 'a1' }, '/tenants/tenant-1/ai-agents/a1/revisions': { revisions: [] } })
    mocks.get.mockImplementation((url: string) => url.endsWith('/a3/revisions') ? new Promise(resolve => { answer = resolve }) : route(url))
    const { wrapper } = await openVersions()
    await wrapper.setProps({ agentId: 'a1' })
    await flushPromises()
    answer({ data: { revisions: versions } })
    await at(wrapper, 'agent-section-revisions').trigger('click')
    await flushPromises()
    expect((wrapper.getComponent(AgentRevisionsSection).vm as any).revisions).toEqual([])
    expect(wrapper.text()).toContain('ag_revisions_empty')
  })

  it('can load the versions again after a failure', async () => {
    mocks.get.mockImplementation((url: string) => url.endsWith('/revisions') ? Promise.reject(new Error('x')) : routeGet()(url))
    const { wrapper } = await openVersions()
    expect(wrapper.text()).toContain('ag_load_failed')
    mocks.get.mockImplementation(routeGet())
    await (wrapper.getComponent(AgentRevisionsSection).vm as any).load()
    await flushPromises()
    expect(has(wrapper, 'revision-0')).toBe(true)
  })
})

describe('Agent editor: website access', () => {
  const grantURL = '/tenants/tenant-1/browser-tasks/agents/a3'
  const openWithAccess = async () => {
    mocks.get.mockImplementation(routeGet({
      [grantURL]: { version: 'v1', runtime: 'langflow', enabled: false, entries: [], tools: [], flow_id: '', sites: [], tenant_enabled: true, open_sites: true },
    }))
    const { wrapper, vm } = await open({ agentId: 'a3' }, { BrowserAgentSettings: false })
    return { wrapper, vm, access: wrapper.getComponent(BrowserAgentSettings).vm as any }
  }

  it('is not shown to someone who may not manage it', async () => {
    useAuthStore().tenantPerms = { role: 'member', permissions: { ai_agents: 'rw' } }
    const { wrapper } = await open({ agentId: 'a3' })
    expect(groups(wrapper)).not.toContain('browser')
  })

  it('keeps the edits across sections and protects closing', async () => {
    const { wrapper, vm, access } = await openWithAccess()
    access.grant.tools = ['browser_click']
    await at(wrapper, 'agent-section-revisions').trigger('click')
    await at(wrapper, 'agent-section-tools').trigger('click')
    expect((wrapper.getComponent(BrowserAgentSettings).vm as any).grant.tools).toEqual(['browser_click'])
    expect(at(wrapper, 'agent-unsaved').text()).toContain('ag_field_tools')
    vm.requestClose()
    expect(vm.confirmDiscard).toBe(true)
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
  })

  it('is saved by the Save button of the agent, without a new version of an unchanged agent', async () => {
    const { wrapper, vm, access } = await openWithAccess()
    mocks.put.mockResolvedValue({ data: { version: 'v2' } })
    access.grant.tools = ['browser_click']
    await vm.save()
    expect(mocks.put).toHaveBeenCalledExactlyOnceWith(grantURL, expect.objectContaining({ version: 'v1', tools: ['browser_click'] }))
    expect(wrapper.emitted('grant-saved')).toHaveLength(1)
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([false])
  })

  it('saves the agent first and stays open when only the access fails', async () => {
    const { wrapper, vm, access } = await openWithAccess()
    mocks.put.mockImplementation(async (url: string) => {
      if (url === grantURL) throw { response: { status: 500, data: { message: 'Không lưu được.' } } }
      return { data: { id: 'a3', name: 'Bot nợ' } }
    })
    vm.draft.system_prompt = 'sửa'
    access.grant.tools = ['browser_click']
    await vm.save()
    expect(mocks.put.mock.calls.map(call => call[0])).toEqual([AGENT_URL, grantURL])
    expect(wrapper.emitted('saved')).toHaveLength(1)
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect(wrapper.emitted('notify')?.at(-1)?.[1]).toBe('error')
    expect(vm.dirty).toBe(false)
    expect(access.grantDirty).toBe(true)
  })

  it('checks the access before it saves anything, and shows what is wrong', async () => {
    const { wrapper, vm, access } = await openWithAccess()
    vm.draft.system_prompt = 'sửa'
    access.grant.entries = ['https://gone.example.com']
    await vm.save()
    await flushPromises()
    expect(access.errors.entries).toBeTruthy()
    expect(shown(wrapper)).toEqual(['ag_field_tools'])
    expect(openPanels(wrapper)).toContain('browser_mcp')
    expect(mocks.put).not.toHaveBeenCalled()
  })

  it('can be closed while a connection test runs, but not saved', async () => {
    const { vm, access } = await openWithAccess()
    access.testing = true
    vm.draft.system_prompt = 'sửa'
    await vm.save()
    expect(mocks.put).not.toHaveBeenCalled()
    vm.requestClose()
    expect(vm.confirmDiscard).toBe(true)
  })

  it('asks before a new runtime drops the edited access', async () => {
    const { wrapper, vm, access } = await openWithAccess()
    access.grant.tools = ['browser_click']
    vm.draft.runtime = 'native'
    await flushPromises()
    expect(access.runtimeChanged).toBe(true)
    await vm.save()
    expect(vm.confirmDiscard).toBe(true)
    expect(mocks.put).not.toHaveBeenCalled()
    await at(wrapper, 'agent-discard').trigger('click')
    await flushPromises()
    expect(mocks.put).toHaveBeenCalledExactlyOnceWith(AGENT_URL, expect.anything())
  })
})
