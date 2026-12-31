// @vitest-environment happy-dom
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { AxiosError } from 'axios'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ChatNews from '../components/app-chat/ChatNews.vue'
import ScheduledMessages from '../components/messages/ScheduledMessages.vue'
import { companyTime } from '../components/messages/messageTime'
import i18n from '../i18n'
import { useAuthStore } from '../stores/auth'
import { useConversationStore, type OutgoingMessage } from '../stores/conversations'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), delete: vi.fn() }))
vi.mock('../api', () => ({ default: api }))
enableAutoUnmount(afterEach)

const find = (id: string) => `[data-testid=${id}]`
const later = (id: string, send_at: string, over: Partial<OutgoingMessage> = {}): OutgoingMessage => ({
  id, client_id: `c-${id}`, text: `Tin ${id}`, content_type: 'text', attachments: [], status: 'scheduled', send_at, created_at: '2026-12-31T10:00:00+07:00', sent_by: { id: 'u1', name: 'Lan' }, ...over,
})
const refused = (status: number, error: string) => new AxiosError('refused', '', undefined, undefined, { status, data: { error } } as never)
const page = (outgoing: OutgoingMessage[]) => ({ data: { conversation: { id: 'c1', customer_name: 'Huy', message_count: 1 }, messages: [], outgoing, send: null, has_before: false, has_after: false } })

let store: ReturnType<typeof useConversationStore>
beforeEach(() => {
  setActivePinia(createPinia())
  i18n.global.locale.value = 'vi'
  for (const call of Object.values(api)) call.mockReset()
  store = useConversationStore()
  useAuthStore().user = { id: 'u1', name: 'Lan', email: 'lan@example.vn' } as never
})
async function show(...outgoing: OutgoingMessage[]) {
  api.get.mockResolvedValue(page(outgoing))
  await store.openConversation('t1', 'c1')
  return mount({ components: { ScheduledMessages }, setup: () => ({ store }), emits: ['gone'], template: '<ScheduledMessages tenant-id="t1" conversation-id="c1" :items="store.scheduled" @gone="$emit(\'gone\')" />' }, { attachTo: document.body, global: { plugins: [i18n], stubs: { VIcon: true } } })
}

describe('the time of a scheduled message', () => {
  it('is said on the clock of the company, not of the device', () => {
    expect(companyTime('2027-01-01T09:00:00+07:00')).toBe('09:00 01/01/2027')
    expect(companyTime('2027-01-01T23:30:00-05:00')).toBe('23:30 01/01/2027')
    expect(companyTime('')).toBe('—')
  })
})

