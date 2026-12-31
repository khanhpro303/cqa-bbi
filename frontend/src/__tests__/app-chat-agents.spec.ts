// @vitest-environment happy-dom
import { AxiosError, CanceledError } from 'axios'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, nextTick } from 'vue'
import ChatLauncher from '../components/app-chat/ChatLauncher.vue'
import ChatPanel from '../components/app-chat/ChatPanel.vue'
import { agentsLike, tagAt, taggedIn, tagPieces } from '../components/app-chat/tagging'
import type { ChatAgent, ChatMessage, ChatNews, ChatReport } from '../components/app-chat/types'
import { useChatNews } from '../composables/useChatNews'
import i18n from '../i18n'
import { useAppChatStore } from '../stores/appChat'
import { useArtifactPanelStore } from '../stores/artifactPanel'
import { useAuthStore } from '../stores/auth'

type Emit = (name: string, data: unknown) => void
const mocks = vi.hoisted(() => ({ api: { get: vi.fn(), post: vi.fn(), patch: vi.fn(), delete: vi.fn() }, stream: vi.fn() }))
vi.mock('../api', () => ({ default: mocks.api }))
vi.mock('../utils/eventStream', () => ({ readEventStream: mocks.stream }))
enableAutoUnmount(afterEach)

const at = '2026-12-27T01:00:00Z', later = '2026-12-27T02:00:00.5Z'
const mine: ChatAgent = { id: 'g1', name: 'Kế toán nội bộ', personal: true, description: 'Lo công nợ' }
const company: ChatAgent = { id: 'g2', name: 'Tra cứu', personal: false, description: '' }
const news: ChatNews = { id: 'k1', title: 'Công nợ', news_at: later, kind: 'done', agent: 'Kế toán nội bộ', work: 'Tổng hợp công nợ' }
const message = (id: string, role: ChatMessage['role'], over: Partial<ChatMessage> = {}): ChatMessage => ({ id, chat_id: 'k1', role, status: 'done', text: id, created_at: at, ...over })
const report = (over: Partial<ChatReport> = {}): ChatReport => ({ kind: 'done', agent: mine.name, title: 'Tổng hợp công nợ', personal: true, task_id: 't9', root_id: 't9', ...over })
const file = (name: string, size = 10) => { const f = new File(['x'], name, { lastModified: 1 }); Object.defineProperty(f, 'size', { value: size }); return f }
const find = (id: string) => `[data-testid=${id}]`

let messages: ChatMessage[], unseen: { chats: ChatNews[]; waiting: number }, streams: { emit: Emit }[], agents: ChatAgent[]
beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
  i18n.global.locale.value = 'vi'
  messages = [message('q1', 'user', { files: [{ id: 'f1', name: 'nợ.csv', size: 20 }] }), message('r1', 'assistant')]
  unseen = { chats: [], waiting: 0 }
  streams = []
  agents = [mine, company]
  mocks.stream.mockReset().mockImplementation((_path: string, _signal: AbortSignal, emit: Emit) => { streams.push({ emit }); return new Promise(() => {}) })
  mocks.api.get.mockReset().mockImplementation((path: string) => Promise.resolve({ data:
    path.endsWith('/news') ? unseen : path.endsWith('/agents') ? { agents }
      : path.endsWith('/chats/k1') ? { chat: { id: 'k1', title: 'Công nợ', created_at: at, updated_at: at }, messages, actions: [] }
        : { ready: true, problem: '', max_text: 4000, tools: [{ name: 'my_assistant_work', writes: true }] } }))
  let n = 0
  mocks.api.post.mockReset().mockImplementation((path: string, body: { text: string } | FormData) => {
    if (!path.endsWith('/messages')) return Promise.resolve({ data: {} })
    const { text } = body instanceof FormData ? JSON.parse(body.get('message') as string) as { text: string } : body
    n++
    return Promise.resolve({ data: { chat: { id: 'k1', title: 'Công nợ', created_at: at, updated_at: at }, question: message(`q${n}0`, 'user', { text }), answer: message(`r${n}0`, 'assistant', { status: 'running', text: '' }) } })
  })
})
const sent = () => mocks.api.post.mock.calls.filter(([path]) => (path as string).endsWith('/messages'))
const asked = (call = sent().at(-1)!) => (call[1] instanceof FormData ? { ...JSON.parse(call[1].get('message') as string), files: call[1].getAll('files').map(f => (f as File).name) } : call[1])
const seen = () => mocks.api.post.mock.calls.filter(([path]) => (path as string).endsWith('/seen'))

