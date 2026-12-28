// @vitest-environment happy-dom
import { AxiosError } from 'axios'
import DOMPurify from 'dompurify'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope, nextTick, ref } from 'vue'
import { renderAnswer, tableText } from '../components/app-chat/answer'
import { suggestionsFor } from '../components/app-chat/suggestions'
import type { ChatMessage } from '../components/app-chat/types'
import { useArtifactRail } from '../composables/useArtifactRail'
import en from '../i18n/en'
import vi_ from '../i18n/vi'
import { useAppChatStore } from '../stores/appChat'
import { useArtifactPanelStore } from '../stores/artifactPanel'
import { DEFAULT_MASCOT, mascotOf } from '../utils/avatar'

type Emit = (name: string, data: unknown) => void
const mocks = vi.hoisted(() => ({ api: { get: vi.fn(), post: vi.fn(), patch: vi.fn(), delete: vi.fn() }, stream: vi.fn() }))
vi.mock('../api', () => ({ default: mocks.api }))
vi.mock('../utils/eventStream', () => ({ readEventStream: mocks.stream }))

const at = '2026-12-25T01:00:00Z'
const chatOf = (id: string) => ({ id, title: `Chat ${id}`, created_at: at, updated_at: at })
const message = (id: string, role: ChatMessage['role'], over: Partial<ChatMessage> = {}): ChatMessage => ({ id, chat_id: 'k1', role, status: 'done', text: id, created_at: at, ...over })
const refused = (code: string, status = 409, body = {}) =>
  new AxiosError('no', undefined, undefined, undefined, { status, data: { error: code, ...body } } as never)

/** The answer that is being written: the test says what arrives and when it breaks off. */
let streams: { path: string; emit: Emit; end: (error?: unknown) => void; signal: AbortSignal }[] = []
beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
  streams = []
  Object.values(mocks.api).forEach(call => call.mockReset().mockResolvedValue({ data: {} }))
  mocks.stream.mockReset().mockImplementation((path: string, signal: AbortSignal, emit: Emit) => new Promise<void>((resolve, reject) => {
    signal.addEventListener('abort', () => reject(new Error('aborted')))
    streams.push({ path, emit, signal, end: error => (error ? reject(error) : resolve()) })
  }))
})

function enter(tenant = 't1', user = 'u1') {
  const chat = useAppChatStore()
  chat.enter(tenant, user, true)
  return chat
}
let asked = 0
function answers(chatId = 'k1') {
  mocks.api.post.mockImplementation((path: string, body: { text: string }) => {
    if (!path.endsWith('/messages')) return Promise.resolve({ data: {} })
    const n = ++asked
    return Promise.resolve({ data: { chat: chatOf(chatId), question: message(`q${n}`, 'user', { text: body.text }), answer: message(`r${n}`, 'assistant', { status: 'running', text: '' }) } })
  })
}
const lastSent = () => mocks.api.post.mock.calls.filter(([path]) => path.endsWith('/messages')).at(-1)![1]

