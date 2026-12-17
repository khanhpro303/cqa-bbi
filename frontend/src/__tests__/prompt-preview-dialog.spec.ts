// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import PromptPreviewDialog from '../components/ai-agents/PromptPreviewDialog.vue'

const mocks = vi.hoisted(() => ({ post: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string, values?: Record<string, string>) => values ? `${key} ${JSON.stringify(values)}` : key }) }))

describe('PromptPreviewDialog', () => {
  beforeEach(() => {
    mocks.post.mockReset().mockResolvedValue({ data: {
      parts: [
        { key: 'agent', title: 'Prompt của agent', source: 'agent', text: 'Bạn là sale.' },
        { key: 'chatbot_zalo_followup', title: 'Xử lý tin nối tiếp', source: 'shared', text: 'XỬ LÝ' },
        { key: 'rule:1', title: 'Chốt nhanh', source: 'custom', tools: ['sales_mission_offer'], text: 'Chốt nhanh\nƯu tiên' },
      ],
      context: [{ key: 'sales_mission_guide', title: 'Đàm phán', source: 'tool', tools: ['sales_mission_offer'], when: 'Khi có nhiệm vụ', text: 'NHIỆM VỤ' }],
      chars: 120, tokens: 40,
    } })
  })

  it('previews the unsaved agent from its ticked tools', async () => {
    const wrapper = shallowMount(PromptPreviewDialog, {
      props: { modelValue: true, tenantId: 't1', agentId: 'agent-1', agent: { kind: 'sales', audience: 'customer', tools: ['sales_mission_offer'], system_prompt: 'Bạn là sale.' } },
      global: { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true },
    })
    await flushPromises()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/t1/ai-agents/prompt-preview', {
      agent_id: 'agent-1',
      kind: 'sales', audience: 'customer', tools: ['sales_mission_offer'], system_prompt: 'Bạn là sale.',
    })
    const vm = wrapper.vm as any
    expect(vm.preview.parts).toHaveLength(3)
    expect(wrapper.find('[data-testid="prompt-part-rule:1"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="prompt-context-sales_mission_guide"]').exists()).toBe(true)
    expect(vm.sourceLabel(vm.preview.parts[2])).toContain('ag_prompt_source_custom_tools')
  })

  it('previews the draft topics and guide mode being edited', async () => {
    const playbooks = { 'bao-hanh': { description: 'Bảo hành', content: 'Tra đơn trước.', tools: ['lookup_order'], tools_source: 'ai' as const } }
    shallowMount(PromptPreviewDialog, {
      props: { modelValue: true, tenantId: 't1', agentId: 'agent-1', agent: { audience: 'customer', tools: ['lookup_order'], system_prompt: 'Vai trò.', playbooks, inline_guides: false } },
      global: { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true },
    })
    await flushPromises()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/t1/ai-agents/prompt-preview', expect.objectContaining({ playbooks, inline_guides: false }))
  })
})
