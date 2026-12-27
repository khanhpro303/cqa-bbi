// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent, h } from 'vue'
import KnowledgeImagePreview from '../components/KnowledgeImagePreview.vue'
import KnowledgeTest from '../components/test-chat/KnowledgeTest.vue'
import type { TestLine } from '../components/test-chat/types'
import { useAuthStore } from '../stores/auth'

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const base = '/tenants/tenant-1/knowledge'
const image = {
  id: 'img1', document_id: 'd1', url: `/api/v1${base}/d1/images/img1/content`,
  file_name: 'warranty.png', caption: 'Bảng bảo hành', enabled: true, width: 64, height: 32,
}
/** The messages alone; the window itself is tried in test-chat.spec.ts. */
const Phone = defineComponent({
  props: { lines: { type: Array as () => TestLine[], required: true } },
  setup: (props, { slots }) => () => h('div', props.lines.map(line => h('div', [line.text, slots.extra?.({ line })]))),
})

beforeEach(() => { setActivePinia(createPinia()) })

describe('asking the chatbot about its documents', () => {
  const PreviewChannelField = defineComponent({
    props: ['modelValue', 'items'],
    emits: ['update:modelValue'],
    setup: (props, { emit }) => () => h('select', {
      value: props.modelValue,
      onChange: (event: Event) => emit('update:modelValue', (event.target as HTMLSelectElement).value),
    }, props.items.map((item: { title: string; value: string }) => h('option', { value: item.value }, item.title))),
  })

  async function openTest(props = {}) {
    const wrapper = shallowMount(KnowledgeTest, {
      props: { tenantId: 'tenant-1', skin: 'zalo', ...props },
      global: { stubs: { ChannelSelect: false, VSelect: PreviewChannelField, TestPhone: Phone }, renderStubDefaultSlot: true },
    })
    return wrapper
  }

  it('automatically uses the only OA channel in new and continuing chats', async () => {
    mocks.get.mockReset().mockResolvedValue({ data: [{ id: 'oa-bbi', name: 'BBI' }] })
    mocks.post.mockReset().mockResolvedValue({ data: { answer: 'Có tài liệu.', session_id: 'preview-1' } })
    const wrapper = await openTest()
    try {
      const vm = wrapper.vm as any
      await flushPromises()
      expect(wrapper.get<HTMLSelectElement>('[data-testid="kb-chat-channel"]').element.value).toBe('oa-bbi')
      vm.question = 'Thời gian bảo hành?'
      await vm.send()
      vm.question = 'Áp dụng cho mũ nào?'
      await vm.send()
      expect(mocks.post).toHaveBeenNthCalledWith(1, `${base}/chat-preview`, {
        question: 'Thời gian bảo hành?', agent_type: 'public', channel_id: 'oa-bbi',
      }, expect.any(Object))
      expect(mocks.post).toHaveBeenNthCalledWith(2, `${base}/chat-preview`, {
        question: 'Áp dụng cho mũ nào?', agent_type: 'public', channel_id: 'oa-bbi', session_id: 'preview-1',
      }, expect.any(Object))
    } finally {
      wrapper.unmount()
    }
  })

  it('uses the default team for multiple channels and discards the old reply when switching', async () => {
    mocks.get.mockReset().mockResolvedValue({ data: [{ id: 'oa-a', name: 'OA A' }, { id: 'oa-b', name: 'OA B' }] })
    let finishFirst!: (value: { data: { answer: string; session_id: string } }) => void
    mocks.post.mockReset()
      .mockReturnValueOnce(new Promise(resolve => { finishFirst = resolve }))
      .mockResolvedValueOnce({ data: { answer: 'Trả lời mới', session_id: 'new-preview' } })
    const wrapper = await openTest()
    try {
      const vm = wrapper.vm as any
      await flushPromises()
      const channelField = wrapper.get<HTMLSelectElement>('[data-testid="kb-chat-channel"]')
      expect(channelField.element.value).toBe('')
      vm.question = 'Câu hỏi cũ'
      const oldReply = vm.send()
      const [, , oldRequest] = mocks.post.mock.calls[0]!
      expect(mocks.post).toHaveBeenNthCalledWith(1, `${base}/chat-preview`, {
        question: 'Câu hỏi cũ', agent_type: 'public',
      }, expect.any(Object))
      await channelField.setValue('oa-b')
      expect(oldRequest.signal.aborted).toBe(true)
      finishFirst({ data: { answer: 'Câu trả lời cũ', session_id: 'old-preview' } })
      await oldReply
      vm.question = 'Câu hỏi mới'
      await vm.send()
      expect(mocks.post).toHaveBeenNthCalledWith(2, `${base}/chat-preview`, {
        question: 'Câu hỏi mới', agent_type: 'public', channel_id: 'oa-b',
      }, expect.any(Object))
      expect(wrapper.text()).toContain('Trả lời mới')
      expect(wrapper.text()).not.toContain('Câu trả lời cũ')
    } finally {
      wrapper.unmount()
    }
  })

  it('drops the channel list when it is no longer on screen', async () => {
    mocks.get.mockReset().mockReturnValue(new Promise(() => {}))
    const wrapper = await openTest()
    expect(wrapper.get('[role="status"]').text()).toBe('kb_chat_channels_loading')
    const [, asked] = mocks.get.mock.calls[0]!
    wrapper.unmount()
    expect(asked.signal.aborted).toBe(true)
  })

  it('shows the fallback and preserves chat with the default configuration if channel discovery fails', async () => {
    mocks.get.mockReset().mockRejectedValue(new Error('request timed out'))
    mocks.post.mockReset().mockResolvedValue({ data: { answer: 'Có tài liệu.', session_id: 'preview-1' } })
    const wrapper = await openTest()
    try {
      const vm = wrapper.vm as any
      await flushPromises()
      expect(mocks.get).toHaveBeenCalledWith(`${base}/chat-preview/channels`, {
        signal: expect.any(AbortSignal), timeout: 7000,
      })
      expect(wrapper.get('[role="status"]').text()).toBe('kb_chat_channels_fallback')
      vm.question = 'Thời gian bảo hành?'
      await vm.send()
      expect(mocks.post).toHaveBeenCalledWith(`${base}/chat-preview`, {
        question: 'Thời gian bảo hành?', agent_type: 'public',
      }, expect.any(Object))
    } finally {
      wrapper.unmount()
    }
  })

  it('shows the image in the bot response', async () => {
    mocks.get.mockReset().mockResolvedValue({ data: [] })
    mocks.post.mockReset().mockResolvedValueOnce({ data: { answer: 'Xem bảng bên dưới.', session_id: 'preview-1', images: [image] } })
    const wrapper = await openTest()
    try {
      const vm = wrapper.vm as any
      await flushPromises()
      vm.question = 'Thời gian bảo hành?'
      await vm.send()
      await flushPromises()
      expect(wrapper.getComponent(KnowledgeImagePreview).props('image')).toEqual(image)
      expect(wrapper.get('figcaption').text()).toBe(image.caption)
    } finally {
      wrapper.unmount()
    }
  })

  it('lets only owners and admins ask as staff', async () => {
    mocks.get.mockReset().mockResolvedValue({ data: [] })
    const roles = async (role: string) => {
      useAuthStore().tenantPerms = { role, permissions: { knowledge: 'r' } } as never
      const wrapper = await openTest()
      const found = wrapper.get('[data-testid="kb-chat-role"]').findAll('option').map(option => option.text())
      wrapper.unmount()
      return found
    }
    expect(await roles('admin')).toEqual(['kb_as_customer', 'kb_as_staff'])
    expect(await roles('member')).toEqual(['kb_as_customer'])
  })
})