describe('files that go along', () => {
  it('sends them as a form, and nothing new about a question without any', async () => {
    const chat = useAppChatStore()
    chat.enter('t1', 'u1', true)
    await chat.send('Đọc giúp', '', '', '', { files: [file('a.pdf')] })
    expect(asked()).toEqual({ chat_id: '', replace: '', text: 'Đọc giúp', page: '', files: ['a.pdf'] })
    streams.at(-1)!.emit('end', message('r10', 'assistant'))
    await chat.send('Cảm ơn')
    expect(asked()).toEqual({ chat_id: 'k1', replace: '', text: 'Cảm ơn', page: '' })
  })

  it('keeps them with what waits, and gives all of it back when too many come together or the answer fails', async () => {
    const chat = useAppChatStore()
    chat.enter('t1', 'u1', true)
    await chat.send('một')
    await chat.send('hai', '', '', '', { files: [file('1.txt'), file('2.txt'), file('3.txt')] })
    expect(await chat.send('ba', '', '', '', { files: [file('4.txt'), file('5.txt'), file('6.txt')] })).toBe(false)
    expect([chat.problem, chat.queued?.text, chat.writing.files.length]).toEqual(['too_many_files', 'hai', 3])
    streams.at(-1)!.emit('end', message('r10', 'assistant', { status: 'failed' }))
    expect([chat.draft, chat.writing.files.map(f => f.name).join()]).toEqual(['hai\nba', '1.txt,2.txt,3.txt,4.txt,5.txt,6.txt'])
  })

  it('names the file the server refuses, and gives the text back with its files', async () => {
    const chat = useAppChatStore()
    chat.enter('t1', 'u1', true)
    mocks.api.post.mockRejectedValueOnce(new AxiosError('no', undefined, undefined, undefined, { status: 400, data: { error: 'agent_task_file_refused', reason: 'locked', file: 'a.pdf' } } as never))
    expect(await chat.send('Đọc', '', '', '', { files: [file('a.pdf')] })).toBe(false)
    expect([chat.problem, chat.problemFile, chat.draft, chat.writing.files.length, chat.messages.length]).toEqual(['at_file_err_locked', 'a.pdf', 'Đọc', 1, 0])
  })

  it('stops an upload at once, and an answer whose number is not known yet as soon as it is', async () => {
    const chat = useAppChatStore()
    chat.enter('t1', 'u1', true)
    mocks.api.post.mockImplementationOnce((_path, _form, { signal }: { signal: AbortSignal }) => new Promise((_, reject) => signal.addEventListener('abort', () => reject(new CanceledError()))))
    const sending = chat.send('Đọc', '', '', '', { files: [file('a.pdf')] })
    await flushPromises()
    await chat.stop()
    expect(await sending).toBe(false)
    expect([chat.problem, chat.draft, chat.busy]).toEqual(['', 'Đọc', false])

    chat.draft = ''
    const text = chat.send('Hỏi')
    void chat.stop()
    await text
    await flushPromises()
    expect(mocks.api.post.mock.calls.at(-1)![0]).toMatch(/\/messages\/r\d+\/stop$/)
  })

  it('takes chosen, dropped and pasted files, refuses what nobody can read, and lets one go', async () => {
    const { chat, wrapper } = await panel()
    const input = wrapper.get(find('chat-attach-input'))
    Object.defineProperty(input.element, 'files', { value: [file('a.pdf'), file('phim.mp4'), file('b.txt')], configurable: true })
    await input.trigger('change')
    expect(wrapper.findAll(find('chat-file')).filter(f => f.text().includes('a.pdf'))).toHaveLength(1)
    expect(wrapper.text()).toContain('phim.mp4: trợ lý chưa đọc được loại file này')
    await wrapper.get(find('chat-input')).trigger('paste', { clipboardData: { files: [file('ảnh.png')], getData: () => '' } })
    await wrapper.get(find('chat-input')).trigger('paste', { clipboardData: { files: [file('ô excel.png')], getData: () => 'Huy\t1500' } })
    await wrapper.get(find('chat-panel')).trigger('drop', { dataTransfer: { types: ['Files'], files: [file('c.xlsx')] } })
    expect(chat.writing.files.map(f => f.name)).toEqual(['a.pdf', 'ảnh.png', 'c.xlsx'])
    await wrapper.findAll(find('chat-file-remove'))[1]!.trigger('click')
    expect(chat.writing.files.map(f => f.name)).toEqual(['a.pdf', 'c.xlsx'])
    // Files alone are a question.
    await wrapper.get('form.chat-box').trigger('submit')
    await flushPromises()
    expect(asked()).toMatchObject({ text: '', files: ['a.pdf', 'c.xlsx'] })
    expect(chat.writing.files).toEqual([])
  })

  it('asks an edited question again with the files that were left on it', async () => {
    const { wrapper } = await panel()
    await wrapper.get(find('chat-edit')).trigger('click')
    await wrapper.get(find('chat-file-remove')).trigger('click')
    await wrapper.get('form.chat-box').trigger('submit')
    await flushPromises()
    expect(asked()).toMatchObject({ replace: 'q1', text: 'q1', keep_files: [] })
  })

  it('opens a file of a question beside the page', async () => {
    const { wrapper } = await panel()
    await wrapper.get('button.chat-files__name').trigger('click')
    expect(useArtifactPanelStore().active).toMatchObject({ id: 'f1', href: '/app-chat/files/f1', tenantId: 't1' })
  })
})

