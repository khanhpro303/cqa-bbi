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
    expect(tools.sections.map((s: any) => [s.key, s.tasks.length])).toEqual([['orders', 2], ['internal_finance', 1], ['general', 1]])
    // The header counts what its sections show, the row that leads elsewhere too.
    expect(tools.total).toBe(4)
    expect(tools.customized).toBe(1)
    expect(tools.sections.reduce((n: number, s: any) => n + s.customized, 0)).toBe(1)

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

  it('searches the names of the sections and the parts of the system, not the name of the group', async () => {
    const wrapper = await mountCard([order, sepay])
    const vm = wrapper.vm as any
    const found = async (q: string) => { vm.search = q; await flushPromises(); return vm.groups.flatMap((g: any) => g.tasks.map((row: any) => row.prompt.key)) }
    expect(await found('group_bot')).toEqual([])
    expect(await found('31 ngày')).toEqual(['tool_lookup_order', 'tool_sepay_list_transactions'])
    expect(await found('ag_group_orders')).toEqual(['tool_lookup_order'])
    expect(await found('task_prompt_group_bot')).toEqual(['tool_lookup_order', 'tool_sepay_list_transactions'])
  })

  it('keeps the sections open while searching or filtering, and the groups open until both end', async () => {
    const wrapper = await mountCard([delivery, order])
    const vm = wrapper.vm as any
    vm.search = 'lookup'
    await flushPromises()
    const head = () => wrapper.get('[data-testid="task-prompt-tools-orders"]')
    await head().trigger('click')
    expect(head().attributes('aria-expanded')).toBe('true')
    expect(head().find('.tool-head-arrow').exists()).toBe(false)
    await wrapper.get('[data-testid="task-prompt-changed-only"]').trigger('click')
    vm.search = ''
    await flushPromises()
    expect(vm.openGroups).toEqual(['chatbot'])
    await wrapper.get('[data-testid="task-prompt-changed-only"]').trigger('click')
    expect(vm.openGroups).toEqual([])
    vm.openGroups = ['bot_tools']
    await flushPromises()
    // The click made while searching opened nothing for later.
    expect(head().attributes('aria-expanded')).toBe('false')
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
    await flushPromises()
    expect(vm.missingRequired).toEqual(['{gioi_han}'])
    expect(wrapper.get('[data-testid="task-prompt-tool-parts"]').text()).toContain('task_prompt_tool_part_missing')
    // As engine.fillToolText adds it.
    expect(wrapper.get('[data-testid="task-prompt-preview"]').text()).toBe('Tra đơn khi khách hỏi.\nGiới hạn khoảng ngày: tối đa 31 ngày mỗi lần')
    vm.draft = 'Tra đơn khi khách hỏi. {gioi_han}'
    await vm.saveDraft()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai-prompts/tool_lookup_order', { value: 'Tra đơn khi khách hỏi. {gioi_han}' })
  })
})

