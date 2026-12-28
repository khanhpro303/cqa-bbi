// @vitest-environment happy-dom
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, nextTick, ref } from 'vue'
import ThreadChat from '../components/messages/ThreadChat.vue'
import ThreadList from '../components/messages/ThreadList.vue'
import WorkChip from '../components/messages/WorkChip.vue'
import { NEW_THREAD, useWorkThread } from '../components/messages/useWorkThread'
import { foremost } from '../components/messages/workState'
import type { ChatMessage } from '../components/app-chat/types'
import i18n from '../i18n'
import { useAppChatStore } from '../stores/appChat'
import { NO_REPLY, useConversationStore, type WorkThread } from '../stores/conversations'

type Emit = (name: string, data: unknown) => void
const mocks = vi.hoisted(() => ({ api: { get: vi.fn(), post: vi.fn(), patch: vi.fn(), delete: vi.fn() }, stream: vi.fn() }))
vi.mock('../api', () => ({ default: mocks.api }))
vi.mock('../utils/eventStream', () => ({ readEventStream: mocks.stream }))
enableAutoUnmount(afterEach)

const at = '2026-12-28T01:00:00Z'
const find = (id: string) => `[data-testid=${id}]`
const work = (id: string, over: Partial<WorkThread> = {}): WorkThread => ({ id, title: `Việc ${id}`, anchor_message_id: 'm1', agent_names: ['Kế toán'], state: 'done', last_text: '', updated_at: at, news: false, owner: null, mine: true, ...over })
const said = (id: string, role: ChatMessage['role'], over: Partial<ChatMessage> = {}): ChatMessage => ({ id, chat_id: 'k1', role, status: 'done', text: id, created_at: at, ...over })
const saved = (id: string, messages: ChatMessage[], actions: object[] = []) => ({ data: { chat: { id, title: `Việc ${id}`, created_at: at, updated_at: at }, messages, actions } })

let streams: { path: string; signal: AbortSignal; emit: Emit }[], threads: WorkThread[]
beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
  i18n.global.locale.value = 'vi'
  streams = []
  threads = []
  mocks.stream.mockReset().mockImplementation((path: string, signal: AbortSignal, emit: Emit) => { streams.push({ path, signal, emit }); return new Promise(() => {}) })
  mocks.api.get.mockReset().mockImplementation((path: string) => Promise.resolve(
    path.endsWith('/threads') ? { data: { threads } }
      : path.endsWith('/chats/k2') ? saved('k2', [said('q2', 'user'), said('r2', 'assistant', { text: '**Xong**' })])
        : path.endsWith('/chats/k1') ? saved('k1', [said('q1', 'user'), said('r1', 'assistant', { status: 'running', text: '' })])
          : path.includes('/messages') ? { data: { messages: [{ id: 'm1', sender_type: 'customer' }, { id: 'm2', sender_type: 'customer' }, { id: 'm3', sender_type: 'agent' }], outgoing: [], has_before: false, has_after: false } }
            : { data: {} }))
  mocks.api.post.mockReset().mockImplementation((path: string, { text }: { text: string }) => Promise.resolve({ data: path.endsWith('/messages')
    ? { chat: { id: 'k1', title: '', created_at: at, updated_at: at }, question: said('q1', 'user', { text }), answer: said('r1', 'assistant', { status: 'running', text: '' }) } : {} }))
})
/** The thread of a page that shows conversation c1. */
async function beside() {
  const store = useConversationStore()
  await store.openConversation('t1', 'c1')
  let thread!: ReturnType<typeof useWorkThread>
  const wrapper = mount(defineComponent({ setup() { thread = useWorkThread(() => 't1', () => 'c1'); return () => h('div') } }))
  thread.chat.enter('t1', 'u1', false)
  return { store, thread, wrapper }
}
const asked = () => mocks.api.post.mock.calls.filter(([path]) => (path as string).endsWith('/app-chat/messages')).map(([, body]) => body)