async function panel() {
  const chat = useAppChatStore()
  chat.enter('t1', 'u1', true)
  chat.open()
  chat.visible = true
  await chat.openChat('k1')
  await flushPromises()
  const stub = { template: '<div><slot /></div>' }
  const wrapper = mount(ChatPanel, {
    attachTo: document.body,
    props: { mascot: 'fox', person: 'Anh', page: { title: '', section: '', text: '' }, fresh: false, focusFirst: false, full: false },
    global: { plugins: [i18n], stubs: {
      VMenu: { template: '<div><slot name="activator" :props="{}" /><slot /></div>' }, VDialog: { template: '<i />' }, VBtn: { template: '<button type="button"><slot /></button>' },
      VListItem: true, VIcon: true, VList: stub, VDivider: true, VSpacer: true, VProgressCircular: true, IdentityAvatar: true, MascotStage: { template: '<i />', methods: { play() {} } },
    } },
  })
  return { chat, wrapper }
}

describe('tagging an agent', () => {
  it('knows the name being typed from an address, and finds it without its accents', () => {
    expect(tagAt('nhờ @ke to', 10, [])).toEqual({ from: 4, query: 'ke to' })
    expect([tagAt('a@b', 3, []), tagAt('@', 0, []), tagAt('@a\nb', 4, [])]).toEqual([null, null, null])
    expect(tagAt('@Tra cứu tồn', 12, [company])).toBeNull()
    const names = (query: string) => agentsLike([mine, company], query).map(a => a.name)
    expect([names(''), names('ke t'), names('noi'), names('oan'), names(' ')]).toEqual([[mine.name, company.name], [mine.name], [mine.name], [], []])
    expect(tagPieces('Nhờ @Tra cứu 2 và @Tra cứu', [company, { ...company, id: 'g3', name: 'Tra cứu 2' }]).filter(p => p.tag).map(p => p.text)).toEqual(['@Tra cứu 2', '@Tra cứu'])
  })

  it('picks with Enter, which then sends; the question names whom it tags while the name is there', async () => {
    const { chat, wrapper } = await panel()
    const field = wrapper.get<HTMLTextAreaElement>(find('chat-input'))
    const type = async (text: string) => { field.element.value = text; field.element.setSelectionRange(text.length, text.length); await field.trigger('input'); await flushPromises() }
    await type('nhờ @ke')
    expect(wrapper.findAll(find('chat-tag-option')).map(o => o.text())).toEqual(['Kế toán nội bộLo công nợ'])
    await field.trigger('keydown', { key: 'Enter' })
    await nextTick()
    expect(field.element.value).toBe('nhờ @Kế toán nội bộ ')
    expect(wrapper.find(find('chat-tagger')).exists()).toBe(false)
    expect(sent()).toHaveLength(0)
    await type('nhờ @Kế toán nội bộ tổng hợp công nợ')
    expect(wrapper.find(find('chat-tagger')).exists()).toBe(false)
    await field.trigger('keydown', { key: 'Enter' })
    await flushPromises()
    expect(asked()).toMatchObject({ text: 'nhờ @Kế toán nội bộ tổng hợp công nợ', mentions: ['g1'] })
    expect(chat.writing.mentions).toEqual([])
    streams.at(-1)!.emit('end', message(chat.turn!.messageId, 'assistant'))
    await chat.send('không gọi ai', '', '', '', { mentions: [mine] })
    expect(asked()).not.toHaveProperty('mentions')
  })

  it('keeps the name picked while the keyboard still builds the word', async () => {
    const { chat, wrapper } = await panel()
    const field = wrapper.get<HTMLTextAreaElement>(find('chat-input'))
    await field.trigger('compositionstart')
    field.element.value = '@kế'
    field.element.setSelectionRange(3, 3)
    await field.trigger('input')
    await flushPromises()
    await wrapper.get(find('chat-tag-option')).trigger('click')
    await field.trigger('compositionend')
    expect([field.element.value, chat.writing.text, chat.writing.mentions.map(m => m.id)]).toEqual(['@Kế toán nội bộ ', '@Kế toán nội bộ ', ['g1']])
  })

  it('means the one chosen last of two with one name, and nobody whose name only begins another', async () => {
    const twin = { ...company, name: mine.name }, longer = { ...company, id: 'g3', name: 'Kế toán nội bộ 2' }
    expect(taggedIn('@Kế toán nội bộ 2 làm nhé', [mine, longer]).map(m => m.id)).toEqual(['g3'])
    const { chat, wrapper } = await panel()
    agents = [mine, twin]
    for (const at of [0, 1]) {
      chat.write({ text: '' })
      await wrapper.get(find('chat-tag')).trigger('click')
      await flushPromises()
      await wrapper.findAll(find('chat-tag-option'))[at]!.trigger('click')
    }
    expect(chat.writing.mentions.map(m => m.id)).toEqual(['g2'])
  })

  it('says why nothing can be sent when what waited comes back with too many files', async () => {
    const { chat, wrapper } = await panel()
    chat.write({ text: 'ba', files: [1, 2, 3, 4, 5, 6].map(n => file(`${n}.txt`)) })
    await nextTick()
    expect(wrapper.get('.chat-foot__problem').text()).toContain('5')
    expect(wrapper.get(find('chat-send')).attributes('disabled')).toBeDefined()
  })

  it('closes the list, not the chat, on Escape, and says that a company agent takes no files', async () => {
    const { chat, wrapper } = await panel()
    await wrapper.get(find('chat-tag')).trigger('click')
    await flushPromises()
    expect(wrapper.findAll(find('chat-tag-option'))).toHaveLength(2)
    await wrapper.get(find('chat-input')).trigger('keydown', { key: 'Escape' })
    expect(wrapper.find(find('chat-tagger')).exists()).toBe(false)
    expect(wrapper.emitted('close')).toBeUndefined()
    chat.write({ text: '@Tra cứu xem file', mentions: [company], files: [file('a.pdf')] })
    await nextTick()
    expect(wrapper.get(find('chat-tag-files')).text()).toContain('Tra cứu là agent của công ty')
  })
})

