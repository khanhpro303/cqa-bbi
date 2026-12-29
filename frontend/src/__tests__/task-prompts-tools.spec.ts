// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import TaskPromptsCard, { type TaskPrompt } from '../components/TaskPromptsCard.vue'
import ChangedDefault from '../components/ai-engines/ChangedDefault.vue'
import vi_ from '../i18n/ai-agents-vi'
import en_ from '../i18n/ai-agents-en'
import { TOOL_GROUP_ICONS } from '../components/ai-agents/agentRules'
import { providerLogo } from '../utils/providerLogo'

const mocks = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn(), delete: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string, params?: Record<string, unknown>) => params ? `${key}:${Object.values(params).join(',')}` : key }) }))

const toolText = (key: string, tools: string[], group: string, more: Partial<TaskPrompt> = {}): TaskPrompt => ({
  key, group: 'bot_tools', kind: 'tool', title: key, description: 'mô tả', format: '', scope: 'tool', tools, describes_tools: tools, tool_group: group,
  default: 'Tra đơn của khách. {gioi_han}', value: 'Tra đơn của khách. {gioi_han}', customized: false, required: ['{gioi_han}'],
  placeholders: [{ name: 'gioi_han', description: 'Giới hạn khoảng ngày', example: 'tối đa 31 ngày mỗi lần' }], ...more,
})
const order = toolText('tool_lookup_order', ['lookup_order'], 'orders')
const sepay = toolText('tool_sepay_list_transactions', ['sepay_list_transactions'], 'internal_finance', { title: 'SePay: tìm giao dịch' })
const routing = toolText('tool_routing', ['lookup_order', 'lookup_debt', 'search_products', 'inventory_by_sku', 'inventory_by_line'], '')
// Edited in the app before; its default changed since.
const delivery: TaskPrompt = {
  key: 'chatbot_delivery_tool', group: 'chatbot', title: 'Tra bảng kê giao hàng', description: 'mô tả', format: '', scope: 'tool', tools: ['lookup_delivery'],
  describes_tools: ['lookup_delivery'], tool_group: 'orders', default: 'Tra bảng kê.\nBản mới.', value: 'Bản của công ty.', customized: true, changed_base: 'Tra bảng kê.\nBản cũ.',
}

async function mountCard(list: TaskPrompt[], canWrite = true) {
  mocks.get.mockReset().mockResolvedValue({ data: { data: list, can_write: canWrite } })
  mocks.put.mockReset().mockImplementation(async (url: string, body: { value: string }) => {
    const found = list.find(p => url.endsWith(p.key))!
    return { data: { ...found, value: body.value, customized: body.value !== found.default, changed_base: undefined } }
  })
  const wrapper = shallowMount(TaskPromptsCard, {
    props: { tenantId: 'tenant-1' },
    global: { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true },
  })
  await flushPromises()
  return wrapper
}

describe('texts of the bot tools', () => {
  beforeEach(() => { document.body.innerHTML = '' })

  it('files them by tool group and leads to a tool worded elsewhere', async () => {
    const wrapper = await mountCard([delivery, order, sepay, routing])
    const vm = wrapper.vm as any
    const tools = vm.groups.find((g: any) => g.key === 'bot_tools')
    expect(tools.sections.map((s: any) => [s.key, s.tasks.length])).toEqual([['general', 1], ['orders', 2], ['internal_finance', 1]])
    // The row that leads elsewhere is not counted twice.
    expect(tools.total).toBe(3)
    expect(tools.customized).toBe(0)

    expect(wrapper.find('[data-testid="task-prompt-tool_lookup_order"]').exists()).toBe(false)
    await wrapper.get('[data-testid="task-prompt-tools-orders"]').trigger('click')
    expect(wrapper.get('[data-testid="task-prompt-tools-orders"]').attributes('aria-expanded')).toBe('true')
    expect(wrapper.get('[data-testid="task-prompt-tool_lookup_order"]').text()).toContain('lookup_order')
    const link = wrapper.get('[data-testid="task-prompt-link-chatbot_delivery_tool"]')
    expect(link.text()).toContain('task_prompt_in_group:task_prompt_group_chatbot')
    await link.trigger('click')
    expect(vm.editing.key).toBe('chatbot_delivery_tool')
  })

  it('finds a text by the code of its tool and opens the section', async () => {
    const wrapper = await mountCard([order, sepay])
    const vm = wrapper.vm as any
    vm.search = 'sepay_list'
    await flushPromises()
    expect(vm.openGroups).toEqual(['bot_tools'])
    const row = wrapper.get('[data-testid="task-prompt-tool_sepay_list_transactions"]')
    expect(row.get('img').attributes('src')).toBe('/assets/sepay-blue.svg')
    expect(wrapper.find('[data-testid="task-prompt-tool_lookup_order"]').exists()).toBe(false)
  })

  it('shows what the bot will read and does not save without a part of the system', async () => {
    const wrapper = await mountCard([order])
    const vm = wrapper.vm as any
    vm.openEditor(vm.prompts[0])
    await flushPromises()
    expect(vm.isTool).toBe(true)
    expect(wrapper.get('[data-testid="task-prompt-tool-parts"]').text()).toContain('Giới hạn khoảng ngày')
    expect(wrapper.find('[data-testid="task-prompt-required"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="task-prompt-preview"]').text()).toBe('Tra đơn của khách. tối đa 31 ngày mỗi lần')
    vm.draft = 'Tra đơn khi khách hỏi.'
    expect(vm.missingRequired).toEqual(['{gioi_han}'])
    vm.draft = 'Tra đơn khi khách hỏi. {gioi_han}'
    await vm.saveDraft()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai-prompts/tool_lookup_order', { value: 'Tra đơn khi khách hỏi. {gioi_han}' })
  })
})

