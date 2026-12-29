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
const send = { allowed: true, reason: '', max_text: 2000, max_files: 5, max_file_mb: 5, max_total_mb: 11, accept: ['.jpg'], sender_name: 'BBI' }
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

  it('takes a group that was read off the count of its kind', async () => {
    api.get.mockResolvedValueOnce({ data: { data: [row('g', '5', { unread_count: 2, group_kind: 'crm' }), row('b', '4', { unread_count: 1 })], total: 2, counts: { unread: 2, waiting: 0 }, group_unread: { internal: 1, crm: 1, other: 0 } } })
    await store.fetchConversations('t1')
    api.post.mockResolvedValue({ data: {} })
    await store.markRead('t1', 'g', 'm9')
    await store.markRead('t1', 'b', 'm8')
    expect(store.groupUnread).toEqual({ internal: 1, crm: 0, other: 0 })
    expect(store.counts.unread).toBe(0)
  })

  it('does not put it back with a list that was asked for before', async () => {
    const slow = later<unknown>()
    api.get.mockReturnValueOnce(slow.promise)
    const list = store.fetchConversations('t1')
    api.post.mockResolvedValueOnce({ data: {} })
    await store.markRead('t1', 'c1', 'm9')
    const rows = { data: { data: [row('c1', '5', { unread_count: 3 }), row('b', '4', { unread_count: 1 })], total: 2, next_cursor: '', counts: { unread: 2, waiting: 0 } } }
    slow.give(rows)
    await list
    expect([store.conversations.map(c => c.unread_count), store.counts.unread]).toEqual([[0, 1], 1])
    // What came after it counts.
    api.get.mockResolvedValueOnce(rows)
    await store.refreshConversations('t1')
    expect(store.conversations[0]!.unread_count).toBe(3)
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

  it('shows no reading that is older than what is there', async () => {
    await openWith(message('m1'))
    const slow = later<unknown>()
    api.get.mockReturnValueOnce(slow.promise)
    const first = store.refreshMessages('t1')
    api.get.mockResolvedValueOnce(page([message('m1'), message('m2')]))
    await store.refreshMessages('t1')
    slow.give(page([message('m1')]))
    await first
    expect(ids()).toEqual(['m1', 'm2'])
  })

  it('reads the end once more when something came in while it was opened', async () => {
    api.get.mockResolvedValueOnce(page([message('m1')], { has_after: true }))
    await store.openConversation('t1', 'c1', { around: 'm1' })
    const slow = later<unknown>()
    api.get.mockReturnValueOnce(slow.promise)
    const end = store.openConversation('t1', 'c1')
    api.get.mockResolvedValueOnce(page([message('m8'), message('m9')]))
    await store.refreshMessages('t1')
    api.get.mockResolvedValueOnce(page([message('m8'), message('m9')]))
    slow.give(page([message('m8')]))
    await end
    await flushPromises()
    expect(ids()).toEqual(['m8', 'm9'])
  })

  it('knows the rules of a channel before the server has spoken of this customer', async () => {
    api.get.mockResolvedValueOnce(page([message('m1')], { conversation: { id: 'c1', channel_id: 'ch', customer_name: 'Hạnh', message_count: 1 }, send: { ...send, allowed: false, reason: 'channel_off' } }))
    await store.openConversation('t1', 'c1')
    api.get.mockReturnValueOnce(later<unknown>().promise)
    void store.openConversation('t1', 'c2', { channelId: 'ch' })
    expect(store.send?.reason).toBe('channel_off')
    api.get.mockReturnValueOnce(later<unknown>().promise)
    void store.openConversation('t1', 'c3', { channelId: 'other' })
    expect(store.send).toBeNull()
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

describe('the other accounts of the person in the same group', () => {
  const group = (id: string, over: object = {}) => page([message('m1')], { conversation: { id, customer_name: 'Nhóm', message_count: 1, thread_type: 'group' }, send: { ...send, account: 'mine' }, ...over })
  const other = { conversation_id: 'c2', channel_id: 'bot', sender_name: 'BBI', account: 'company' }

  it('are asked for in a group on a linked Zalo only, and never shown beside another conversation', async () => {
    api.get.mockResolvedValueOnce(group('c1', { conversation: { id: 'c1', customer_name: 'Hạnh', message_count: 1, thread_type: 'user' } }))
    await store.openConversation('t1', 'c1')
    await store.fetchOtherAccounts('t1', 'c1')
    api.get.mockResolvedValueOnce(group('c1', { send }))
    await store.openConversation('t1', 'c1')
    await store.fetchOtherAccounts('t1', 'c1')
    expect(api.get).toHaveBeenCalledTimes(2)

    api.get.mockResolvedValueOnce(group('c1'))
    await store.openConversation('t1', 'c1')
    api.get.mockResolvedValueOnce({ data: { accounts: [other] } })
    await store.fetchOtherAccounts('t1', 'c1')
    expect(api.get).toHaveBeenLastCalledWith('/tenants/t1/conversations/c1/accounts')
    expect(store.otherAccounts).toEqual([other])

    const slow = later<unknown>()
    api.get.mockReturnValueOnce(slow.promise)
    const late = store.fetchOtherAccounts('t1', 'c1', true)
    api.get.mockResolvedValueOnce(group('c3'))
    const opening = store.openConversation('t1', 'c3')
    // Not even while the next one is on its way, or when its own cannot be read.
    expect(store.otherAccounts).toEqual([])
    await opening
    api.get.mockRejectedValueOnce(refused(500, {}))
    await expect(store.fetchOtherAccounts('t1', 'c3')).rejects.toThrow()
    expect(store.otherAccounts).toEqual([])
    slow.give({ data: { accounts: [other] } })
    await late
    expect(store.otherAccounts).toEqual([])
  })

  it('take what was written for the customer along, and nothing that was meant for an agent', () => {
    const picture = new File(['x'], 'a.jpg')
    store.writeDraft('c1', { text: 'Dạ còn hàng', files: [picture], thread: 'k1' })
    store.writeDraft('c2', { text: 'Chào anh ' })
    store.moveDraft('c1', 'c2')
    expect(store.drafts.c2).toMatchObject({ text: 'Chào anh\nDạ còn hàng', files: [picture], thread: '', internal: false })
    expect(store.drafts.c1).toBeUndefined()

    store.moveDraft('c2', 'c2')
    expect(store.drafts.c2).toMatchObject({ text: 'Chào anh\nDạ còn hàng', files: [picture] })

    store.writeDraft('c1', { text: 'Xem nợ khách này', internal: true })
    store.moveDraft('c1', 'c2')
    store.moveDraft('c2', 'c1')
    expect([store.drafts.c1!.text, store.drafts.c2!.text]).toEqual(['Xem nợ khách này', 'Chào anh\nDạ còn hàng'])
  })
})

describe('the own Zalo of the person', () => {
  it('is known from the first page, and kept while more rows come', async () => {
    api.get.mockResolvedValueOnce({ data: { data: [row('a', '5')], total: 2, next_cursor: 'n1', own_zalo: true } })
    await store.fetchConversations('t1')
    api.get.mockResolvedValueOnce({ data: { data: [row('b', '4')], total: 2, next_cursor: '' } })
    await store.fetchMoreConversations('t1')
    expect(store.ownZalo).toBe(true)
    store.reset('t1')
    expect(store.ownZalo).toBe(false)
  })
})

describe('a message to the customer', () => {
  it('stands there at once, and the server puts the real one in its place', async () => {
    api.get.mockResolvedValueOnce({ data: { data: [row('b', '2026-12-28T02:00:00Z'), row('c1', '2026-12-28T01:00:00Z')], total: 2, next_cursor: '' } })
    await store.fetchConversations('t1')
    await openWith(message('m1'))
    const slow = later<unknown>()
    api.post.mockReturnValueOnce(slow.promise)
    const sent = store.reply('t1', 'c1', { text: ' Dạ còn hàng ạ ', files: [], thread: 'k1' }, me)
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
    await store.reply('t1', 'c1', { text: 'Chào anh', files: [], thread: '' }, me)
    slow.give(page([message('m1')]))
    await refresh
    expect(out()).toEqual([['Chào anh', 'queued']])
  })

  it('says why it did not go out, and goes again under the same id', async () => {
    await openWith(message('m1'))
    api.post.mockRejectedValueOnce(refused(409, { error: 'cannot_send', reason: 'channel_off' }))
    const picture = new File(['x'], 'a.jpg', { type: 'image/jpeg' })
    await store.reply('t1', 'c1', { text: 'Mẫu này ạ', files: [picture], thread: '' }, me)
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

  it('goes to the conversation it was written in, whatever is open by then', async () => {
    store.reset('t1')
    await openWith(message('m1'))
    api.get.mockResolvedValueOnce({ data: { conversation: { id: 'c2' }, messages: [message('x1')], outgoing: [], send } })
    await store.openConversation('t1', 'c2')
    api.post.mockRejectedValueOnce(refused(409, { error: 'cannot_send', reason: 'channel_off' }))
    await store.reply('t1', 'c1', { text: 'Dạ còn ạ', files: [], thread: '' }, me)
    expect([api.post.mock.calls[0]![0], out()]).toEqual(['/tenants/t1/conversations/c1/messages', []])
    // What did not go out waits there until the person comes back, also from another page.
    store.reset('t1')
    api.get.mockResolvedValueOnce(page([message('m1')]))
    await store.openConversation('t1', 'c1')
    expect(out()).toEqual([['Dạ còn ạ', 'failed']])
    store.reset('t2')
    api.get.mockResolvedValueOnce(page([message('m1')]))
    await store.openConversation('t2', 'c1')
    expect(out()).toEqual([])
  })

  it('does not claim that it stayed here when nobody answered, and finds out', async () => {
    await openWith(message('m1'))
    const lost = () => { api.post.mockRejectedValueOnce(new AxiosError('down')); api.get.mockRejectedValueOnce(new AxiosError('down')) }
    lost()
    await store.reply('t1', 'c1', { text: 'Tới rồi', files: [], thread: '' }, me)
    lost()
    await store.reply('t1', 'c1', { text: 'Chưa tới', files: [], thread: 'k1' }, me)
    expect(out()).toEqual([['Tới rồi', 'unknown'], ['Chưa tới', 'unknown']])
    const [first, second] = store.outgoing.map(o => o.client_id)
    api.get.mockResolvedValueOnce(page([message('m1'), message('m2', { client_id: first })]))
    await store.refreshMessages('t1')
    expect([ids(), out()]).toEqual([['m1', 'm2'], [['Chưa tới', 'failed']]])
    // It goes again as it was, with the thread it came from.
    api.post.mockResolvedValueOnce({ data: { outgoing: [] } })
    await store.sendAgain('t1', 'c1', second!)
    expect(api.post.mock.calls.at(-1)![1]).toEqual({ client_id: second, text: 'Chưa tới', thread_id: 'k1' })
  })

  it('does not say that it stayed here when it may lie further up', async () => {
    await openWith(message('m1'))
    api.post.mockRejectedValueOnce(new AxiosError('down'))
    api.get.mockRejectedValueOnce(new AxiosError('down'))
    await store.reply('t1', 'c1', { text: 'Tới rồi', files: [], thread: '' }, me)
    api.get.mockResolvedValueOnce(page([message('m80', { sent_at: '2099-01-01T00:00:00Z' })], { has_before: true }))
    await store.refreshMessages('t1')
    expect(out()).toEqual([['Tới rồi', 'unknown']])
    // Sent again under its id, the server says that there is nothing left to do.
    api.post.mockResolvedValueOnce({ data: { outgoing: [] } })
    await store.sendAgain('t1', 'c1', store.outgoing[0]!.client_id)
    expect(out()).toEqual([])
  })

  it('sends no file again that the person dropped', async () => {
    await openWith(message('m1'))
    api.post.mockRejectedValueOnce(refused(409, { error: 'cannot_send', reason: 'channel_off' }))
    await store.reply('t1', 'c1', { text: 'Bảng giá', files: [new File(['x'], 'nhầm.jpg'), new File(['y'], 'đúng.pdf')], thread: '' }, me)
    await store.discard('t1', 'c1', store.outgoing[1]!)
    api.post.mockResolvedValueOnce({ data: { outgoing: [] } })
    await store.sendAgain('t1', 'c1', store.outgoing[0]!.client_id)
    const form = api.post.mock.calls[1]![1] as FormData
    expect(form.getAll('files').map(file => (file as File).name)).toEqual(['đúng.pdf'])
  })

  it('keeps to what it knows while it is sent, whatever an older reading says', async () => {
    const failed = { id: 'o1', client_id: 'x', text: 'Chào', content_type: 'text', attachments: [], status: 'failed', created_at: '' }
    api.get.mockResolvedValueOnce(page([message('m1')], { outgoing: [failed] }))
    await store.openConversation('t1', 'c1')
    const reading = later<unknown>(), posting = later<unknown>()
    api.get.mockReturnValueOnce(reading.promise)
    const refresh = store.refreshMessages('t1')
    api.post.mockReturnValueOnce(posting.promise)
    const sent = store.sendAgain('t1', 'c1', 'x')
    reading.give(page([message('m1')], { outgoing: [failed] }))
    await refresh
    expect(out()).toEqual([['Chào', 'sending']])
    posting.give({ data: { outgoing: [{ ...failed, status: 'queued' }] } })
    await sent
    expect(out()).toEqual([['Chào', 'queued']])
  })

  it('goes away when the person drops it, on the server too once it is there', async () => {
    api.get.mockResolvedValueOnce(page([], { outgoing: [{ id: 'o1', client_id: 'x', text: 'Chào', content_type: 'text', attachments: [], status: 'failed', created_at: '' }] }))
    await store.openConversation('t1', 'c1')
    api.delete.mockResolvedValue({})
    await store.discard('t1', 'c1', store.outgoing[0]!)
    expect(api.delete).toHaveBeenCalledWith('/tenants/t1/conversations/c1/outgoing/o1')
    api.post.mockRejectedValueOnce(refused(500, {}))
    await store.reply('t1', 'c1', { text: 'Chào', files: [], thread: '' }, me)
    await store.discard('t1', 'c1', store.outgoing[0]!)
    expect([out(), api.delete.mock.calls.length]).toEqual([[], 1])
  })

  it('reads the reason out of an error', () => {
    expect([refused(409, { error: 'cannot_send', reason: 'window_closed' }), refused(429, { error: 'quota' }), refused(502, {}), refused(500, {}), refused(413, '<html>' as never), new AxiosError('down')].map(inboxErrorCode)).toEqual(['window_closed', 'quota', 'offline', 'rejected', 'file_too_large', 'offline'])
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

it('finds the row of a conversation that a link led to', async () => {
  api.get.mockResolvedValueOnce({ data: { data: [row('c9', '1', { unread_count: 2 })], total: 1 } })
  await store.fetchLinked('t1', 'c9')
  expect(api.get).toHaveBeenLastCalledWith('/tenants/t1/conversations', { params: { conversation_id: 'c9', per_page: 1 } })
  store.changeRow('c9', { unread_count: 0 })
  expect([store.linked?.id, store.linked?.unread_count, store.conversations]).toEqual(['c9', 0, []])
})

it('puts an answer behind what is written to the customer, and nothing that was meant for an agent before it', () => {
  const picture = new File(['x'], 'a.jpg'), sheet = new File(['x'], 'nợ.xlsx')
  store.writeDraft('c1', { text: 'Chào chị ', files: [picture] })
  store.takeWords('c1', 'Đơn đang giao ạ', 'k1')
  expect(store.drafts.c1).toMatchObject({ text: 'Chào chị\nĐơn đang giao ạ', files: [picture], thread: 'k1', internal: false })
  store.writeDraft('c2', { text: 'xem nợ', files: [sheet], internal: true, mentions: [{ id: 'g1', name: 'Kế toán', personal: true }], anchor: 'm1' })
  store.takeWords('c2', 'Dạ hết nợ ạ', 'k1')
  expect(store.drafts.c2).toEqual({ text: 'Dạ hết nợ ạ', files: [], internal: false, mentions: [], anchor: '', thread: 'k1' })
})

it('forgets a draft that says nothing, and keeps the others', () => {
  store.writeDraft('c1', { text: 'Chào' })
  store.writeDraft('c2', { internal: true })
  store.writeDraft('c1', { text: '' })
  expect(Object.keys(store.drafts)).toEqual(['c2'])
})
