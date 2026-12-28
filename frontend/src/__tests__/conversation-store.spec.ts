// @vitest-environment happy-dom
import { AxiosError } from 'axios'
import { flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { inboxErrorCode, useConversationStore, type Conversation, type Message, type OutgoingMessage } from '../stores/conversations'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), delete: vi.fn() }))
vi.mock('../api', () => ({ default: api }))

const me = { id: 'u1', name: 'Vy' }
const row = (id: string, at: string, over: Partial<Conversation> = {}): Conversation => ({ id, channel_id: 'ch', channel_name: 'BBI', channel_type: 'zalo_oa', customer_name: id, last_message_at: at, message_count: 1, created_at: at, ...over })
const message = (id: string, over: Partial<Message> = {}): Message => ({ id, sender_type: 'customer', sender_name: 'Hạnh', content: id, content_type: 'text', attachments: '[]', sent_at: '2026-12-28T01:00:00Z', ...over })
const send = { allowed: true, reason: '', max_text: 2000, max_files: 5, max_file_mb: 5, accept: ['.jpg'], sender_name: 'BBI' }
const page = (messages: Message[], over: object = {}) => ({ data: { conversation: { id: 'c1', customer_name: 'Hạnh', message_count: 9 }, messages, outgoing: [], send, has_before: false, has_after: false, ...over } })
const refused = (status: number, data: object) => new AxiosError('refused', '', undefined, undefined, { status, data } as never)
/** An answer that comes when the test says so. */
function later<T>() { let give!: (value: T) => void, fail!: (error: unknown) => void; const promise = new Promise<T>((yes, no) => { give = yes; fail = no }); return { promise, give, fail } }

let store: ReturnType<typeof useConversationStore>
beforeEach(() => {
  setActivePinia(createPinia())
  for (const call of Object.values(api)) call.mockReset()
  vi.stubGlobal('URL', Object.assign(URL, { createObjectURL: () => 'blob:picture', revokeObjectURL: vi.fn() }))
  store = useConversationStore()
})
const ids = () => store.messages.map(m => m.id)
const out = () => store.outgoing.map(o => [o.text || o.attachments[0]?.name, o.status])
async function openWith(...messages: Message[]) {
  api.get.mockResolvedValueOnce(page(messages))
  await store.openConversation('t1', 'c1')
}

describe('the list of conversations', () => {
  it('goes on where it ended, and shows no row twice', async () => {
    api.get.mockResolvedValueOnce({ data: { data: [row('a', '3'), row('b', '2')], total: 3, next_cursor: 'n1', counts: { unread: 1, waiting: 0 } } })
    await store.fetchConversations('t1')
    api.get.mockResolvedValueOnce({ data: { data: [row('b', '2'), row('c', '1')], total: 3, next_cursor: '' } })
    await store.fetchMoreConversations('t1')
    expect(api.get).toHaveBeenLastCalledWith('/tenants/t1/conversations', { params: { per_page: 30, cursor: 'n1' } })
    expect(store.conversations.map(c => c.id)).toEqual(['a', 'b', 'c'])
    await store.fetchMoreConversations('t1')
    expect(api.get).toHaveBeenCalledTimes(2)
  })

  it('reads its top again without losing what was loaded further down', async () => {
    api.get.mockResolvedValueOnce({ data: { data: [row('a', '5'), row('b', '4'), row('c', '3'), row('d', '2')], total: 5, next_cursor: 'n1' } })
    await store.fetchConversations('t1')
    api.get.mockResolvedValueOnce({ data: { data: [row('d', '6'), row('a', '5')], total: 5, next_cursor: 'n0' } })
    await store.refreshConversations('t1')
    expect(store.conversations.map(c => c.id)).toEqual(['d', 'a', 'b', 'c'])
    expect(store.cursor).toBe('n1')
  })

  it('keeps the open conversation although it left the view, and drops an answer for another view', async () => {
    api.get.mockResolvedValueOnce({ data: { data: [row('a', '5'), row('b', '4')], total: 2, next_cursor: '' } })
    await store.fetchConversations('t1', { view: 'unread' })
    api.get.mockResolvedValueOnce({ data: { data: [row('b', '4')], total: 1, next_cursor: '' } })
    await store.refreshConversations('t1', { view: 'unread' }, 'a')
    expect(store.conversations.map(c => c.id)).toEqual(['a', 'b'])

    const slow = later<unknown>()
    api.get.mockReturnValueOnce(slow.promise)
    const refresh = store.refreshConversations('t1', { view: 'unread' })
    api.get.mockResolvedValueOnce({ data: { data: [row('z', '9')], total: 1, next_cursor: '' } })
    await store.fetchConversations('t1')
    slow.give({ data: { data: [row('b', '4')], total: 1 } })
    await refresh
    expect(store.conversations.map(c => c.id)).toEqual(['z'])
  })

  it('takes the unread sign off at once', async () => {
    api.get.mockResolvedValueOnce({ data: { data: [row('c1', '5', { unread_count: 3 })], total: 1, next_cursor: '', counts: { unread: 2, waiting: 0 } } })
    await store.fetchConversations('t1')
    api.post.mockResolvedValueOnce({ data: {} })
    await store.markRead('t1', 'c1', 'm9')
    expect([store.conversations[0]!.unread_count, store.counts.unread]).toEqual([0, 1])
    expect(api.post).toHaveBeenCalledWith('/tenants/t1/conversations/c1/read', { until: 'm9' })
  })
})