describe('a default that changed after an edit', () => {
  it('says so, filters to those prompts and keeps the text of the company', async () => {
    const wrapper = await mountCard([delivery, order])
    const vm = wrapper.vm as any
    expect(wrapper.get('[data-testid="task-prompt-changed-notice"]').text()).toContain('task_prompt_new_default_notice:1')
    await wrapper.get('[data-testid="task-prompt-changed-only"]').trigger('click')
    expect(vm.groups.map((g: any) => g.key)).toEqual(['chatbot'])
    vm.openEditor(vm.prompts[0])
    await flushPromises()
    const panel = wrapper.getComponent(ChangedDefault)
    expect(panel.props()).toMatchObject({ before: 'Tra bảng kê.\nBản cũ.', after: 'Tra bảng kê.\nBản mới.', canWrite: true, keepDisabled: false })
    panel.vm.$emit('keep')
    await flushPromises()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai-prompts/chatbot_delivery_tool', { value: 'Bản của công ty.' })
    expect(vm.changedCount).toBe(0)
    expect(vm.onlyChanged).toBe(false)
    expect(wrapper.find('[data-testid="task-prompt-changed-notice"]').exists()).toBe(false)
  })

  it('puts the new default in the editor and saves only on Save', async () => {
    const wrapper = await mountCard([delivery])
    const vm = wrapper.vm as any
    vm.openEditor(vm.prompts[0])
    await flushPromises()
    wrapper.getComponent(ChangedDefault).vm.$emit('take')
    expect(vm.draft).toBe('Tra bảng kê.\nBản mới.')
    expect(mocks.put).not.toHaveBeenCalled()
    await vm.saveDraft()
    expect(vm.prompts[0].customized).toBe(false)
  })

  it('shows the changed lines, without buttons to who may only read', () => {
    const show = (canWrite: boolean) => shallowMount(ChangedDefault, {
      props: { before: 'Tra bảng kê.\nBản cũ.', after: 'Tra bảng kê.\nBản mới.', canWrite, saving: false, keepDisabled: false },
      global: { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true },
    })
    const reader = show(false)
    expect(reader.get('.is-del').text()).toContain('Bản cũ.')
    expect(reader.get('.is-add').text()).toContain('Bản mới.')
    expect(reader.find('[data-testid="changed-default-keep"]').exists()).toBe(false)
    expect(show(true).find('[data-testid="changed-default-take"]').exists()).toBe(true)
  })

  it('says nothing when no default changed', async () => {
    const wrapper = await mountCard([order, { ...delivery, changed_base: undefined }])
    expect(wrapper.find('[data-testid="task-prompt-changed-notice"]').exists()).toBe(false)
  })
})

describe('names around the texts', () => {
  it('names every tool group in both languages', () => {
    for (const group of Object.keys(TOOL_GROUP_ICONS)) {
      expect((vi_ as Record<string, string>)[`ag_group_${group}`], group).toBeTruthy()
      expect((en_ as Record<string, string>)[`ag_group_${group}`], group).toBeTruthy()
    }
  })

  it('shows the logo of the outside system a name mentions', () => {
    expect(providerLogo('Tìm trong kho Google Drive (chat trên app)')).toBe('/assets/brand/google-drive-logo.svg')
    expect(providerLogo('Tra nhóm Zalo nội bộ')).toBe('/assets/brand/zalo-logo.svg')
    expect(providerLogo('Tra đơn hàng')).toBe('')
  })
})
