// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, shallowMount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import TaskPromptsCard from '../components/TaskPromptsCard.vue'

const mocks = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn(), delete: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key, locale: { value: 'vi' } }) }))

const prompt = (key: string, group: string, customized = false) => ({
  key, group, title: key, description: 'd', default: `default ${key}`, format: group === 'erp' ? 'kw: {{keyword}}' : '',
  value: customized ? `custom ${key}` : `default ${key}`, customized, rule_eligible: true, run_when: `điều kiện ${key}`,
})

async function mountCard() {
  const wrapper = shallowMount(TaskPromptsCard, {
    props: { tenantId: 'tenant-1' },
    global: { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true },
  })
  await flushPromises()
  return wrapper
}

describe('TaskPromptsCard', () => {
  beforeEach(() => {
    mocks.get.mockReset().mockResolvedValue({ data: { data: [
      prompt('chat_memory_summary', 'chat_memory', true),
      prompt('chat_memory_issues', 'chat_memory'),
      prompt('erp_product_code_match', 'erp'),
    ] } })
    mocks.put.mockReset().mockImplementation(async (_url: string, body: { value: string }) => ({
      data: { ...prompt('chat_memory_issues', 'chat_memory', true), value: body.value },
    }))
    mocks.post.mockReset()
    mocks.delete.mockReset()
  })

  it('finds engine prompts inside their task groups and keeps them out of the task API', async () => {
    mocks.get.mockResolvedValueOnce({ data: { data: [prompt('helper', 'chatbot')] } })
    const view = await mountCard()
    await view.setProps({ enginePrompts: [
      { key: 'messenger_insights', group: 'crm', title: 'Messenger', value: 'Hội thoại', description: '', hint: '', default: '', readonly: true },
      { key: 'crm_analysis', group: 'crm', title: 'CRM', value: 'Phân tích Zalo', description: '', hint: '', default: '', readonly: false },
    ] })
    const vm = view.vm as any
    expect(vm.groups.map((group: { key: string }) => group.key)).toEqual(['chatbot', 'crm'])
    vm.openGroups = ['crm']
    await flushPromises()
    expect(view.get('[data-testid="task-prompt-group-crm"]').text()).toContain('Messenger')
    vm.search = 'phan tich zalo'
    await flushPromises()
    expect(vm.openGroups).toEqual(['crm'])
    await view.get('[data-testid="engine-prompt-crm_analysis"]').trigger('click')
    expect(view.emitted('open-engine-prompt')).toEqual([['crm_analysis']])
    expect(vm.editorOpen).toBe(false)
    expect(mocks.put).not.toHaveBeenCalled()
    view.unmount()
  })

  it('lists prompts by group and saves an edited prompt', async () => {
    const wrapper = await mountCard()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai-prompts')
    expect(wrapper.find('[data-testid="task-prompt-chat_memory_summary"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="task-prompt-erp_product_code_match"]').exists()).toBe(true)

    const vm = wrapper.vm as any
    vm.openEditor(vm.prompts[1])
    expect(vm.draft).toBe('default chat_memory_issues')
    vm.draft = 'Chỉ báo khi khách khiếu nại.'
    await vm.saveDraft()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai-prompts/chat_memory_issues', { value: 'Chỉ báo khi khách khiếu nại.' })
    expect(vm.prompts[1].customized).toBe(true)
    expect(vm.editorOpen).toBe(false)
  })

  it('keeps the save button off while a required marker is missing and explains a refused save', async () => {
    mocks.get.mockResolvedValueOnce({ data: { data: [
      { ...prompt('personal_zalo_handover', 'personal_zalo'), required: ['[CQA_REQUEST_HUMAN_REVIEW]'], default: 'trả [CQA_REQUEST_HUMAN_REVIEW]', value: 'trả [CQA_REQUEST_HUMAN_REVIEW]' },
    ] } })
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    vm.openEditor(vm.prompts[0])
    expect(vm.missingRequired).toEqual([])
    vm.draft = 'Báo nhân viên khi cần.'
    expect(vm.missingRequired).toEqual(['[CQA_REQUEST_HUMAN_REVIEW]'])

    mocks.put.mockRejectedValueOnce({ response: { data: { error: 'prompt_missing_required', missing: ['[CQA_REQUEST_HUMAN_REVIEW]'] } } })
    await vm.saveDraft()
    expect(vm.editorOpen).toBe(true)
  })

  it('filters prompts by search text and opens the matching groups', async () => {
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    expect(vm.groups.map((g: any) => g.key)).toEqual(['chat_memory', 'erp'])
    expect(vm.groups[0].customized).toBe(1)
    vm.search = 'product_code'
    await flushPromises()
    expect(vm.groups.map((g: any) => g.key)).toEqual(['erp'])
    expect(vm.openGroups).toEqual(['erp'])
  })
})