describe('the editor of a tool text', () => {
  it('says what it is about and which tools, not a condition to run', async () => {
    const wrapper = await mountCard([{ ...order, run_when: 'mô tả' }])
    const vm = wrapper.vm as any
    vm.openEditor(vm.prompts[0])
    await flushPromises()
    expect(wrapper.get('[data-testid="task-prompt-editor-about"]').text()).toContain('lookup_order')
    expect(wrapper.text()).not.toContain('task_prompt_run_when')
    expect(wrapper.find('[data-testid="task-prompt-preview-open"]').exists()).toBe(false)
  })

  it('leads from the fixed part of a prompt to the tool texts in it', async () => {
    const cart: TaskPrompt = { ...delivery, key: 'chatbot_order_cart', title: 'Lên đơn', describes_tools: [], changed_base: undefined, format: '{{tool_lookup_order}}\n\nGIỎ:\n{{cart}}' }
    const wrapper = await mountCard([cart, { ...order, value: 'Tra đơn {{cart}}.' }])
    const vm = wrapper.vm as any
    vm.openEditor(vm.prompts[0])
    await flushPromises()
    // The company's own words, with the part they lack after them, as the bot reads them.
    expect(wrapper.get('[data-testid="task-prompt-fixed"]').text()).toBe('Tra đơn {{cart}}.\nGiới hạn khoảng ngày: tối đa 31 ngày mỗi lần\n\nGIỎ:\n{{cart}}')
    await wrapper.get('[data-testid="task-prompt-fixed-tool_lookup_order"]').trigger('click')
    expect(vm.editing.key).toBe('tool_lookup_order')
  })

  it('says which tools a prompt of another group words', async () => {
    const wrapper = await mountCard([{ ...delivery, run_when: 'mô tả' }])
    const vm = wrapper.vm as any
    vm.openEditor(vm.prompts[0])
    await flushPromises()
    expect(wrapper.get('[data-testid="task-prompt-editor-about"]').text()).toContain('lookup_delivery')
    expect(wrapper.text()).not.toContain('task_prompt_run_when')
  })

  it('warns when an edit makes a description too long for some providers', async () => {
    const long = 'a'.repeat(1100)
    const wrapper = await mountCard([order, { ...order, key: 'tool_rules_orders' }, { ...order, key: 'tool_sepay_guide' },
      { ...order, key: 'tool_find_customer', placeholders: [], required: [] }, { ...order, key: 'tool_draw_chart', default: long + 'bcd {gioi_han}' }])
    const vm = wrapper.vm as any
    // Not for a text that stands in a prompt, or that the app wrote as long.
    for (const [index, warned] of [[0, true], [1, false], [2, false], [3, true], [4, false]] as const) {
      vm.openEditor(vm.prompts[index])
      vm.draft = long + ' {gioi_han}'
      await flushPromises()
      expect(wrapper.find('[data-testid="task-prompt-too-long"]').exists(), String(index)).toBe(warned)
    }
  })

  it('lets a reader see the parts and neither insert nor save', async () => {
    const wrapper = await mountCard([order], false)
    const vm = wrapper.vm as any
    vm.openEditor(vm.prompts[0])
    await flushPromises()
    await wrapper.get('[data-testid="task-prompt-part-gioi_han"]').trigger('click')
    expect(vm.draft).toBe(order.value)
    expect(wrapper.get('[data-testid="task-prompt-tool-parts"]').text()).toContain('task_prompt_tool_parts_hint_read')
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
    expect(panel.props()).toMatchObject({ before: 'Tra bảng kê.\nBản cũ.', after: 'Tra bảng kê.\nBản mới.', canWrite: true, draft: 'mine', added: [] })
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
    await flushPromises()
    expect(vm.draft).toBe('Tra bảng kê.\nBản mới.')
    expect(wrapper.getComponent(ChangedDefault).props('draft')).toBe('default')
    expect(mocks.put).not.toHaveBeenCalled()
    await vm.saveDraft()
    expect(vm.prompts[0].customized).toBe(false)
  })

  it('never saves over the text of the company when it is kept', async () => {
    const wrapper = await mountCard([delivery])
    const vm = wrapper.vm as any
    vm.openEditor(vm.prompts[0])
    await flushPromises()
    const panel = wrapper.getComponent(ChangedDefault)
    panel.vm.$emit('take')
    await flushPromises()
    panel.vm.$emit('back')
    expect(vm.draft).toBe('Bản của công ty.')
    panel.vm.$emit('take')
    panel.vm.$emit('keep')
    await flushPromises()
    expect(mocks.put).toHaveBeenCalledExactlyOnceWith('/tenants/tenant-1/settings/ai-prompts/chatbot_delivery_tool', { value: 'Bản của công ty.' })
  })

  it('says which parts the new default adds, and can still keep the text', async () => {
    const wrapper = await mountCard([{ ...order, value: 'Tra đơn.', customized: true, changed_base: 'Tra đơn của khách.' }])
    const vm = wrapper.vm as any
    vm.openEditor(vm.prompts[0])
    await flushPromises()
    const panel = wrapper.getComponent(ChangedDefault)
    expect(panel.props('added')).toEqual(['Giới hạn khoảng ngày'])
    panel.vm.$emit('keep')
    await flushPromises()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai-prompts/tool_lookup_order', { value: 'Tra đơn.' })
  })

  it('says what an edit still lacks, and that the bot reads the default meanwhile', async () => {
    const wrapper = await mountCard([{ ...delivery, required: ['[ẢNH]'] }])
    const vm = wrapper.vm as any
    vm.openEditor(vm.prompts[0])
    await flushPromises()
    const panel = wrapper.getComponent(ChangedDefault)
    expect(panel.props()).toMatchObject({ unused: ['[ẢNH]'], missing: ['[ẢNH]'], draft: 'mine' })
    vm.draft = 'Bản của công ty. [ẢNH]'
    await flushPromises()
    expect(panel.props()).toMatchObject({ unused: ['[ẢNH]'], missing: [], draft: 'typed' })
  })

  it('offers nothing to keep while the bot reads the default', () => {
    const wrapper = shallowMount(ChangedDefault, {
      props: { before: 'Cũ.', after: 'Mới.', canWrite: true, saving: false, draft: 'mine', added: [], unused: ['[ẢNH]'], missing: ['[ẢNH]'] },
      global: { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true },
    })
    expect(wrapper.text()).toContain('task_prompt_unused')
    expect(wrapper.text()).not.toContain('task_prompt_new_default_in_use')
    expect(wrapper.find('[data-testid="changed-default-keep"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="changed-default-take"]').exists()).toBe(true)
  })

  it('keeps numbered steps whole and names a change of layout', () => {
    const show = (before: string, after: string) => shallowMount(ChangedDefault, {
      props: { before, after, canWrite: true, saving: false, draft: 'mine', added: [], unused: [], missing: [] },
      global: { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true },
    })
    const steps = show('1. Tra đơn. 2. Trả lời.', '1. Tra đơn. 2. Tra công nợ. 3. Trả lời.')
    expect(steps.findAll('.is-add').map(line => line.text())).toEqual(['+ 2. Tra công nợ.', '+ 3. Trả lời.'])
    expect(steps.findAll('.is-del').map(line => line.text())).toEqual(['− 2. Trả lời.'])
    expect(show('Câu một. Câu hai.', 'Câu một.\nCâu hai.').text()).toContain('task_prompt_new_default_layout')
  })

  it('compares one long paragraph by sentence', () => {
    const wrapper = shallowMount(ChangedDefault, {
      props: { before: 'Câu một. Câu hai? Hỏi "cái nào?" rồi chờ.', after: 'Câu một. Câu hai rưỡi? Hỏi "cái nào?" rồi chờ.', canWrite: true, saving: false, draft: 'mine', added: [], unused: [], missing: [] },
      global: { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true },
    })
    expect(wrapper.findAll('.is-del').map(line => line.text())).toEqual(['− Câu hai?'])
    expect(wrapper.findAll('.is-add').map(line => line.text())).toEqual(['+ Câu hai rưỡi?'])
  })

  it('shows the changed lines, without buttons to who may only read', () => {
    const show = (canWrite: boolean) => shallowMount(ChangedDefault, {
      props: { before: 'Tra bảng kê.\nBản cũ.', after: 'Tra bảng kê.\nBản mới.', canWrite, saving: false, draft: 'mine', added: [], unused: [], missing: [] },
      global: { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true },
    })
    const reader = show(false)
    expect(reader.get('.is-del').text()).toContain('Bản cũ.')
    expect(reader.get('.is-add').text()).toContain('Bản mới.')
    expect(reader.find('[data-testid="changed-default-keep"]').exists()).toBe(false)
    expect(reader.text()).toContain('task_prompt_new_default_reader')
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