describe('a thread beside a conversation', () => {
  it('begins at the newest message of the customer, says so to the server once, and gets its id', async () => {
    const { thread } = await beside()
    thread.begin()
    expect([thread.threadId.value, thread.anchorId.value, thread.state.value]).toEqual([NEW_THREAD, 'm2', 'idle'])
    threads = [work('k1', { anchor_message_id: 'm2', state: 'answering' })]
    await thread.give({ ...NO_REPLY, text: 'Xem nợ', internal: true, anchor: 'm1' })
    await flushPromises()
    expect(asked()[0]).toMatchObject({ chat_id: '', text: 'Xem nợ', conversation_id: 'c1', anchor_message_id: 'm1' })
    expect([thread.threadId.value, thread.state.value]).toEqual(['k1', 'answering'])
    streams.at(-1)!.emit('end', said('r1', 'assistant'))
    await flushPromises()
    await thread.chat.send('Còn đơn?')
    expect(asked()[1]).not.toHaveProperty('conversation_id')
  })

  it('leaves one that runs to go on by itself, and follows it again when it is read', async () => {
    const { thread } = await beside()
    thread.open('k1')
    await flushPromises()
    expect([thread.state.value, streams.length]).toEqual(['answering', 1])
    thread.open('k2')
    await flushPromises()
    expect([streams[0]!.signal.aborted, thread.chat.busy, thread.state.value]).toEqual([true, false, 'done'])
    thread.open('k1')
    await flushPromises()
    expect([streams.length, thread.state.value]).toEqual([2, 'answering'])
    thread.leave()
    expect([thread.threadId.value, streams[1]!.signal.aborted]).toEqual(['', true])
  })

  it('keeps what is written to an agent about one customer away from the next one', async () => {
    const { thread } = await beside()
    thread.begin()
    thread.keep({ ...NO_REPLY, text: 'Xem nợ chị Hạnh', internal: true })
    thread.keep({ ...NO_REPLY, text: 'gồm tháng 12', internal: true })
    expect(thread.chat.draft).toBe('Xem nợ chị Hạnh\ngồm tháng 12')
    thread.leave()
    thread.chat.place = { conversation_id: 'c2' }
    expect(thread.chat.draft).toBe('')
    thread.begin('m1')
    expect(thread.chat.draft).toBe('Xem nợ chị Hạnh\ngồm tháng 12')
  })

  it('does not touch the chat of the panel', async () => {
    const panel = useAppChatStore()
    panel.enter('t1', 'u1', true)
    await panel.send('Chào')
    const { thread, wrapper } = await beside()
    thread.open('k2')
    await flushPromises()
    expect([panel.chat?.id, panel.running, streams[0]!.signal.aborted]).toEqual(['k1', true, false])
    wrapper.unmount()
    expect(thread.chat.chat).toBeNull()
    expect(localStorage.getItem('cqa_app_chat:u1:t1')).toContain('k1')
  })
})

describe('the signs of the threads', () => {
  const chip = (list: WorkThread[], openId = '') => mount(WorkChip, { props: { messageId: 'm1', threads: list, openId }, global: { plugins: [i18n], stubs: { VIcon: true } } })

  it('tells first of what waits, then of what runs', () => {
    const list = [work('a'), work('b', { state: 'working' }), work('c', { state: 'waiting' })]
    expect(foremost(list)?.id).toBe('c')
    expect(foremost(list.slice(0, 2))?.id).toBe('b')
    expect(chip(list).get(find('work-chip')).classes()).toContain('is-waiting')
  })

  it('opens an own thread, and of one of a colleague only the list', async () => {
    const own = chip([work('a')])
    await own.get(find('work-chip')).trigger('click')
    expect(own.emitted('open')).toEqual([['a']])
    const other = chip([work('b', { mine: false, owner: { id: 'u2', name: 'Nam' } })])
    expect(other.text()).toContain('Nam')
    expect(other.text()).not.toContain('Việc b')
    await other.get(find('work-chip')).trigger('click')
    expect([other.emitted('open'), other.emitted('list')]).toEqual([undefined, [[]]])
  })

  it('lists what waits first, and shows no words of a colleague', async () => {
    const wrapper = mount(ThreadList, {
      props: { loaded: true, threads: [work('a', { last_text: '**Xong** rồi' }), work('b', { mine: false, title: '', owner: { id: 'u2', name: 'Nam' } }), work('c', { state: 'waiting' })] },
      global: { plugins: [i18n], stubs: { VIcon: true, VBtn: true, AgentTile: true, IdentityAvatar: true } },
    })
    expect(wrapper.findAll('.thread-card strong').map(title => title.text())[0]).toBe('Việc c')
    expect(wrapper.text()).toContain('Xong rồi')
    expect(wrapper.get(find('thread-card-other')).element.tagName).toBe('DIV')
    await wrapper.findAll(find('thread-card'))[0]!.trigger('click')
    expect(wrapper.emitted('open')).toEqual([['c']])
  })
})

it('hands an answer to the reply box in plain words, only where the customer can be answered', async () => {
  const canReply = ref(true)
  const wrapper = mount(defineComponent({
    setup(_, { expose }) {
      const thread = useWorkThread(() => 't1', () => 'c1')
      thread.chat.enter('t1', 'u1', false)
      thread.open('k2')
      expose({ thread })
      return () => h(ThreadChat, { threadId: 'k2', name: 'Việc k2', state: thread.state.value, customer: 'Chị Hạnh', anchor: null, canReply: canReply.value })
    },
  }), { global: { plugins: [i18n], stubs: { VIcon: true, VBtn: true, BotWaiting: true, ChatComposer: { template: '<div />', methods: { focus() {} } }, ChatMessage: { template: '<div class="chat-message"><div class="chat-message__words" /><slot /></div>' } } } })
  await flushPromises()
  await wrapper.get(find('thread-use')).trigger('click')
  expect(wrapper.getComponent(ThreadChat).emitted('use')![0]![0]).toBe('Xong')
  // An answer with a card speaks to the person: "look at it and confirm".
  const { thread } = wrapper.vm as unknown as { thread: ReturnType<typeof useWorkThread> }
  const { actions } = thread.chat
  thread.chat.actions = [{ id: 'a1', message_id: 'r2', status: 'pending' } as never]
  await nextTick()
  expect(wrapper.find(find('thread-use')).exists()).toBe(false)
  thread.chat.actions = actions
  await nextTick()
  expect(wrapper.find(find('thread-use')).exists()).toBe(true)
  canReply.value = false
  await nextTick()
  expect(wrapper.find(find('thread-use')).exists()).toBe(false)
})