describe('TaskPromptsCard custom rules', () => {
  beforeEach(() => {
    mocks.get.mockReset().mockResolvedValue({ data: {
      data: [
        prompt('chat_memory_summary', 'chat_memory'),
        prompt('chat_memory_issues', 'chat_memory'),
        prompt('erp_product_code_match', 'erp'),
        { ...prompt('alert_message', 'alerts'), kind: 'message', rule_eligible: false },
      ],
      rules: [{ id: 'rule-1', group: 'chat_memory', task_key: 'chat_memory_summary', title: 'Giữ tên SKU', value: 'Không rút gọn SKU.', disabled: false, position: 0 }],
      can_write: true,
      rule_character_limit: 4000,
    } })
    mocks.put.mockReset().mockImplementation(async (_url: string, body: any) => ({
      data: { id: 'rule-1', group: 'erp', ...body },
    }))
    mocks.post.mockReset().mockImplementation(async (_url: string, body: any) => ({
      data: { id: 'rule-2', group: 'chat_memory', ...body },
    }))
    mocks.delete.mockReset().mockResolvedValue({ status: 204 })
  })

  it('lists rules in their task group and excludes message templates from targets', async () => {
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    expect(wrapper.find('[data-testid="task-prompt-rule-rule-1"]').exists()).toBe(true)
    expect(vm.groups.find((g: any) => g.key === 'chat_memory').customized).toBe(1)
    expect(vm.ruleGroupOptions.map((option: any) => option.value)).toEqual(['chat_memory', 'erp'])

    vm.ruleGroup = 'alerts'
    await flushPromises()
    expect(vm.ruleTaskOptions).toEqual([])
  })

  it('creates a rule for the selected task', async () => {
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    vm.openRuleCreator()
    vm.ruleGroup = 'chat_memory'
    vm.ruleTaskKey = 'chat_memory_issues'
    vm.ruleTitle = 'Ưu tiên lỗi giao hàng'
    vm.ruleValue = 'Luôn nêu mã vận đơn nếu có.'
    expect(vm.canSaveRule).toBe(true)

    await vm.saveRule()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai-prompt-rules', {
      group: 'chat_memory', task_key: 'chat_memory_issues', tools: [], title: 'Ưu tiên lỗi giao hàng', value: 'Luôn nêu mã vận đơn nếu có.', disabled: false, position: 1,
    })
    expect(vm.rules.some((rule: any) => rule.id === 'rule-2')).toBe(true)
    expect(vm.ruleEditorOpen).toBe(false)
  })

  it('updates and deletes an existing rule', async () => {
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    const item = vm.groups[0].tasks[0].rules[0]
    vm.openRuleEditor(item)
    vm.ruleGroup = 'erp'
    vm.ruleTaskKey = 'erp_product_code_match'
    vm.ruleTitle = 'Giữ nguyên mã'
    vm.ruleValue = 'Không thay mã SKU.'
    await vm.saveRule()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai-prompt-rules/rule-1', {
      group: 'erp', task_key: 'erp_product_code_match', tools: [], title: 'Giữ nguyên mã', value: 'Không thay mã SKU.', disabled: false, position: 0,
    })

    vm.openRuleEditor({ ...vm.rules[0], type: 'rule', key: 'rule-rule-1', description: '', customized: true })
    await vm.deleteRule()
    expect(mocks.delete).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai-prompt-rules/rule-1')
    expect(vm.rules).toEqual([])
  })

  it('ignores a rule save that finishes after the tenant changes', async () => {
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    vm.openRuleEditor(vm.groups[0].tasks[0].rules[0])

    let finishSave!: (result: { data: typeof vm.rules[number] }) => void
    const lateRule = { ...vm.rules[0], title: 'Quy tắc tenant cũ' }
    mocks.put.mockReturnValueOnce(new Promise(resolve => { finishSave = resolve }))
    const saving = vm.saveRule()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai-prompt-rules/rule-1', expect.any(Object))

    mocks.get.mockResolvedValueOnce({ data: { data: [prompt('erp_product_code_match', 'erp')], rules: [], can_write: true } })
    await wrapper.setProps({ tenantId: 'tenant-2' })
    await flushPromises()
    expect(vm.ruleEditorOpen).toBe(false)
    expect(vm.rules).toEqual([])

    finishSave({ data: lateRule })
    await saving
    expect(vm.rules).toEqual([])
    expect(vm.groups.map((group: any) => group.key)).toEqual(['erp'])
  })

  it('nests sorted rules below their task and keeps the parent when a rule matches search', async () => {
    mocks.get.mockResolvedValueOnce({ data: {
      data: [prompt('chat_memory_summary', 'chat_memory')],
      rules: [
        { id: 'later', group: 'chat_memory', task_key: 'chat_memory_summary', title: 'Quy tắc sau', value: 'nội dung', disabled: false, position: 9 },
        { id: 'first', group: 'chat_memory', task_key: 'chat_memory_summary', title: 'Ưu tiên đặc biệt', value: 'nội dung', disabled: true, position: 1 },
      ],
      can_write: true, rule_character_limit: 4000,
    } })
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    expect(vm.groups[0].tasks[0].rules.map((rule: any) => rule.id)).toEqual(['first', 'later'])
    vm.search = 'đặc biệt'
    await flushPromises()
    expect(vm.groups[0].tasks[0].prompt.key).toBe('chat_memory_summary')
    expect(wrapper.find('[data-testid="task-prompt-rule-count-chat_memory_summary"]').exists()).toBe(true)
  })

  it('uses the server write permission and enforces the per-task character budget', async () => {
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    expect(vm.canWrite).toBe(true)
    vm.openRuleEditor(vm.rules[0])
    vm.ruleTitle = 'T'
    vm.ruleValue = 'x'.repeat(3997)
    expect(vm.ruleCharacterTotal).toBe(4001)
    expect(vm.canSaveRule).toBe(false)
    vm.ruleDisabled = true
    expect(vm.ruleCharacterTotal).toBe(0)
    expect(vm.canSaveRule).toBe(false)

    mocks.get.mockResolvedValueOnce({ data: { data: [prompt('chat_memory_summary', 'chat_memory')], rules: [], can_write: false } })
    await wrapper.setProps({ tenantId: 'tenant-read-only' })
    await flushPromises()
    expect(vm.canWrite).toBe(false)
    expect(wrapper.find('[data-testid="task-prompt-rule-add"]').exists()).toBe(false)
  })

  it('loads the saved complete prompt and ignores a preview from the previous tenant', async () => {
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    vm.openEditor(vm.prompts[0])
    mocks.get.mockResolvedValueOnce({ data: { prompt: 'prompt đã lưu' } })
    await vm.openFullPreview('chat_memory_summary')
    expect(mocks.get).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai-prompts/chat_memory_summary/preview')
    expect(vm.previewText).toBe('prompt đã lưu')

    let finishPreview!: (value: any) => void
    mocks.get.mockReturnValueOnce(new Promise(resolve => { finishPreview = resolve }))
    const pending = vm.openFullPreview('chat_memory_summary')
    mocks.get.mockResolvedValueOnce({ data: { data: [prompt('erp_product_code_match', 'erp')], rules: [], can_write: false } })
    await wrapper.setProps({ tenantId: 'tenant-2' })
    await flushPromises()
    finishPreview({ data: { prompt: 'tenant cũ' } })
    await pending
    expect(vm.previewText).toBe('')
  })

  it('loads rule history newest first and refills the draft from a selected version', async () => {
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    mocks.get.mockResolvedValueOnce({ data: { data: [
      { id: 'newer', created_at: '2026-12-02T08:00:00Z', rule: { ...vm.rules[0], title: 'Bản mới', value: 'Nội dung mới', disabled: false, position: 2 } },
      { id: 'older', created_at: '2026-12-01T08:00:00Z', rule: { ...vm.rules[0], title: 'Bản cũ', value: 'Nội dung cũ', disabled: true, position: 5 } },
    ] } })
    vm.openRuleEditor(vm.rules[0])
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai-prompt-rules/rule-1/revisions')
    expect(vm.ruleRevisions.map((revision: any) => revision.id)).toEqual(['newer', 'older'])

    vm.restoreRuleRevision(vm.ruleRevisions[1])
    expect(vm.ruleTitle).toBe('Bản cũ')
    expect(vm.ruleValue).toBe('Nội dung cũ')
    expect(vm.ruleDisabled).toBe(true)
    expect(vm.rulePosition).toBe(5)
  })

  it('keeps only the newest history and preview requests when reopening the same target', async () => {
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    let finishOldHistory!: (value: any) => void
    let finishNewHistory!: (value: any) => void
    mocks.get.mockReturnValueOnce(new Promise(resolve => { finishOldHistory = resolve }))
    vm.openRuleEditor(vm.rules[0])
    vm.ruleEditorOpen = false
    mocks.get.mockReturnValueOnce(new Promise(resolve => { finishNewHistory = resolve }))
    vm.openRuleEditor(vm.rules[0])
    finishNewHistory({ data: { data: [{ id: 'new', created_at: '2026-12-03T00:00:00Z', rule: vm.rules[0] }] } })
    await flushPromises()
    finishOldHistory({ data: { data: [{ id: 'old', created_at: '2026-12-01T00:00:00Z', rule: vm.rules[0] }] } })
    await flushPromises()
    expect(vm.ruleRevisions.map((revision: any) => revision.id)).toEqual(['new'])
    expect(vm.ruleRevisionsLoading).toBe(false)

    vm.openEditor(vm.prompts[0])
    let finishOldPreview!: (value: any) => void
    let finishNewPreview!: (value: any) => void
    mocks.get.mockReturnValueOnce(new Promise(resolve => { finishOldPreview = resolve }))
    void vm.openFullPreview(vm.prompts[0].key)
    vm.previewOpen = false
    mocks.get.mockReturnValueOnce(new Promise(resolve => { finishNewPreview = resolve }))
    void vm.openFullPreview(vm.prompts[0].key)
    finishNewPreview({ data: { prompt: 'mới' } })
    await flushPromises()
    finishOldPreview({ data: { prompt: 'cũ' } })
    await flushPromises()
    expect(vm.previewText).toBe('mới')
    expect(vm.previewLoading).toBe(false)
  })

  it('keeps a legacy ineligible target selected so it can be moved or deleted', async () => {
    mocks.get.mockResolvedValueOnce({ data: {
      data: [{ ...prompt('fixed_classifier', 'chatbot'), rule_eligible: false }],
      rules: [{ id: 'legacy', group: 'chatbot', task_key: 'fixed_classifier', title: 'Cũ', value: 'Không chạy', disabled: false, position: 0 }],
      can_write: true, rule_character_limit: 4000,
    } })
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    vm.openRuleEditor(vm.rules[0])
    await flushPromises()
    expect(vm.ruleTaskKey).toBe('fixed_classifier')
    expect(wrapper.find('[data-testid="task-prompt-rule-ineligible"]').exists()).toBe(true)
  })

  it('bounds rule dropdown menus to the select field width and wraps multi-line task descriptions', async () => {
    const VSelectStub = defineComponent({
      name: 'VSelect',
      props: {
        modelValue: null,
        items: { type: Array, default: () => [] },
        menuProps: { type: Object, default: () => ({}) },
        listProps: { type: Object, default: () => ({}) },
        disabled: Boolean,
        label: String,
      },
      emits: ['update:modelValue', 'update:menu'],
      setup(props, { slots, attrs }) {
        return () => h('div', { ...attrs, class: 'v-select-stub' }, [
          h('div', { class: 'v-field' }),
          h('div', { class: 'v-select-items' }, (props.items as any[]).map((item: any, index: number) => (
            slots.item ? slots.item({ item, index, props: { title: item.title, value: item.value } }) : h('div', item.title)
          ))),
        ])
      },
    })
    const VListItemStub = defineComponent({
      name: 'VListItem',
      props: ['title', 'subtitle', 'density', 'value'],
      setup(_, { slots, attrs }) {
        return () => h('div', { ...attrs, class: ['v-list-item-stub', attrs.class] }, [
          slots.default?.(),
          slots.append?.(),
        ])
      },
    })
    const wrapper = shallowMount(TaskPromptsCard, {
      props: { tenantId: 'tenant-1' },
      global: {
        mocks: { $t: (key: string) => key },
        renderStubDefaultSlot: true,
        stubs: {
          VSelect: VSelectStub,
          VListItem: VListItemStub,
          VListItemTitle: { template: '<div class="v-list-item-title-stub"><slot /></div>' },
          VListItemSubtitle: { template: '<div class="v-list-item-subtitle-stub"><slot /></div>' },
          VIcon: { template: '<span class="v-icon-stub"><slot /></span>' },
        },
      },
    })
    await flushPromises()

    const vm = wrapper.vm as any
    vm.openRuleCreator()
    vm.ruleGroup = 'chat_memory'
    vm.ruleTaskKey = 'chat_memory_summary'
    await flushPromises()

    const groupSelect = wrapper.findComponent('[data-testid="task-prompt-rule-group"]') as any
    const taskSelect = wrapper.findComponent('[data-testid="task-prompt-rule-task"]') as any
    expect(groupSelect.props('listProps')).toEqual({ lines: false })
    expect(taskSelect.props('listProps')).toEqual({ lines: false })
    expect(groupSelect.props('menuProps')).toEqual({ maxWidth: 712, maxHeight: 320 })
    expect(taskSelect.props('menuProps')).toEqual({ maxWidth: 712, maxHeight: 360 })

    expect(vm.ruleTaskOptions).toEqual([
      { value: 'chat_memory_summary', title: 'chat_memory_summary', subtitle: 'điều kiện chat_memory_summary' },
      { value: 'chat_memory_issues', title: 'chat_memory_issues', subtitle: 'điều kiện chat_memory_issues' },
    ])

    const taskOptions = taskSelect.findAll('.rule-task-option')
    expect(taskOptions).toHaveLength(2)
    expect(taskOptions[0]!.find('.rule-select-option-title').text()).toBe('chat_memory_summary')
    expect(taskOptions[0]!.find('.rule-task-option-subtitle').text()).toBe('điều kiện chat_memory_summary')
    expect(taskOptions[0]!.find('.v-icon-stub').exists()).toBe(true)
    expect(taskOptions[1]!.find('.v-icon-stub').exists()).toBe(false)

    const taskFieldEl = taskSelect.find('.v-field').element as HTMLElement
    let measuredWidth = 344
    Object.defineProperty(taskFieldEl, 'offsetWidth', { configurable: true, get: () => measuredWidth })

    taskSelect.vm.$emit('update:menu', true)
    await flushPromises()
    expect(taskSelect.props('menuProps')).toEqual({ maxWidth: 344, maxHeight: 360 })

    measuredWidth = 620
    window.dispatchEvent(new Event('resize'))
    await flushPromises()
    expect(taskSelect.props('menuProps')).toEqual({ maxWidth: 620, maxHeight: 360 })

    taskSelect.vm.$emit('update:menu', false)
    await flushPromises()
    measuredWidth = 480
    window.dispatchEvent(new Event('resize'))
    await flushPromises()
    expect(taskSelect.props('menuProps')).toEqual({ maxWidth: 620, maxHeight: 360 })
  })

  it('renders the task dropdown through real Vuetify VSelect with bounded menu max-width and scoped option classes', async () => {
    const { createServer } = await import('vite')
    const server = await createServer({
      server: { middlewareMode: true },
      appType: 'custom',
      optimizeDeps: { noDiscovery: true },
      ssr: { noExternal: ['vuetify'] },
    })
    try {
      const componentGroups = [
        'VAlert', 'VBtn', 'VCard', 'VChip', 'VDialog', 'VExpansionPanel', 'VGrid',
        'VIcon', 'VList', 'VProgressLinear', 'VSelect', 'VSnackbar', 'VSwitch', 'VTextField', 'VTextarea',
      ]
      const [{ default: vuetify }, ...loadedComponents] = await Promise.all([
        server.ssrLoadModule('/src/plugins/vuetify.ts'),
        ...componentGroups.map(name => server.ssrLoadModule(`vuetify/components/${name}`)),
      ])
      const components = Object.assign({}, ...loadedComponents)
      const prevResizeObserver = globalThis.ResizeObserver
      const prevVisualViewport = (globalThis as any).visualViewport
      globalThis.ResizeObserver = class {
        observe() {}
        unobserve() {}
        disconnect() {}
      } as any
      ;(globalThis as any).visualViewport = {
        width: 1280,
        height: 800,
        scale: 1,
        offsetLeft: 0,
        offsetTop: 0,
        addEventListener() {},
        removeEventListener() {},
      }
      let wrapper: { unmount: () => void } | undefined
      try {
        const longRunWhen = 'Zalo cá nhân, chế độ Internbot: nối vào prompt khi soạn nháp, kèm các tin gần nhất của cuộc trò chuyện như thật sự đã diễn ra để bản nháp đúng mạch. '.repeat(2)
        mocks.get.mockResolvedValueOnce({ data: {
          data: [
            { ...prompt('personal_zalo_internbot_recent', 'personal_zalo'), title: 'Internbot: đoạn chat gần đây', run_when: longRunWhen },
            { ...prompt('personal_zalo_direct_turn', 'personal_zalo'), title: 'Chat riêng: lời dặn thêm mỗi lượt', run_when: 'Điều kiện ngắn' },
          ],
          rules: [],
          can_write: true,
          rule_character_limit: 4000,
        } })
        const mounted = mount(TaskPromptsCard, {
          props: { tenantId: 'tenant-1' },
          global: {
            plugins: [vuetify],
            components,
            mocks: { $t: (key: string) => key },
          },
          attachTo: document.body,
        })
        wrapper = mounted
        await flushPromises()

        const vm = mounted.vm as any
        vm.openRuleCreator()
        await flushPromises()
        await new Promise(resolve => setTimeout(resolve, 20))

        const taskSelect = mounted.findAllComponents(components.VSelect)[1] as any
        const taskFieldEl = document.body.querySelector('[data-testid="task-prompt-rule-task"] .v-field') as HTMLElement
        expect(taskFieldEl).not.toBeNull()
        Object.defineProperty(taskFieldEl, 'offsetWidth', { configurable: true, get: () => 712 })

        taskFieldEl.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }))
        await flushPromises()
        await new Promise(resolve => setTimeout(resolve, 20))

        const overlayContent = document.body.querySelector('.v-overlay__content.v-select__content') as HTMLElement | null
        expect(overlayContent).not.toBeNull()
        expect(overlayContent!.style.maxWidth).toBe('712px')

        const renderedOption = overlayContent!.querySelector('.rule-task-option') as HTMLElement | null
        expect(renderedOption).not.toBeNull()
        const renderedSubtitle = renderedOption!.querySelector('.rule-task-option-subtitle') as HTMLElement | null
        expect(renderedSubtitle?.textContent).toBe(longRunWhen)
        expect([...renderedSubtitle!.attributes].some(attr => attr.name.startsWith('data-v-'))).toBe(true)

        expect(taskSelect.props('listProps')).toEqual({ lines: false })

        renderedOption!.click()
        await flushPromises()
        expect(vm.ruleTaskKey).toBe('personal_zalo_internbot_recent')

        taskFieldEl.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }))
        await flushPromises()
        await new Promise(resolve => setTimeout(resolve, 20))
        const reopenedOptions = document.body.querySelectorAll('.v-overlay__content.v-select__content .rule-task-option')
        expect(reopenedOptions[0]?.querySelector('.mdi-check')).not.toBeNull()
        expect(reopenedOptions[1]?.querySelector('.mdi-check')).toBeNull()
      } finally {
        wrapper?.unmount()
        globalThis.ResizeObserver = prevResizeObserver
        if (prevVisualViewport === undefined) delete (globalThis as any).visualViewport
        else (globalThis as any).visualViewport = prevVisualViewport
      }
    } finally {
      await server.close()
    }
  }, 20_000)
})