describe('the open conversation', () => {
  it('grows at both ends and lays what is new over what is there', async () => {
    api.get.mockResolvedValueOnce(page([message('m3'), message('m4')], { has_before: true, has_after: true }))
    await store.openConversation('t1', 'c1', { around: 'm3' })
    api.get.mockResolvedValueOnce(page([message('m1'), message('m2')]))
    await store.fetchBefore('t1')
    expect(api.get).toHaveBeenLastCalledWith('/tenants/t1/conversations/c1/messages', { params: { limit: 50, before: 'm3' } })
    // The newest ones do not touch this stretch yet: nothing is shown with a gap in it.
    api.get.mockResolvedValueOnce(page([message('m9')]))
    await store.refreshMessages('t1')
    expect(ids()).toEqual(['m1', 'm2', 'm3', 'm4'])
    api.get.mockResolvedValueOnce(page([message('m4'), message('m5')]))
    await store.fetchAfter('t1')
    api.get.mockResolvedValueOnce(page([message('m5'), message('m6')], { has_before: true }))
    await store.refreshMessages('t1')
    expect([ids(), store.hasBefore, store.hasAfter]).toEqual([['m1', 'm2', 'm3', 'm4', 'm5', 'm6'], false, false])
  })

  it('begins anew at the end when more came than was read', async () => {
    await openWith(message('m1'))
    api.get.mockResolvedValueOnce(page([message('m80')], { has_before: true }))
    await store.refreshMessages('t1')
    expect([ids(), store.hasBefore]).toEqual([['m80'], true])
  })

  it('is there at once when the person comes back, and does not take the answer meant for another', async () => {
    await openWith(message('m1'))
    const slow = later<unknown>()
    api.get.mockReturnValueOnce(slow.promise)
    const other = store.openConversation('t1', 'c2')
    expect(ids()).toEqual([])
    api.get.mockResolvedValueOnce(page([message('m1'), message('m2')]))
    const back = store.openConversation('t1', 'c1')
    expect(ids()).toEqual(['m1'])
    slow.give(page([message('x')]))
    await Promise.all([other, back])
    expect(ids()).toEqual(['m1', 'm2'])
  })
})