describe('asking', () => {
  it('shows the question at once, follows the steps and keeps the saved answer', async () => {
    const chat = enter()
    answers()
    const sending = chat.send('  Còn hàng không?  ', 'CRM (/crm)')
    expect(chat.messages.map(m => [m.role, m.status, m.text])).toEqual([['user', 'done', 'Còn hàng không?'], ['assistant', 'running', '']])
    await sending
    expect(lastSent()).toEqual({ chat_id: '', replace: '', text: 'Còn hàng không?', page: 'CRM (/crm)' })
    const { emit, end, path } = streams[0]!
    const id = chat.messages[1]!.id
    expect(path).toBe(`/tenants/t1/app-chat/messages/${id}/events`)
    emit('step', { index: 0, step: { tool: 'search_products', status: 'running' } })
    emit('step', { index: 0, step: { tool: 'search_products', status: 'done' } })
    expect(chat.messages[1]!.steps).toEqual([{ tool: 'search_products', status: 'done' }])
    emit('end', message(id, 'assistant', { text: 'Còn 42 cái.' }))
    end()
    await flushPromises()
    expect(chat.busy).toBe(false)
    expect(chat.messages[1]!.text).toBe('Còn 42 cái.')
    expect(chat.unread).toBe(true)
    expect(chat.pulse?.mood).toBe('happy')
  })

  it('shows the name a new chat gets, also after the answer, and keeps one the person chose', async () => {
    vi.useFakeTimers()
    try {
      const chat = enter()
      answers()
      const saved = (title: string) => mocks.api.get.mockResolvedValue({ data: { chat: { ...chatOf('k1'), title } } })
      const reads = () => mocks.api.get.mock.calls.filter(([path]) => path.endsWith('/chats/k1')).length
      await chat.send('Chào em, còn hàng không?')
      const was = chat.chat!.title
      streams[0]!.emit('end', message(chat.messages[1]!.id, 'assistant'))
      saved(was)
      await vi.advanceTimersByTimeAsync(2000)
      expect(chat.chat!.title).toBe(was)
      saved('Tồn kho')
      await vi.advanceTimersByTimeAsync(3000)
      expect(chat.chat!.title).toBe('Tồn kho')
      await vi.advanceTimersByTimeAsync(20_000)
      expect(reads()).toBe(2)

      // Away when it was named, and back before that: the name still comes.
      chat.newChat()
      saved(was)
      await chat.send('Doanh thu?')
      streams.at(-1)!.emit('end', message(chat.messages[1]!.id, 'assistant'))
      chat.newChat()
      await vi.advanceTimersByTimeAsync(2500)
      await chat.openChat('k1')
      expect(chat.chat!.title).toBe(was)
      saved('Doanh thu')
      await vi.advanceTimersByTimeAsync(20_000)
      expect(chat.chat!.title).toBe('Doanh thu')
      const before = reads()

      chat.newChat()
      await chat.send('Doanh thu?')
      await chat.rename('k1', 'Của tôi')
      await vi.advanceTimersByTimeAsync(20_000)
      expect(chat.chat!.title).toBe('Của tôi')
      expect(reads()).toBe(before)
    } finally { vi.useRealTimers() }
  })

  it('gives the text back when it was not sent', async () => {
    const chat = enter()
    mocks.api.post.mockRejectedValue(refused('too_many_turns', 429))
    chat.draft = ''
    expect(await chat.send('Doanh thu hôm nay?')).toBe(false)
    expect(chat.messages).toEqual([])
    expect(chat.problem).toBe('too_many_turns')
    expect(chat.draft).toBe('Doanh thu hôm nay?')
    expect(chat.busy).toBe(false)
  })

  it('keeps the text of a new chat while another one is being answered', async () => {
    const chat = enter()
    answers()
    await chat.send('một')
    chat.newChat()
    expect(await chat.send('hai')).toBe(false)
    expect(chat.problem).toBe('turn_running')
    expect(chat.draft).toBe('hai')
  })

  it('sends what was written meanwhile after a good answer, and gives it back after a stopped one', async () => {
    const chat = enter()
    answers()
    await chat.send('một')
    await chat.send('hai')
    await chat.send('ba')
    expect(chat.queued?.text).toBe('hai\nba')
    streams[0]!.emit('end', message(chat.messages[1]!.id, 'assistant'))
    streams[0]!.end()
    await flushPromises()
    expect(lastSent()).toMatchObject({ chat_id: 'k1', text: 'hai\nba' })
    await chat.send('bốn')
    streams[1]!.emit('end', message(chat.messages.at(-1)!.id, 'assistant', { status: 'stopped' }))
    await flushPromises()
    expect(chat.queued).toBeNull()
    expect(chat.draft).toBe('bốn')
  })

  it('sends what waits to its own chat, whichever one is on screen, and keeps it out of the others', async () => {
    const chat = enter()
    answers()
    await chat.send('một')
    await chat.send('hai')
    expect(chat.waiting?.text).toBe('hai')
    const running = chat.messages[1]!.id
    chat.newChat()
    expect(chat.waiting).toBeNull()
    streams[0]!.emit('end', message(running, 'assistant'))
    await flushPromises()
    expect(lastSent()).toMatchObject({ chat_id: 'k1', text: 'hai' })
    expect(chat.messages).toEqual([])
    expect(chat.running).toBe(false)
    expect(chat.busy).toBe(true)
  })

  it('keeps a new chat apart from the first message of another one that is still on its way', async () => {
    const chat = enter()
    let reply!: (value: unknown) => void
    mocks.api.post.mockImplementation(() => new Promise(resolve => { reply = resolve }))
    const sending = chat.send('một')
    await chat.send('hai')
    chat.newChat()
    chat.draft = 'chuyện khác'
    expect(chat.running).toBe(false)
    expect(chat.waiting).toBeNull()
    reply({ data: { chat: chatOf('k1'), question: message('q1', 'user'), answer: message('r1', 'assistant', { status: 'running' }) } })
    await sending
    expect(chat.chat).toBeNull()
    expect(chat.messages).toEqual([])
    expect(chat.draft).toBe('chuyện khác')
    expect(chat.queued).toMatchObject({ chatId: 'k1', text: 'hai' })
  })

  it('moves what is written meanwhile into the chat that gets its id', async () => {
    const chat = enter()
    answers()
    const sending = chat.send('một')
    chat.draft = 'viết tiếp'
    await sending
    expect(chat.chat!.id).toBe('k1')
    expect(chat.draft).toBe('viết tiếp')
    chat.newChat()
    expect(chat.draft).toBe('')
  })

  it('gives back everything that was written, in its order', async () => {
    const chat = enter()
    let refuse!: (error: unknown) => void
    mocks.api.post.mockImplementation(() => new Promise((_, reject) => { refuse = reject }))
    const sending = chat.send('một')
    await chat.send('hai')
    chat.draft = 'ba'
    refuse(refused('too_many_turns', 429))
    expect(await sending).toBe(false)
    expect(chat.draft).toBe('một\nhai\nba')
  })

  it('sends what waits also while its chat is being read, or could not be', async () => {
    const chat = enter()
    answers()
    await chat.send('một')
    const first = chat.messages[1]!.id
    await chat.send('hai')
    chat.newChat()
    const replies: ((value: unknown) => void)[] = []
    mocks.api.get.mockImplementation(() => new Promise(resolve => { replies.push(resolve) }))
    void chat.openChat('k1')
    expect(chat.loading).toBe(true)
    streams[0]!.emit('end', message(first, 'assistant'))
    await flushPromises()
    expect(lastSent()).toMatchObject({ chat_id: 'k1', text: 'hai' })
    // The chat is read again with the message in it; the first reading no longer counts.
    expect(replies).toHaveLength(2)
    replies[0]!({ data: { chat: chatOf('k1'), messages: [], actions: [] } })
    replies[1]!({ data: { chat: chatOf('k1'), messages: [message('q', 'user'), message(first, 'assistant'), message('q2', 'user', { text: 'hai' }), message(`r${asked}`, 'assistant', { status: 'running' })], actions: [] } })
    await flushPromises()
    expect(chat.messages).toHaveLength(4)
    expect(chat.running).toBe(true)
    expect(chat.draft).toBe('')
  })

  it('keeps the conversation on screen when it cannot be read again', async () => {
    const chat = enter()
    mocks.api.get.mockResolvedValueOnce({ data: { chat: chatOf('k1'), messages: [message('r1', 'assistant')], actions: [{ id: 'a1', message_id: 'r1', status: 'pending' }] } })
    await chat.openChat('k1')
    chat.view = 'history'
    mocks.api.get.mockRejectedValue(new AxiosError('Network Error'))
    mocks.api.post.mockRejectedValue(new AxiosError('Network Error'))
    expect(await chat.confirm('a1')).toBe('offline')
    await flushPromises()
    expect(chat.loadFailed).toBe(false)
    expect(chat.messages).toHaveLength(1)
    expect(chat.actions[0]!.status).toBe('pending')
    expect(chat.view).toBe('history')
  })

  it('finds a message that arrived though its answer was lost', async () => {
    const chat = enter()
    const old = [message('q1', 'user'), message('r1', 'assistant')]
    mocks.api.get.mockResolvedValueOnce({ data: { chat: chatOf('k1'), messages: old, actions: [] } })
    await chat.openChat('k1')
    mocks.api.post.mockRejectedValue(new AxiosError('Network Error'))
    mocks.api.get.mockResolvedValue({ data: { chat: chatOf('k1'), messages: [...old, message('q2', 'user', { text: 'hai' }), message('r2', 'assistant', { status: 'running' })], actions: [] } })
    const sending = chat.send('hai')
    await flushPromises()
    expect(await sending).toBe(true)
    await flushPromises()
    expect(chat.messages.map(m => m.id)).toEqual(['q1', 'r1', 'q2', 'r2'])
    expect(chat.draft).toBe('')
    expect(chat.problem).toBe('')
    expect(chat.running).toBe(true)
    expect(streams.filter(s => !s.signal.aborted)).toHaveLength(1)
  })

  it('does not give back a message whose answer was found while it was on its way', async () => {
    const chat = enter()
    mocks.api.get.mockResolvedValueOnce({ data: { chat: chatOf('k1'), messages: [], actions: [] } })
    await chat.openChat('k1')
    let fail!: (error: unknown) => void
    mocks.api.post.mockReturnValue(new Promise((_, reject) => { fail = reject }))
    const sending = chat.send('một')
    chat.newChat()
    mocks.api.get.mockResolvedValue({ data: { chat: chatOf('k1'), messages: [message('q1', 'user', { text: 'một' }), message('r1', 'assistant', { status: 'running' })], actions: [] } })
    await chat.openChat('k1')
    fail(new AxiosError('Network Error'))
    expect(await sending).toBe(true)
    expect([chat.draft, chat.problem, chat.running]).toEqual(['', '', true])
    expect(chat.messages.map(m => m.id)).toEqual(['q1', 'r1'])
  })

  it('gives a message back when what is followed meanwhile is the answer to another one', async () => {
    const chat = enter()
    const other = { data: { chat: chatOf('k2'), messages: [message('qb', 'user', { chat_id: 'k2' }), message('rb', 'assistant', { chat_id: 'k2', status: 'running' })], actions: [] } }
    for (const error of [refused('turn_running'), new AxiosError('Network Error')]) {
      chat.newChat()
      mocks.api.get.mockResolvedValue({ data: { chat: chatOf('k1'), messages: [message('q1', 'user'), message('r1', 'assistant')], actions: [] } })
      await chat.openChat('k1')
      let fail!: (error: unknown) => void
      mocks.api.post.mockReturnValue(new Promise((_, reject) => { fail = reject }))
      const sending = chat.send('chữ dài của tôi')
      mocks.api.get.mockResolvedValue(other)
      await chat.openChat('k2')
      fail(error)
      expect(await sending).toBe(false)
      expect(chat.messages.map(m => m.id)).toEqual(['qb', 'rb'])
      expect(chat.running).toBe(true)
      expect(chat.draft).toBe('')
      mocks.api.get.mockResolvedValue({ data: { chat: chatOf('k1'), messages: [message('q1', 'user'), message('r1', 'assistant')], actions: [] } })
      await chat.openChat('k1')
      expect(chat.draft).toBe('chữ dài của tôi')
      chat.draft = ''
      const live = streams.at(-1)!
      live.emit('end', message('rb', 'assistant', { chat_id: 'k2' }))
      live.end()
      await flushPromises()
      expect(chat.busy).toBe(false)
    }
  })

  it('keeps a changed question as the draft of its chat when the person is elsewhere by then', async () => {
    const chat = enter()
    mocks.api.get.mockResolvedValue({ data: { chat: chatOf('k1'), messages: [message('q1', 'user'), message('r1', 'assistant')], actions: [] } })
    await chat.openChat('k1')
    let fail!: (error: unknown) => void
    mocks.api.post.mockReturnValue(new Promise((_, reject) => { fail = reject }))
    const sending = chat.send('q1 sửa', '', 'q1')
    chat.newChat()
    fail(refused('too_many_turns', 429))
    expect(await sending).toBe(false)
    expect([chat.draft, chat.editing]).toEqual(['', null])
    await chat.openChat('k1')
    expect(chat.draft).toBe('q1 sửa')
    // The question itself is gone: another window asked it anew.
    chat.draft = ''
    mocks.api.post.mockRejectedValue(refused('not_found', 404))
    expect(await chat.send('q0 sửa', '', 'q0')).toBe(false)
    expect(chat.draft).toBe('q0 sửa')
  })

  it('does not send what waits for a chat that has no id yet', async () => {
    const chat = enter()
    mocks.api.post.mockReturnValue(new Promise(() => {}))
    void chat.send('một')
    await chat.send('hai')
    chat.newChat()
    mocks.api.get.mockResolvedValue({ data: { chat: chatOf('k1'), messages: [message('q1', 'user', { text: 'một' }), message('r1', 'assistant', { status: 'running' })], actions: [] } })
    await chat.openChat('k1')
    streams[0]!.emit('end', message('r1', 'assistant'))
    await flushPromises()
    expect(mocks.api.post.mock.calls.filter(([path]) => path.endsWith('/messages'))).toHaveLength(1)
    chat.newChat()
    expect(chat.draft).toBe('hai')
  })

  it('gives a changed question back into its place, and leaves one asked again as it was', async () => {
    const chat = enter()
    const saved = { data: { chat: chatOf('k1'), messages: [message('q1', 'user'), message('r1', 'assistant')], actions: [] } }
    mocks.api.get.mockResolvedValue(saved)
    await chat.openChat('k1')
    mocks.api.post.mockRejectedValue(refused('too_many_turns', 429))
    expect(await chat.send('q1', 'CRM (/crm)', 'q1')).toBe(false)
    expect(chat.editing).toBeNull()
    expect(await chat.send('q1 sửa', 'CRM (/crm)', 'q1')).toBe(false)
    expect(chat.editing).toEqual({ id: 'q1', page: 'CRM (/crm)', text: 'q1 sửa', files: [], mentions: [], keep: [] })
    expect(chat.messages.map(m => m.id)).toEqual(['q1', 'r1'])
    expect(chat.draft).toBe('')
    chat.newChat()
    expect(chat.editing).toBeNull()
  })

  it('says so when it waits for an answer that nobody follows', async () => {
    const chat = enter()
    answers()
    await chat.send('một')
    mocks.api.get.mockRejectedValue(new AxiosError('Network Error'))
    streams[0]!.emit('gone', null)
    streams[0]!.end()
    await flushPromises()
    expect(chat.busy).toBe(false)
    expect(chat.loadFailed).toBe(true)
  })

  it('closes the stream of an answer that is found done, and goes on with what waits', async () => {
    const chat = enter()
    answers()
    await chat.send('một')
    const id = chat.messages[1]!.id
    await chat.send('hai')
    mocks.api.get.mockResolvedValue({ data: { chat: chatOf('k1'), messages: [message('q', 'user'), message(id, 'assistant', { text: 'xong' })], actions: [] } })
    await chat.openChat('k1')
    expect(streams[0]!.signal.aborted).toBe(true)
    await flushPromises()
    expect(lastSent()).toMatchObject({ chat_id: 'k1', text: 'hai' })
    expect(chat.running).toBe(true)
    expect(chat.queued).toBeNull()
  })

  it('sends nothing into a chat that is not there yet', async () => {
    const chat = enter()
    mocks.api.get.mockRejectedValue(new AxiosError('Network Error'))
    const opening = chat.openChat('k1')
    expect(await chat.send('một')).toBe(false)
    await opening
    expect(chat.loadFailed).toBe(true)
    expect(await chat.send('một')).toBe(false)
    expect(mocks.api.post).not.toHaveBeenCalled()
  })

  it('takes the steps up from the first one on coming back to an answer', async () => {
    const chat = enter()
    answers()
    await chat.send('một')
    const id = chat.messages[1]!.id
    streams[0]!.emit('step', { index: 0, step: { tool: 'a', status: 'done' } })
    chat.newChat()
    mocks.api.get.mockResolvedValue({ data: { chat: chatOf('k1'), messages: [message('q', 'user'), message(id, 'assistant', { status: 'running', text: '' })], actions: [] } })
    await chat.openChat('k1')
    expect(streams[0]!.signal.aborted).toBe(true)
    expect(streams).toHaveLength(2)
    streams[1]!.emit('step', { index: 0, step: { tool: 'a', status: 'done' } })
    streams[1]!.emit('step', { index: 1, step: { tool: 'b', status: 'running' } })
    expect(chat.messages[1]!.steps!.map(s => s.tool)).toEqual(['a', 'b'])
    expect(chat.running).toBe(true)
  })

  it('does not let an older reading take away a message that was just sent', async () => {
    const chat = enter()
    mocks.api.get.mockResolvedValue({ data: { chat: chatOf('k1'), messages: [message('q1', 'user'), message('r1', 'assistant')], actions: [] } })
    await chat.openChat('k1')
    answers()
    asked = 20
    const sending = chat.send('hai')
    await chat.openChat('k1')
    expect(chat.messages).toHaveLength(4)
    expect(chat.running).toBe(true)
    await sending
    expect(chat.messages.map(m => m.id)).toEqual(['q1', 'r1', 'q21', 'r21'])
  })

  it('asks an earlier question again in place of what followed it', async () => {
    const chat = enter()
    mocks.api.get.mockResolvedValue({ data: { chat: chatOf('k1'), messages: ['q1', 'r1', 'q2', 'r2'].map((id, i) => message(id, i % 2 ? 'assistant' : 'user')), actions: [{ id: 'a1', message_id: 'r1' }, { id: 'a2', message_id: 'r2', status: 'done' }, { id: 'a3', message_id: 'r2', status: 'pending' }] } })
    await chat.openChat('k1')
    answers()
    asked = 8
    await chat.send('q2 sửa', '', 'q2')
    expect(lastSent()).toMatchObject({ chat_id: 'k1', replace: 'q2', text: 'q2 sửa' })
    expect(chat.messages.map(m => m.id)).toEqual(['q1', 'r1', 'q9', 'r9'])
    // What was done stays, under the new answer.
    expect(chat.actions.map(a => [a.id, a.message_id])).toEqual([['a1', 'r1'], ['a2', 'r9']])
  })

  it('reads the chat again when the running answer is gone', async () => {
    const chat = enter()
    answers()
    await chat.send('một')
    mocks.api.get.mockResolvedValue({ data: { chat: chatOf('k1'), messages: [message('q', 'user'), message('r', 'assistant', { status: 'failed', error: 'interrupted' })], actions: [] } })
    streams[0]!.emit('gone', null)
    streams[0]!.end()
    await flushPromises()
    expect(chat.busy).toBe(false)
    expect(chat.messages.at(-1)!.error).toBe('interrupted')
  })

  it('joins a stream again after it breaks', async () => {
    vi.useFakeTimers()
    try {
      const chat = enter()
      answers()
      await chat.send('một')
      streams[0]!.end(new Error('network'))
      await vi.advanceTimersByTimeAsync(2100)
      expect(streams).toHaveLength(2)
      expect(streams[1]!.path).toBe(streams[0]!.path)
      expect(chat.busy).toBe(true)
    } finally { vi.useRealTimers() }
  })
})

