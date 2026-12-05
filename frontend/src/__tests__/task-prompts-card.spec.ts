// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import TaskPromptsCard from '../components/TaskPromptsCard.vue'

const mocks = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn(), delete: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const prompt = (key: string, group: string, customized = false) => ({
  key, group, title: key, description: 'd', default: `default ${key}`, format: group === 'erp' ? 'kw: {{keyword}}' : '',
  value: customized ? `custom ${key}` : `default ${key}`, customized,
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
        { ...prompt('alert_message', 'alerts'), kind: 'message' },
      ],
      rules: [{ id: 'rule-1', group: 'chat_memory', task_key: 'chat_memory_summary', title: 'Giữ tên SKU', value: 'Không rút gọn SKU.' }],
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
      task_key: 'chat_memory_issues', title: 'Ưu tiên lỗi giao hàng', value: 'Luôn nêu mã vận đơn nếu có.',
    })
    expect(vm.rules.some((rule: any) => rule.id === 'rule-2')).toBe(true)
    expect(vm.ruleEditorOpen).toBe(false)
  })

  it('updates and deletes an existing rule', async () => {
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    const item = vm.groups[0].items.find((entry: any) => entry.type === 'rule')
    vm.openRuleEditor(item)
    vm.ruleGroup = 'erp'
    vm.ruleTaskKey = 'erp_product_code_match'
    vm.ruleTitle = 'Giữ nguyên mã'
    vm.ruleValue = 'Không thay mã SKU.'
    await vm.saveRule()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai-prompt-rules/rule-1', {
      task_key: 'erp_product_code_match', title: 'Giữ nguyên mã', value: 'Không thay mã SKU.',
    })

    vm.openRuleEditor({ ...vm.rules[0], type: 'rule', key: 'rule-rule-1', description: '', customized: true })
    await vm.deleteRule()
    expect(mocks.delete).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai-prompt-rules/rule-1')
    expect(vm.rules).toEqual([])
  })

  it('ignores a rule save that finishes after the tenant changes', async () => {
    const wrapper = await mountCard()
    const vm = wrapper.vm as any
    vm.openRuleEditor(vm.groups[0].items.find((entry: any) => entry.type === 'rule'))

    let finishSave!: (result: { data: typeof vm.rules[number] }) => void
    const lateRule = { ...vm.rules[0], title: 'Quy tắc tenant cũ' }
    mocks.put.mockReturnValueOnce(new Promise(resolve => { finishSave = resolve }))
    const saving = vm.saveRule()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai-prompt-rules/rule-1', expect.any(Object))

    mocks.get.mockResolvedValueOnce({ data: { data: [prompt('erp_product_code_match', 'erp')], rules: [] } })
    await wrapper.setProps({ tenantId: 'tenant-2' })
    await flushPromises()
    expect(vm.ruleEditorOpen).toBe(false)
    expect(vm.rules).toEqual([])

    finishSave({ data: lateRule })
    await saving
    expect(vm.rules).toEqual([])
    expect(vm.groups.map((group: any) => group.key)).toEqual(['erp'])
  })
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