describe('reports of agents', () => {
  it('tells of a scheduled message that did not go out, with the way to its conversation', async () => {
    const wrong = { kind: 'unsent' as const, agent: '', title: 'Tin hẹn gửi Huy lúc 09:00 01/01/2027', personal: false, task_id: '', root_id: '' }
    messages.push(message('p1', 'report', { text: 'Tin chưa gửi cho khách.', report: report({ ...wrong, conversation_id: 'c1' }) }), message('p2', 'report', { text: 'Đã xóa.', report: report(wrong) }))
    const { wrapper } = await panel()
    const [card, gone] = wrapper.findAll(find('chat-report'))
    expect(card!.text()).toContain('Tin hẹn giờ')
    expect(card!.text()).toContain('Chưa gửi được')
    expect(card!.get(find('chat-report-open')).text()).toBe('Mở hội thoại')
    await card!.get(find('chat-report-open')).trigger('click')
    expect(wrapper.emitted('go')).toEqual([['/t1/messages?conv=c1']])
    expect(gone!.find(find('chat-report-open')).exists()).toBe(false)
  })

  it('shows a report with its files and the way to the work, apart from the answers', async () => {
    messages.push(message('p1', 'report', { text: '**Huy** nợ 1500', report: report({ files: [{ id: 'x1', name: 'cong-no.xlsx', size: 9 }] }) }))
    const { wrapper } = await panel()
    const card = wrapper.get(find('chat-report'))
    expect(card.text()).toContain('Đã xong')
    expect(card.get('strong').text()).toBe('Kế toán nội bộ')
    expect(card.html()).toContain('<strong>Huy</strong>')
    await card.get('button.chat-files__name').trigger('click')
    expect(useArtifactPanelStore().active).toMatchObject({ id: 'x1', href: '/agent-tasks/t9/files/x1' })
    await card.get(find('chat-report-open')).trigger('click')
    expect(wrapper.emitted('go')).toEqual([['/t1/my-assistants?task=t9']])
    // The last answer can still be asked for again, and the report stays.
    await wrapper.get(find('chat-again')).trigger('click')
    expect(useAppChatStore().messages.map(m => m.role)).toEqual(['report', 'user', 'assistant'])
  })

  it('asks for the answer only while the agent waits for it, and tells nothing of work the person may not see', async () => {
    messages.push(message('p1', 'report', { text: 'Tháng nào?', report: report({ kind: 'question', open: true, personal: false, options: ['11', '12'] }) }),
      message('p2', 'report', { text: 'Cũ?', report: report({ kind: 'question' }) }), message('p3', 'report', { text: '', report: report({ hidden: true, agent: '', title: '' }) }))
    const { wrapper } = await panel()
    const [open, answered, hidden] = wrapper.findAll(find('chat-report'))
    expect(open!.text()).toContain('Đang hỏi bạn')
    expect(open!.findAll('li').map(li => li.text())).toEqual(['11', '12'])
    await open!.get(find('chat-report-open')).trigger('click')
    expect(wrapper.emitted('go')).toEqual([['/t1/ai-agents?tab=tasks&task=t9']])
    expect(answered!.text()).toContain('Không còn chờ')
    expect(hidden!.text()).toContain('không còn quyền xem')
    expect(hidden!.find(find('chat-report-open')).exists()).toBe(false)
  })
})