describe('whose chat it is', () => {
  it('drops everything when the company or the person changes', async () => {
    const chat = enter()
    answers()
    await chat.send('bí mật của t1')
    const { emit, signal } = streams[0]!
    const id = chat.messages[1]!.id
    chat.enter('t2', 'u1', true)
    expect(signal.aborted).toBe(true)
    emit('step', { index: 0, step: { tool: 'x', status: 'done' } })
    expect(chat.messages).toEqual([])
    expect(chat.busy).toBe(false)
    expect(id).toBeTruthy()
    chat.enter('t1', 'u2', true)
    expect(mocks.api.get.mock.calls.filter(([path]) => path.includes('/chats/'))).toEqual([])
  })

  it('does not show an old company\'s answer that comes late', async () => {
    const chat = enter()
    let reply!: (value: unknown) => void
    mocks.api.get.mockImplementation((path: string) => path.includes('/chats/') ? new Promise(resolve => { reply = resolve }) : Promise.resolve({ data: {} }))
    const opening = chat.openChat('k1')
    chat.enter('t2', 'u1', true)
    reply({ data: { chat: chatOf('k1'), messages: [message('q', 'user')], actions: [] } })
    await opening
    expect(chat.messages).toEqual([])
    expect(chat.chat).toBeNull()
  })

  it('comes back to the last chat, and forgets one that is gone', async () => {
    localStorage.setItem('cqa_app_chat:u1:t1', JSON.stringify({ open: true, chat: 'k1' }))
    mocks.api.get.mockImplementation((path: string) => path.includes('/chats/') ? Promise.reject(refused('not_found', 404)) : Promise.resolve({ data: { ready: true, problem: '', tools: [], max_text: 9 } }))
    const chat = enter()
    expect(chat.isOpen).toBe(true)
    await flushPromises()
    expect(chat.chat).toBeNull()
    expect(JSON.parse(localStorage.getItem('cqa_app_chat:u1:t1')!).chat).toBe('')
  })

  it('stays closed on a phone, though it was left open', () => {
    localStorage.setItem('cqa_app_chat:u1:t1', JSON.stringify({ open: true }))
    const chat = useAppChatStore()
    chat.enter('t1', 'u1', false)
    expect(chat.isOpen).toBe(false)
  })
})