describe('TaskPromptsCard message templates', () => {
  it('previews a message template with sample data and the conditional line', async () => {
    mocks.get.mockReset().mockResolvedValue({ data: { data: [{
      key: 'personal_zalo_internbot_frame', group: 'personal_zalo', title: 'Khung', description: 'd', format: '', kind: 'message',
      required: ['{phan_hoi}'], customized: false,
      default: 'Internbot · {nhom}\n{neu_can_nhan_vien}Cần nhân viên xử lý\n{phan_hoi}',
      value: 'Internbot · {nhom}\n{neu_can_nhan_vien}Cần nhân viên xử lý\n{phan_hoi}',
      placeholders: [
        { name: 'nhom', description: 'n', example: 'Đại lý {phan_hoi}' },
        { name: 'neu_can_nhan_vien', description: 'c', line: true },
        { name: 'phan_hoi', description: 'p', example: 'Dạ còn ạ.' },
      ],
    }] } })
    const wrapper = shallowMount(TaskPromptsCard, {
      props: { tenantId: 'tenant-1' },
      global: { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true },
    })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.openEditor(vm.prompts[0])
    expect(vm.isMessage).toBe(true)
    expect(vm.preview).toBe('Internbot · Đại lý {phan_hoi}\nDạ còn ạ.')
    vm.previewConditions = true
    expect(vm.preview).toBe('Internbot · Đại lý {phan_hoi}\nCần nhân viên xử lý\nDạ còn ạ.')
    vm.draft = '{khach_hang} {phan_hoi}'
    expect(vm.unknownPlaceholders).toEqual(['{khach_hang}'])
    vm.draft = 'Không có biến'
    expect(vm.missingRequired).toEqual(['{phan_hoi}'])
    vm.insertPlaceholder('phan_hoi')
    expect(vm.missingRequired).toEqual([])
  })
})