describe('answering an agent in the chat', () => {
  const asks = report({ kind: 'approval', open: true, task_id: 't10' })
  const held = { id: 't10', root_id: 't9', status: 'waiting_human', can_decide: true, can_answer: true, spent_usd: 0, budget_usd: 2, agent: { kind: 'agent', id: 'g1', name: mine.name },
    question: { kind: 'approval', text: 'Trả lời khách', at, action: { id: 'ap1', tool: 'propose_reply', summary: 'Trả lời chị Lan',
      items: [{ key: '1', conversation_id: 'c1', name: 'Chị Lan', channel: 'Shopee', channel_type: 'shopee', text: 'Dạ còn hàng ạ', max_text: 500, last_id: 'm1' }] } } }
  function tree(tasks: unknown[]) {
    const others = mocks.api.get.getMockImplementation()!
    mocks.api.get.mockImplementation((path: string, ...rest: unknown[]) => (path.endsWith('/agent-tasks/t9') ? (tasks.length ? Promise.resolve({ data: { root_id: 't9', tasks, events: [], files: [] } }) : Promise.reject(new Error('gone'))) : others(path, ...rest)))
  }

  it('sends the approved message from the card, then stops asking', async () => {
    useAuthStore().tenantPerms = { role: 'owner', permissions: {} }
    tree([{ id: 't9', status: 'waiting_children' }, held])
    messages.push(message('p1', 'report', { text: 'Trả lời khách', report: asks }))
    const { wrapper } = await panel()
    await flushPromises()
    const card = wrapper.get(find('chat-report'))
    expect(card.text()).toContain('Chị Lan')
    expect(card.get(find('chat-report-open')).text()).toBe('Mở việc')
    await card.get(find('task-approve')).trigger('click')
    await flushPromises()
    expect(mocks.api.post).toHaveBeenCalledWith('/tenants/t1/agent-tasks/t10/answer', { decision: 'approve', text: '', items: [{ key: '1', text: 'Dạ còn hàng ạ', last_id: 'm1' }], approval_id: 'ap1' })
    expect(card.text()).toContain('Đã ghi nhận phê duyệt')
    expect(card.find(find('task-approve')).exists()).toBe(false)
  })

  it('leads to the work when it cannot be read here, or the person may not answer', async () => {
    tree([held])
    messages.push(message('p1', 'report', { text: 'Trả lời khách', report: asks }))
    const { wrapper } = await panel()
    expect(mocks.api.get.mock.calls.some(([path]) => (path as string).includes('/agent-tasks/t9'))).toBe(false)
    expect(wrapper.get(find('chat-report-open')).text()).toBe('Xem và duyệt')
    wrapper.unmount()
    useAuthStore().tenantPerms = { role: 'owner', permissions: {} }
    tree([])
    const again = (await panel()).wrapper
    await flushPromises()
    expect(mocks.api.get.mock.calls.some(([path]) => (path as string).includes('/agent-tasks/t9'))).toBe(true)
    expect(again.get(find('chat-report')).text()).toContain('Trả lời khách')
    expect(again.get(find('chat-report-open')).text()).toBe('Xem và duyệt')
  })
})