describe('a card', () => {
  const action = { id: 'a1', message_id: 'r1', tool: 'remember', status: 'pending', card: {}, expires_at: at }
  async function withCard() {
    const chat = enter()
    mocks.api.get.mockResolvedValue({ data: { chat: chatOf('k1'), messages: [message('r1', 'assistant')], actions: [action] } })
    await chat.openChat('k1')
    return chat
  }

  it('is carried out once confirmed', async () => {
    const chat = await withCard()
    mocks.api.post.mockResolvedValue({ data: { action: { ...action, status: 'done', result: 'Đã nhớ.' } } })
    const confirming = chat.confirm('a1')
    expect(chat.actions[0]!.status).toBe('executing')
    expect(await confirming).toBe('')
    expect(chat.actions[0]).toMatchObject({ status: 'done', result: 'Đã nhớ.' })
  })

  it('stays as it is when the stream tells of it again', async () => {
    const chat = enter()
    answers()
    await chat.send('nhớ giúp')
    streams[0]!.emit('action', action)
    mocks.api.post.mockResolvedValue({ data: { action: { ...action, status: 'done' } } })
    await chat.confirm('a1')
    streams[0]!.emit('action', action)
    expect(chat.actions.map(a => a.status)).toEqual(['done'])
  })

  it('shows what the server says when it was closed elsewhere', async () => {
    const chat = await withCard()
    mocks.api.post.mockRejectedValue(refused('action_closed', 409, { action: { ...action, status: 'dismissed' } }))
    expect(await chat.confirm('a1')).toBe('action_closed')
    expect(chat.actions[0]!.status).toBe('dismissed')
  })

  it('asks the server again when no answer came: it may have been done', async () => {
    const chat = await withCard()
    mocks.api.post.mockRejectedValue(new AxiosError('Network Error'))
    mocks.api.get.mockResolvedValue({ data: { chat: chatOf('k1'), messages: [message('r1', 'assistant')], actions: [{ ...action, status: 'done' }] } })
    expect(await chat.confirm('a1')).toBe('offline')
    await flushPromises()
    expect(chat.actions[0]!.status).toBe('done')
  })

  it('looks again while a card is still being carried out, as long as its chat is there', async () => {
    vi.useFakeTimers()
    try {
      const chat = enter()
      const as = (status: string) => ({ data: { chat: chatOf('k1'), messages: [message('r1', 'assistant')], actions: [{ ...action, status }] } })
      mocks.api.get.mockResolvedValue(as('executing'))
      await chat.openChat('k1')
      await vi.advanceTimersByTimeAsync(4000)
      expect(chat.actions[0]!.status).toBe('executing')
      mocks.api.get.mockResolvedValue(as('done'))
      await vi.advanceTimersByTimeAsync(4000)
      expect(chat.actions[0]!.status).toBe('done')
      await vi.advanceTimersByTimeAsync(20_000)
      expect(mocks.api.get).toHaveBeenCalledTimes(3)
      mocks.api.get.mockResolvedValue(as('executing'))
      await chat.openChat('k1')
      chat.newChat()
      await vi.advanceTimersByTimeAsync(20_000)
      expect(mocks.api.get).toHaveBeenCalledTimes(4)
      // Another window confirmed it first.
      mocks.api.get.mockResolvedValue(as('pending'))
      await chat.openChat('k1')
      mocks.api.post.mockRejectedValue(refused('action_closed', 409, { action: { ...action, status: 'executing' } }))
      mocks.api.get.mockResolvedValue(as('done'))
      await chat.confirm('a1')
      expect(chat.actions[0]!.status).toBe('executing')
      await vi.advanceTimersByTimeAsync(4000)
      expect(chat.actions[0]!.status).toBe('done')
      // No use asking on when the server refuses.
      mocks.api.get.mockResolvedValue(as('executing'))
      await chat.openChat('k1')
      mocks.api.get.mockReset().mockRejectedValue(refused('forbidden', 403))
      await vi.advanceTimersByTimeAsync(20_000)
      expect(mocks.api.get).toHaveBeenCalledTimes(1)
    } finally { vi.useRealTimers() }
  })
})

