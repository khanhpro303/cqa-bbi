// @vitest-environment happy-dom
import { describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ChatbotHealthCard from '../components/ChatbotHealthCard.vue'

const api = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../api', () => ({ default: api }))

describe('ChatbotHealthCard', () => {
  it('shows the logo of the AI vendor a row is about, and only there', async () => {
    api.get.mockResolvedValue({ data: { status: 'ok', checked: '2026-12-30T16:00:00Z', checks: [
      { key: 'native_private', label: 'Model trả lời nhân viên', status: 'ok', channel: 'OA', provider: 'openai', detail: 'Trợ lý nội bộ: gọi thẳng OpenAI' },
      { key: 'langflow_public', label: 'Flow khách hàng / nhóm', status: 'ok', channel: 'OA', detail: 'Trợ lý khách hàng: Flow CSKH' },
    ] } })
    const slots = { template: '<div><slot name="prepend" /><slot /><slot name="append" /></div>' }
    const wrapper = mount(ChatbotHealthCard, {
      props: { tenantId: 't1' },
      global: { stubs: { VCard: slots, VList: slots, VListItem: slots, VListItemTitle: slots, VListItemSubtitle: slots, VExpandTransition: slots } },
    })
    await flushPromises()
    expect(api.get).toHaveBeenCalledWith('/tenants/t1/chatbot/health')
    expect(wrapper.text()).toContain('Trợ lý nội bộ: gọi thẳng OpenAI')
    expect(wrapper.findAll('img').map(img => img.attributes('src'))).toEqual(['/assets/brand/openai-logo.svg'])
  })
})