describe('news', () => {
  it('waits below for a person who reads further up, who is told of it there', async () => {
    const { chat, wrapper } = await panel()
    chat.atEnd = false
    unseen = { chats: [news], waiting: 0 }
    messages.push(message('p1', 'report', { created_at: later, report: report() }))
    await chat.checkNews()
    await chat.lookAtNews()
    await nextTick()
    expect([chat.messages.at(-1)!.id, seen().length, chat.alert]).toEqual(['p1', 0, true])
    expect(wrapper.get(find('chat-to-end')).attributes('aria-label')).toBe('Có báo cáo mới, xuống xem')
    chat.atEnd = true
    await chat.lookAtNews()
    expect([seen().length, chat.alert]).toEqual([1, false])
  })

  it('takes a person who comes for a report to it, wherever they were reading', async () => {
    const { chat } = await panel()
    chat.view = 'history'
    unseen = { chats: [news], waiting: 0 }
    await chat.checkNews()
    chat.atEnd = false
    messages.push(message('p1', 'report', { created_at: later, report: report() }))
    await chat.openChat('k1')
    await chat.lookAtNews()
    expect([chat.atEnd, chat.called, seen().length]).toEqual([true, 1, 1])
    chat.atEnd = false
    await chat.openChat('k1') // no news: the place they read at stays
    expect([chat.atEnd, chat.called]).toEqual([false, 1])
  })

  it('stops asking on a card once the question was answered elsewhere', async () => {
    messages.push(message('p1', 'report', { text: 'Tháng nào?', report: report({ kind: 'question', open: true }) }))
    const { chat, wrapper } = await panel()
    expect(wrapper.get(find('chat-report')).text()).toContain('Đang hỏi bạn')
    messages = [...messages.slice(0, -1), message('p1', 'report', { text: 'Tháng nào?', report: report({ kind: 'question' }) })]
    await chat.checkNews()
    await nextTick()
    expect(wrapper.get(find('chat-report')).text()).toContain('Không còn chờ')
    const reads = mocks.api.get.mock.calls.length
    await chat.checkNews()
    expect(mocks.api.get.mock.calls.length - reads).toBe(1)
  })

  it('brings a report into the chat on screen and notes it as seen; elsewhere it stays news', async () => {
    const { chat, wrapper } = await panel()
    unseen = { chats: [news], waiting: 0 }
    chat.view = 'history'
    await chat.checkNews()
    expect([seen().length, chat.alert]).toEqual([0, true])
    chat.view = 'chat'
    messages.push(message('p1', 'report', { created_at: later, report: report() }))
    await chat.lookAtNews()
    await chat.lookAtNews()
    expect(chat.messages.at(-1)!.id).toBe('p1')
    expect(seen()).toEqual([['/tenants/t1/app-chat/chats/k1/seen', { until: later }]])
    expect(chat.alert).toBe(false)

    unseen = { chats: [{ ...news, id: 'k2' }], waiting: 0 }
    await chat.checkNews()
    await nextTick()
    expect(seen()).toHaveLength(1)
    expect(wrapper.get(find('chat-news')).text()).toContain('Kế toán nội bộ đã làm xong: Tổng hợp công nợ')
    await wrapper.get(find('chat-news-close')).trigger('click')
    expect(wrapper.find(find('chat-news')).exists()).toBe(false)
    expect(wrapper.find(find('chat-history-dot')).exists()).toBe(true)
  })

  it('does not read again and again for a report that does not come', async () => {
    const { chat } = await panel()
    const reads = () => mocks.api.get.mock.calls.filter(([path]) => (path as string).endsWith('/chats/k1')).length
    const before = reads()
    unseen = { chats: [news], waiting: 0 }
    await chat.checkNews()
    for (let i = 0; i < 3; i++) await chat.lookAtNews()
    expect([reads() - before, seen().length]).toEqual([1, 0])
  })

  it('is told beside the mascot, with the way there', async () => {
    const wrapper = mount(ChatLauncher, {
      props: { mascot: 'fox', person: 'Anh', plain: true, unread: true, working: false, covered: false, firstGreeting: () => false, news: { ...news, kind: 'question' }, others: 2 },
      global: { plugins: [i18n], stubs: { VIcon: true, IdentityAvatar: true, MascotStage: true } },
    })
    expect(wrapper.get(find('chat-news')).text()).toContain('Kế toán nội bộ đang hỏi bạn về: Tổng hợp công nợ')
    expect(wrapper.get(find('chat-news')).text()).toContain('và 2 cuộc trò chuyện khác')
    await wrapper.get(find('chat-news-open')).trigger('click')
    await wrapper.get(find('chat-news-close')).trigger('click')
    expect([wrapper.emitted('news'), wrapper.emitted('hush')?.length]).toEqual([[['k1']], 1])
  })

  it('stays under the pointer: only the button calls the mascot out', async () => {
    vi.useFakeTimers()
    try {
      const wrapper = mount(ChatLauncher, {
        props: { mascot: 'fox', person: 'Anh', plain: false, unread: true, working: false, covered: false, firstGreeting: () => false, news, others: 0 },
        global: { plugins: [i18n], stubs: { VIcon: true, IdentityAvatar: true, MascotStage: true, Transition: false } },
      })
      expect(wrapper.get(find('chat-launcher')).element.contains(wrapper.get(find('chat-news')).element)).toBe(false)
      for (let on: Element | null = wrapper.get(find('chat-news')).element; on && on !== document.body; on = on.parentElement) on.dispatchEvent(new PointerEvent('pointerenter', { pointerType: 'mouse' }))
      await vi.advanceTimersByTimeAsync(1000)
      expect(wrapper.find(find('chat-news')).exists()).toBe(true)
      await wrapper.get(find('chat-launcher')).trigger('pointerenter', { pointerType: 'mouse' })
      await vi.advanceTimersByTimeAsync(1000)
      expect(wrapper.find('.chat-launcher__scene').exists()).toBe(true)
    } finally { vi.useRealTimers() }
  })

  it('is asked for on coming, and again only while an agent works', async () => {
    vi.useFakeTimers()
    try {
      const chat = useAppChatStore()
      const asks = () => mocks.api.get.mock.calls.filter(([path]) => (path as string).endsWith('/news')).length
      mount(defineComponent({ setup() { useChatNews(chat); return () => null } }))
      await vi.advanceTimersByTimeAsync(60_000)
      expect(asks()).toBe(0)
      chat.enter('t1', 'u1', false)
      await vi.advanceTimersByTimeAsync(60_000)
      expect(asks()).toBe(1)
      unseen = { chats: [], waiting: 1 }
      document.dispatchEvent(new Event('visibilitychange'))
      await vi.advanceTimersByTimeAsync(31_000)
      expect(asks()).toBe(4)
      unseen = { chats: [news], waiting: 0 }
      await vi.advanceTimersByTimeAsync(120_000)
      expect(asks()).toBe(5)
      expect(chat.alert).toBe(true)
    } finally { vi.useRealTimers() }
  })
})