describe('an answer on screen', () => {
  const show = (text: string) => {
    const box = document.createElement('div')
    box.innerHTML = renderAnswer(text, { copyTable: 'Copy' })
    return box
  }

  it('opens pages of the app in the app, and says where other links lead', () => {
    const [inside, api, outside] = show(`[CRM](/t1/crm?tab=orders) [tệp](${location.origin}/api/v1/x) [Bấm đây](https://evil.example/a?b=1)`).querySelectorAll('a')
    expect(inside!.dataset.inApp).toBe('')
    expect(inside!.getAttribute('href')).toBe('/t1/crm?tab=orders')
    expect(api!.dataset.inApp).toBeUndefined()
    expect(outside!.target).toBe('_blank')
    expect(outside!.rel).toBe('noopener noreferrer')
    expect(outside!.textContent).toBe('Bấm đây (evil.example)')
  })

  // DOMPurify does not clean in happy-dom (see artifact-panel.spec.ts); in a browser it does.
  const cleans = DOMPurify(window).sanitize('<b>x</b><script>y</script>') === '<b>x</b>'
  it.skipIf(!cleans)('runs nothing and fetches nothing', () => {
    const box = show('<img src=x onerror=alert(1)> ![x](https://evil.example/?q=1) [a](javascript:alert(1)) <script>1</script><button data-copy-table>x</button>')
    expect(box.innerHTML).not.toMatch(/onerror|script|evil\.example|<button/)
    expect(box.querySelector('a')).toBeNull()
  })

  it('does not let an answer dress up as a part of the app', () => {
    const box = show('x <a href="https://evil.example/" class="v-overlay v-overlay--active" data-in-app id="app">CRM</a>')
    expect(box.querySelector('a')!.outerHTML).toBe('<a href="https://evil.example/" target="_blank" rel="noopener noreferrer">CRM<small> (evil.example)</small></a>')
  })

  it('copies a table the way a spreadsheet takes it', () => {
    const box = show('Tồn kho:\n\n| Mã | Tồn |\n|---|---:|\n| POLO | 42 |')
    expect(box.querySelector('[data-copy-table]')!.textContent).toBe('Copy')
    expect(tableText(box.querySelector('table')!)).toBe('Mã\tTồn\nPOLO\t42')
  })
})