describe('what waits for its time in a conversation', () => {
  it('stands apart from what is being sent, the next one first', async () => {
    await show(later('b', '2027-01-02T09:00:00+07:00'), later('x', '', { status: 'queued', send_at: undefined }), later('a', '2027-01-01T09:00:00+07:00'))
    expect(store.outgoing.map(o => o.id)).toEqual(['x'])
    expect(store.scheduled.map(o => o.id)).toEqual(['a', 'b'])
  })

  it('shows nothing when nothing is scheduled', async () => {
    const wrapper = await show(later('x', '', { status: 'queued' }))
    expect(wrapper.find(find('scheduled')).exists()).toBe(false)
  })

  it('says when it goes out, and cancels it after asking once', async () => {
    const wrapper = await show(later('a', '2027-01-01T09:00:00+07:00'))
    expect(wrapper.text()).toContain('Hẹn gửi lúc 09:00 01/01/2027')
    expect(wrapper.text()).toContain('Tin a')
    await wrapper.get(find('scheduled-cancel')).trigger('click')
    expect(api.delete).not.toHaveBeenCalled()
    // The keyboard goes along, to the button that does no harm.
    await flushPromises()
    expect(document.activeElement).toBe(wrapper.get(find('scheduled-keep')).element)
    await wrapper.get(find('scheduled-keep')).trigger('click')
    expect(wrapper.find(find('scheduled-yes')).exists()).toBe(false)
    await flushPromises()
    expect(document.activeElement).toBe(wrapper.get(find('scheduled-cancel')).element)
    await wrapper.get(find('scheduled-cancel')).trigger('click')
    let answer!: (value: object) => void
    api.delete.mockReturnValue(new Promise(give => { answer = give }))
    await wrapper.get(find('scheduled-yes')).trigger('click')
    await flushPromises()
    expect(store.scheduled).toHaveLength(1) // until the server says so
    answer({})
    await flushPromises()
    expect(api.delete).toHaveBeenCalledWith('/tenants/t1/conversations/c1/outgoing/a')
    expect(store.scheduled).toHaveLength(0)
    expect(wrapper.get(find('scheduled-said')).text()).toBe('Đã hủy tin hẹn lúc 09:00 01/01/2027.')
    expect(wrapper.emitted('gone')).toHaveLength(1)
  })

  it('shows all of the words before they are canceled, and when they are pressed', async () => {
    const wrapper = await show(later('a', '2027-01-01T09:00:00+07:00'))
    const text = () => wrapper.get(find('scheduled-text'))
    expect(text().classes()).not.toContain('is-whole')
    await text().trigger('click')
    expect(text().attributes('aria-expanded')).toBe('true')
    await text().trigger('click')
    await wrapper.get(find('scheduled-cancel')).trigger('click')
    expect(text().classes()).toContain('is-whole')
  })

  it('believes that it is gone only once the server shows it', async () => {
    const wrapper = await show(later('a', '2027-01-01T09:00:00+07:00'))
    // A server from before this knows no scheduled messages: it answers so, and keeps them.
    api.delete.mockRejectedValue(refused(404, 'not_found'))
    expect(await store.unschedule('t1', 'c1', store.scheduled[0]!)).toBe('not_found')
    expect(store.scheduled).toHaveLength(1)
    api.get.mockResolvedValue(page([]))
    expect(await store.unschedule('t1', 'c1', store.scheduled[0]!)).toBe('')
    expect(store.scheduled).toHaveLength(0)
    expect(wrapper.findAll(find('scheduled-item'))).toHaveLength(0)
  })

  it('does not bring back what was canceled while the conversation was being read', async () => {
    await show(later('a', '2027-01-01T09:00:00+07:00'))
    let answer!: (value: object) => void
    api.get.mockReturnValueOnce(new Promise(give => { answer = give }))
    const slow = store.refreshMessages('t1')
    api.delete.mockResolvedValue({})
    await store.unschedule('t1', 'c1', store.scheduled[0]!)
    answer(page([later('a', '2027-01-01T09:00:00+07:00')]))
    await slow
    expect(store.scheduled).toHaveLength(0)
  })

  it('does not say that it was canceled when it was too late, or nobody answered', async () => {
    const wrapper = await show(later('a', '2027-01-01T09:00:00+07:00'))
    const press = async () => {
      await wrapper.get(find('scheduled-cancel')).trigger('click')
      await wrapper.get(find('scheduled-yes')).trigger('click')
      await flushPromises()
      return wrapper.get(find('scheduled-said')).text()
    }
    api.delete.mockRejectedValueOnce(new AxiosError('no line'))
    expect(await press()).toContain('Chưa hủy được')
    expect(store.scheduled).toHaveLength(1)
    api.delete.mockRejectedValueOnce(refused(409, 'too_late'))
    api.get.mockResolvedValue(page([later('a', '2027-01-01T09:00:00+07:00', { status: 'sending' })]))
    expect(await press()).toBe('Không hủy được: tin đang gửi hoặc đã gửi.')
    expect(store.scheduled).toHaveLength(0)
    expect(store.outgoing.map(o => o.status)).toEqual(['sending'])
  })

  it('says that a right is missing, not that the network is', async () => {
    const wrapper = await show(later('a', '2027-01-01T09:00:00+07:00'))
    api.delete.mockRejectedValueOnce(refused(403, 'permission_denied'))
    await wrapper.get(find('scheduled-cancel')).trigger('click')
    await wrapper.get(find('scheduled-yes')).trigger('click')
    await flushPromises()
    expect(wrapper.get(find('scheduled-said')).text()).toBe('Bạn không có quyền trả lời khách.')
  })

  it('lets nobody else cancel it, and says whose it is', async () => {
    const wrapper = await show(later('a', '2027-01-01T09:00:00+07:00', { sent_by: { id: 'u2', name: 'Minh' } }))
    expect(wrapper.text()).toContain('Người hẹn: Minh')
    expect(wrapper.find(find('scheduled-cancel')).exists()).toBe(false)
  })

  it('folds several into one line', async () => {
    const wrapper = await show(later('a', '2027-01-01T09:00:00+07:00'), later('b', '2027-01-01T15:00:00+07:00'))
    expect(wrapper.text()).toContain('2 tin hẹn gửi, gần nhất lúc 09:00 01/01/2027')
    expect(wrapper.findAll(find('scheduled-item'))).toHaveLength(0)
    await wrapper.get(find('scheduled-more')).trigger('click')
    expect(wrapper.findAll(find('scheduled-item')).map(i => i.text())).toEqual([expect.stringContaining('Tin a'), expect.stringContaining('Tin b')])
  })
})

describe('news of a scheduled message', () => {
  it('names the message, for there is no agent', () => {
    const news = { id: 'c', title: 'Hỏi', news_at: '', kind: 'unsent' as const, agent: '', work: 'Tin hẹn gửi Huy lúc 09:00 01/01/2027' }
    const wrapper = mount(ChatNews, { props: { news, others: 0 }, global: { plugins: [i18n], stubs: { VIcon: true } } })
    expect(wrapper.text()).toBe('Tin hẹn gửi Huy lúc 09:00 01/01/2027 chưa gửi được')
  })
})
