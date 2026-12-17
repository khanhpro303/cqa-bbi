// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import AgentGuidesEditor from '../components/ai-agents/AgentGuidesEditor.vue'

const mocks = vi.hoisted(() => ({ post: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string, params?: Record<string, unknown>) => params ? `${key}:${JSON.stringify(params)}` : key }),
}))

const global = { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true }
const saved = {
  'bao-hanh': { description: 'Bảo hành và đổi trả', content: 'Tra đơn rồi ghi khiếu nại.', tools: ['lookup_order'], tools_source: 'ai' as const, tools_fingerprint: 'fp1' },
}
function mount(props: Record<string, unknown> = {}) {
  return shallowMount(AgentGuidesEditor, {
    props: {
      modelValue: saved, tenantId: 't1', agent: { kind: '', audience: 'customer', tools: ['lookup_order', 'complaint_record'] },
      toolItems: [{ title: 'Tra đơn', value: 'lookup_order' }, { title: 'Ghi khiếu nại', value: 'complaint_record' }],
      builtinGuides: [{ key: 'don-hang', title: 'Tra cứu đơn hàng' }], roleLength: 120, ...props,
    },
    global,
  })
}
const last = (w: ReturnType<typeof mount>) => w.emitted('update:modelValue')!.at(-1)![0] as Record<string, any> | undefined

describe('AgentGuidesEditor', () => {
  // Braces: a function returned from beforeEach runs as its cleanup.
  beforeEach(() => { mocks.post.mockReset() })

  it('lists saved topics with the tools AI attached, without changing the draft', async () => {
    const wrapper = mount()
    await flushPromises()
    expect(wrapper.find('[data-testid="agent-guides-count"]').text()).toBe('1/16')
    expect(wrapper.text()).toContain('Tra đơn')
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
  })

  it('adds a topic, and a tool picked by hand switches the topic to manual', async () => {
    const wrapper = mount()
    const vm = wrapper.vm as any
    vm.addTopic()
    const row = vm.rows[1]
    vm.update(row, { key: 'chinh-sach-gia', description: 'Giá sỉ', content: 'Chỉ báo giá sỉ cho đại lý.' })
    expect(last(wrapper)).toMatchObject({ 'chinh-sach-gia': { description: 'Giá sỉ', content: 'Chỉ báo giá sỉ cho đại lý.' } })
    expect(last(wrapper)!['chinh-sach-gia'].tools).toBeUndefined()
    vm.update(vm.rows[0], { tools: ['complaint_record'], tools_source: 'manual', tools_fingerprint: '' })
    expect(last(wrapper)!['bao-hanh']).toEqual({ description: 'Bảo hành và đổi trả', content: 'Tra đơn rồi ghi khiếu nại.', tools: ['complaint_record'], tools_source: 'manual' })
    expect(vm.validate()).toBe('')
    vm.remove(vm.rows[1])
    expect(Object.keys(last(wrapper)!)).toEqual(['bao-hanh'])
  })

  it('asks the AI to attach tools again and keeps its fingerprint for saving', async () => {
    mocks.post.mockResolvedValue({ data: { topics: { 'bao-hanh': { tools: ['complaint_record', 'lookup_order'], tools_source: 'ai', tools_fingerprint: 'fp2' } } } })
    const wrapper = mount({ modelValue: { 'bao-hanh': { ...saved['bao-hanh'], tools: ['lookup_order'], tools_source: 'manual' } } })
    const vm = wrapper.vm as any
    await vm.aiMap(vm.rows[0])
    expect(mocks.post).toHaveBeenCalledWith('/tenants/t1/ai-agents/guide-tools', {
      kind: '', audience: 'customer', tools: ['lookup_order', 'complaint_record'], topics: ['bao-hanh'],
      playbooks: { 'bao-hanh': { description: 'Bảo hành và đổi trả', content: 'Tra đơn rồi ghi khiếu nại.', tools: ['lookup_order'], tools_source: 'manual', tools_fingerprint: 'fp1' } },
    })
    expect(last(wrapper)!['bao-hanh']).toMatchObject({ tools: ['complaint_record', 'lookup_order'], tools_source: 'ai', tools_fingerprint: 'fp2' })
    expect(wrapper.emitted('notify')!.at(-1)![1]).toBe('success')
  })

  it('keeps the topic as it was when the AI cannot attach tools', async () => {
    const wrapper = mount()
    const vm = wrapper.vm as any
    mocks.post.mockImplementation(async () => { throw new Error('down') })
    await vm.aiMap(vm.rows[0])
    expect(wrapper.emitted('notify')!.at(-1)).toEqual(['ag_guides_ai_failed', 'error'])
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect(vm.rows[0].tools).toEqual(['lookup_order'])
  })

  it('drops an AI answer for a topic edited while it was asked', async () => {
    let answer: (v: unknown) => void = () => {}
    mocks.post.mockImplementation(() => new Promise(resolve => { answer = resolve }))
    const wrapper = mount()
    const vm = wrapper.vm as any
    const asked = vm.aiMap(vm.rows[0])
    vm.update(vm.rows[0], { tools: ['complaint_record'], tools_source: 'manual', tools_fingerprint: '' })
    answer({ data: { topics: { 'bao-hanh': { tools: ['lookup_order'], tools_source: 'ai', tools_fingerprint: 'fp2' } } } })
    await asked
    expect(last(wrapper)!['bao-hanh']).toMatchObject({ tools: ['complaint_record'], tools_source: 'manual' })
    expect(vm.rows[0].tools_fingerprint).toBe('')
  })

  it('refuses bad or duplicate keys, empty text and a long role prompt', async () => {
    const wrapper = mount()
    const vm = wrapper.vm as any
    vm.addTopic()
    vm.update(vm.rows[1], { key: 'bao-hanh', description: 'x', content: 'y' })
    expect(vm.validate()).toContain('ag_guides_err_topic')
    vm.update(vm.rows[1], { key: 'quy-tac-1' })
    expect(vm.validate()).toContain('ag_guides_err_topic')
    vm.update(vm.rows[1], { key: 'moi', content: ' ' })
    expect(vm.validate()).toContain('ag_guides_err_topic')
    vm.update(vm.rows[1], { content: 'Nội dung' })
    expect(vm.validate()).toBe('')
    await wrapper.setProps({ roleLength: 2001 })
    expect(vm.validate()).toContain('ag_guides_role_long')
    expect(wrapper.find('[data-testid="agent-guides-role-warning"]').exists()).toBe(true)
  })

  it('says when a topic extends a built-in guide', async () => {
    const wrapper = mount({ modelValue: { 'don-hang': { description: 'Đơn', content: 'Thêm.' } } })
    await flushPromises()
    const id = (wrapper.vm as any).rows[0].id
    expect(wrapper.find(`[data-testid="agent-guide-extends-${id}"]`).text()).toContain('Tra cứu đơn hàng')
  })
})