describe('small things', () => {
  it('waits for a stopped answer to end before its chat is deleted', async () => {
    vi.useFakeTimers()
    try {
      const chat = enter()
      answers()
      await chat.send('một')
      mocks.api.delete.mockRejectedValueOnce(refused('turn_running'))
      const removing = chat.remove('k1')
      await vi.advanceTimersByTimeAsync(1000)
      await removing
      expect(mocks.api.delete).toHaveBeenCalledTimes(2)
      expect(chat.chat).toBeNull()
    } finally { vi.useRealTimers() }
  })

  it('suggests only what this person may ask, the open page first', () => {
    const may = (...names: string[]) => ({ ready: true, problem: '', max_text: 1, tools: names.map(name => ({ name, writes: false })) })
    expect(suggestionsFor(null, 'crm')).toEqual([])
    expect(suggestionsFor(may('internal_work_find', 'lookup_order'), 'crm')).toEqual(['apc_ask_order', 'apc_ask_my_work'])
    // Documents are found in either store.
    for (const store of ['search_knowledge', 'search_drive']) expect(suggestionsFor(may('internal_work_find', store), 'knowledge')).toEqual(['apc_ask_knowledge', 'apc_ask_my_work'])
    expect(suggestionsFor(may('internal_work_find', 'cqa_list_complaints', 'inventory_by_sku', 'lookup_order', 'cqa_get_stats'), '')).toHaveLength(4)
  })

  it('has the mascot the person picked, or the one of the app', () => {
    expect(mascotOf('mascot:fox')).toBe('fox')
    for (const other of ['photo:123e4567-e89b-12d3-a456-426614174000', 'https://a.b/c.png', 'mascot:nobody', '', undefined]) expect(mascotOf(other)).toBe(DEFAULT_MASCOT)
  })

  it('says the same things in both languages', () => {
    const keys = (all: object) => Object.keys(all).filter(key => key.startsWith('apc_')).sort()
    expect(keys(vi_)).toEqual(keys(en))
    expect(keys(vi_).length).toBeGreaterThan(100)
  })

  it('folds the side menu while the chat is on screen, and gives it back', async () => {
    const rail = ref(false)
    const scope = effectScope()
    scope.run(() => useArtifactRail(rail))
    const chat = useAppChatStore(), panel = useArtifactPanelStore()
    chat.visible = true
    await nextTick()
    expect(rail.value).toBe(true)
    // An artifact takes the place of the chat: the menu does not flash open.
    chat.visible = false
    panel.open({ id: 'a', name: 'a.md', href: '/a', tenantId: 't1' })
    await nextTick()
    expect(rail.value).toBe(true)
    panel.close()
    await nextTick()
    expect(rail.value).toBe(false)
    // Unfolded by hand while the chat is open: it stays unfolded.
    chat.visible = true
    await nextTick()
    rail.value = false
    chat.visible = false
    await nextTick()
    expect(rail.value).toBe(false)
    scope.stop()
  })
})