describe('a message to the customer', () => {
  it('stands there at once, and the server puts the real one in its place', async () => {
    api.get.mockResolvedValueOnce({ data: { data: [row('b', '2026-12-28T02:00:00Z'), row('c1', '2026-12-28T01:00:00Z')], total: 2, next_cursor: '' } })
    await store.fetchConversations('t1')
    await openWith(message('m1'))
    const slow = later<unknown>()
    api.post.mockReturnValueOnce(slow.promise)
    const sent = store.reply('t1', { text: ' Dạ còn hàng ạ ', files: [], thread: 'k1' }, me)
    expect(out()).toEqual([['Dạ còn hàng ạ', 'sending']])
    expect(store.conversations.map(c => [c.id, c.last_message?.text])).toEqual([['c1', 'Dạ còn hàng ạ'], ['b', undefined]])
    const [path, body] = api.post.mock.calls[0]!
    const { client_id } = store.outgoing[0]!
    expect([path, body]).toEqual(['/tenants/t1/conversations/c1/messages', { client_id, text: 'Dạ còn hàng ạ', thread_id: 'k1' }])
    slow.give({ data: { outgoing: [{ id: 'o1', client_id, text: 'Dạ còn hàng ạ', content_type: 'text', attachments: [], status: 'queued', created_at: '' }] } })
    await sent
    expect(store.outgoing.map(o => [o.id, o.status, o.local])).toEqual([['o1', 'queued', undefined]])
    api.get.mockResolvedValueOnce(page([message('m1'), message('m2', { sender_type: 'agent', client_id })]))
    await store.refreshMessages('t1')
    expect([ids(), out()]).toEqual([['m1', 'm2'], []])
  })

  it('is not lost to a reading that was asked for before it was sent', async () => {
    await openWith(message('m1'))
    const slow = later<unknown>()
    api.get.mockReturnValueOnce(slow.promise)
    const refresh = store.refreshMessages('t1')
    api.post.mockImplementationOnce((_: string, { client_id, text }: { client_id: string; text: string }) => Promise.resolve({ data: { outgoing: [{ id: 'o1', client_id, text, content_type: 'text', attachments: [], status: 'queued', created_at: '' }] } }))
    await store.reply('t1', { text: 'Chào anh', files: [], thread: '' }, me)
    slow.give(page([message('m1')]))
    await refresh
    expect(out()).toEqual([['Chào anh', 'queued']])
  })

  it('says why it did not go out, and goes again under the same id', async () => {
    await openWith(message('m1'))
    api.post.mockRejectedValueOnce(refused(409, { error: 'cannot_send', reason: 'channel_off' }))
    const picture = new File(['x'], 'a.jpg', { type: 'image/jpeg' })
    await store.reply('t1', { text: 'Mẫu này ạ', files: [picture], thread: '' }, me)
    expect(store.outgoing.map(o => [o.content_type, o.status, o.error])).toEqual([['text', 'failed', 'channel_off'], ['image', 'failed', 'channel_off']])
    const first = JSON.parse(api.post.mock.calls[0]![1].get('message')).client_id
    api.post.mockImplementationOnce((_: string, form: FormData) => {
      const { client_id } = JSON.parse(form.get('message') as string)
      const told = (id: string, content_type: string): OutgoingMessage => ({ id, client_id, text: '', content_type, attachments: [], status: 'queued', created_at: '' })
      return Promise.resolve({ data: { outgoing: [told('o1', 'text'), told('o2', 'image')] } })
    })
    await store.sendAgain('t1', 'c1', first)
    const form = api.post.mock.calls[1]![1] as FormData
    expect([JSON.parse(form.get('message') as string).client_id, form.getAll('files').length]).toEqual([first, 1])
    // The picture that was chosen here stays on screen.
    expect(store.outgoing.map(o => [o.id, o.status, o.attachments[0]?.url])).toEqual([['o1', 'queued', undefined], ['o2', 'queued', 'blob:picture']])
  })

  it('sends no files twice that the server has already', async () => {
    api.get.mockResolvedValueOnce(page([], { outgoing: [{ id: 'o1', client_id: 'x', text: 'Chào', content_type: 'text', attachments: [], status: 'unknown', created_at: '' }] }))
    await store.openConversation('t1', 'c1')
    api.post.mockResolvedValueOnce({ data: { outgoing: [] } })
    void store.sendAgain('t1', 'c1', 'x')
    expect(out()).toEqual([['Chào', 'sending']])
    expect(api.post.mock.calls[0]![1]).toEqual({ client_id: 'x', text: 'Chào' })
  })

  it('goes away when the person drops it, on the server too once it is there', async () => {
    api.get.mockResolvedValueOnce(page([], { outgoing: [{ id: 'o1', client_id: 'x', text: 'Chào', content_type: 'text', attachments: [], status: 'failed', created_at: '' }] }))
    await store.openConversation('t1', 'c1')
    api.delete.mockResolvedValue({})
    await store.discard('t1', 'c1', store.outgoing[0]!)
    expect(api.delete).toHaveBeenCalledWith('/tenants/t1/conversations/c1/outgoing/o1')
    api.post.mockRejectedValueOnce(refused(500, {}))
    await store.reply('t1', { text: 'Chào', files: [], thread: '' }, me)
    await store.discard('t1', 'c1', store.outgoing[0]!)
    expect([out(), api.delete.mock.calls.length]).toEqual([[], 1])
  })

  it('reads the reason out of an error', () => {
    expect([refused(409, { error: 'cannot_send', reason: 'window_closed' }), refused(429, { error: 'quota' }), refused(502, {}), new AxiosError('down')].map(inboxErrorCode)).toEqual(['window_closed', 'quota', 'rejected', 'offline'])
  })
})

it('shows no threads of the conversation read before', async () => {
  const slow = later<unknown>()
  api.get.mockReturnValueOnce(slow.promise)
  const first = store.fetchThreads('t1', 'c1')
  api.get.mockResolvedValueOnce({ data: { threads: [{ id: 'k2' }] } })
  await store.fetchThreads('t1', 'c2')
  slow.give({ data: { threads: [{ id: 'k1' }] } })
  await Promise.all([first, flushPromises()])
  expect(store.threads.map(thread => thread.id)).toEqual(['k2'])
})

it('forgets a draft that says nothing, and keeps the others', () => {
  store.writeDraft('c1', { text: 'Chào' })
  store.writeDraft('c2', { internal: true })
  store.writeDraft('c1', { text: '' })
  expect(Object.keys(store.drafts)).toEqual(['c2'])
})