describe('TaskPromptsCard section rules and scopes', () => {
  beforeEach(() => {
    mocks.get.mockReset().mockResolvedValue({ data: {
      data: [
        { ...prompt('chatbot_order_request', 'chatbot'), scope: 'tool', tools: ['search_products', 'lookup_order'] },
        { ...prompt('chatbot_zalo_followup', 'chatbot'), scope: 'shared' },
        { ...prompt('chat_memory_summary', 'chat_memory'), scope: 'standalone' },
      ],
      rules: [{ id: 'sec-1', group: 'chatbot', task_key: '', tools: ['lookup_debt'], title: 'Nhắc công nợ', value: 'Nhắc khách hạn thanh toán.', disabled: false, position: 0 }],
      section_rule_groups: ['chatbot', 'sales'],
      tools: ['lookup_debt', 'search_products', 'sales_mission_offer'],
      can_write: true, rule_character_limit: 4000,
    } })
    mocks.post.mockReset().mockImplementation(async (_url: string, body: any) => ({ data: { id: 'sec-2', ...body } }))
  })

  it('marks how each prompt reaches the AI and lists section rules under their section', async () => {
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    expect(wrapper.find('[data-testid="task-prompt-scope-legend"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="task-prompt-scope-chatbot_order_request"]').text()).toContain('task_prompt_scope_tool')
    expect(wrapper.find('[data-testid="task-prompt-tools-chatbot_order_request"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="task-prompt-scope-chat_memory_summary"]').text()).toContain('task_prompt_scope_standalone')
    const chatbot = vm.groups.find((g: any) => g.key === 'chatbot')
    expect(chatbot.total).toBe(3)
    vm.search = 'Nhắc công nợ'
    expect(vm.groups[0]).toMatchObject({ total: 1, customized: 1, tasks: [] })
    vm.search = ''
    expect(chatbot.sectionRules.map((r: any) => r.id)).toEqual(['sec-1'])
    expect(chatbot.tasks.every((task: any) => task.rules.length === 0)).toBe(true)
    expect(wrapper.find('[data-testid="task-prompt-section-chatbot"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="task-prompt-section-chat_memory"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="task-prompt-rule-gate-sec-1"]').exists()).toBe(true)
  })

  it('adds a rule directly under a section, gated by the picked tools', async () => {
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    vm.openSectionRuleCreator('sales')
    await flushPromises()
    expect(vm.ruleMode).toBe('section')
    expect(vm.ruleGroup).toBe('sales')
    expect(vm.ruleGroupOptions.map((o: any) => o.value)).toEqual(['chatbot', 'sales'])
    vm.ruleTools = ['sales_mission_offer']
    vm.ruleTitle = 'Chốt nhanh'
    vm.ruleValue = 'Ưu tiên chốt nguyên lô.'
    expect(vm.canSaveRule).toBe(true)
    expect(vm.sectionWhen).toContain('task_prompt_section_when_tools')
    await vm.saveRule()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai-prompt-rules', {
      group: 'sales', task_key: '', tools: ['sales_mission_offer'], title: 'Chốt nhanh', value: 'Ưu tiên chốt nguyên lô.', disabled: false, position: 1,
    })
    expect(vm.groups.find((g: any) => g.key === 'sales')?.sectionRules.map((r: any) => r.id)).toEqual(['sec-2'])

    // Editing a section rule reopens it as a section rule with its tools.
    vm.openRuleEditor(vm.rules[0])
    expect(vm.ruleMode).toBe('section')
    expect(vm.ruleTools).toEqual(['lookup_debt'])
  })
})

