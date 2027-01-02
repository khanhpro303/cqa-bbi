// @vitest-environment happy-dom
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ReplyBox from '../components/messages/ReplyBox.vue'
import SendState from '../components/messages/SendState.vue'
import { lastWords, messageWords, plainAnswer } from '../components/messages/sendWords'
import i18n from '../i18n'
import { CHAT_HERE, useThreadChatStore } from '../stores/appChat'
import { useConversationStore, type OtherAccount, type OutgoingMessage, type SendRules } from '../stores/conversations'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), delete: vi.fn() }))
vi.mock('../api', () => ({ default: api }))
enableAutoUnmount(afterEach)

const agent = { id: 'g1', name: 'Kế toán nội bộ', personal: true, description: '' }
const allowed: SendRules = { allowed: true, reason: '', max_text: 30, max_files: 2, max_file_mb: 1, max_total_mb: 1, accept: ['.jpg', '.pdf'], sender_name: 'BBI Chăm sóc' }
const find = (id: string) => `[data-testid=${id}]`
const file = (name: string, size = 10) => { const f = new File(['x'], name, { lastModified: 1 }); Object.defineProperty(f, 'size', { value: size }); return f }

beforeEach(() => {
  setActivePinia(createPinia())
  i18n.global.locale.value = 'vi'
  for (const call of Object.values(api)) call.mockReset()
})
/** The box of a conversation, by the rules the server gave for it. */
async function box(rules: Partial<SendRules> = {}, tools = ['my_assistant_work'], stubs: Record<string, object> = {}) {
  const store = useConversationStore()
  const chat = useThreadChatStore()
  chat.enter('t1', 'u1', false)
  chat.abilities = { ready: true, problem: '', max_text: 4000, tools: tools.map(name => ({ name, writes: true })) }
  chat.agents = [agent]
  api.get.mockResolvedValueOnce({ data: { conversation: rules.account ? { id: 'c1', customer_name: 'Nhóm', message_count: 1, thread_type: 'group' } : null, messages: [], outgoing: [], send: { ...allowed, ...rules }, has_before: false, has_after: false } })
  await store.openConversation('t1', 'c1')
  const wrapper = mount(ReplyBox, {
    props: { conversationId: 'c1', customer: 'Chị Hạnh', app: 'Zalo' }, attachTo: document.body,
    global: { plugins: [i18n], provide: { [CHAT_HERE as symbol]: chat }, stubs: { VIcon: true, VSpacer: true, ...stubs } },
  })
  const field = () => wrapper.get<HTMLTextAreaElement>(find('reply-input'))
  return { wrapper, store, chat, field, type: (text: string) => field().setValue(text), enter: (more = {}) => field().trigger('keydown', { key: 'Enter', ...more }) }
}

describe('where the customer is answered', () => {
  it('says who the customer sees, and sends with Enter but not in the middle of a word', async () => {
    const { wrapper, type, enter, store } = await box()
    expect(wrapper.text()).toContain('BBI Chăm sóc')
    await type('Dạ còn ạ')
    await enter({ isComposing: true })
    await enter({ shiftKey: true })
    expect(wrapper.emitted('send')).toBeUndefined()
    await enter()
    expect(wrapper.emitted('send')).toMatchObject([[{ text: 'Dạ còn ạ', files: [], internal: false }]])
    expect(store.drafts).toEqual({})
  })

  it('writes from a press anywhere in the box, but not from one on a button', async () => {
    const { wrapper, field } = await box()
    await wrapper.get('.reply-box').trigger('click')
    expect(document.activeElement).toBe(field().element)
    field().element.blur()
    await wrapper.get(find('reply-attach')).trigger('click')
    expect(document.activeElement).not.toBe(field().element)
  })

  it('holds back what is too long or empty', async () => {
    const { wrapper, type, enter } = await box()
    await type('   ')
    await enter()
    await type('a'.repeat(31))
    await enter()
    expect(wrapper.emitted('send')).toBeUndefined()
    expect(wrapper.get(find('reply-send')).attributes('disabled')).toBeDefined()
  })

  it('takes the files the server names, and says what is wrong with the others', async () => {
    const { wrapper, store } = await box()
    expect(wrapper.get(find('reply-files-input')).attributes('accept')).toBe('.jpg,.pdf')
    const attach = (...files: File[]) => { (wrapper.vm as unknown as { attach: (files: File[]) => void }).attach(files); return flushPromises() }
    const names = () => store.drafts.c1?.files.map(f => f.name) ?? []
    await attach(file('a.exe'), file('b.JPG'), file('lớn.pdf', 2 * 1024 * 1024))
    expect(names()).toEqual(['b.JPG'])
    expect(wrapper.get('[role=alert]').text()).toContain('a.exe')
    await attach(file('c.pdf'), file('d.pdf'))
    expect(names()).toEqual(['b.JPG', 'c.pdf'])
    expect(wrapper.get('[role=alert]').text()).toContain('2')
  })

  it('counts the files together, as the server does', async () => {
    const { wrapper, store } = await box()
    const { attach } = wrapper.vm as unknown as { attach: (files: File[]) => void }
    attach([file('a.pdf', 700 * 1024), file('b.pdf', 700 * 1024)])
    await flushPromises()
    expect(store.drafts.c1?.files.map(f => f.name)).toEqual(['a.pdf'])
    expect(wrapper.get('[role=alert]').text()).toContain('Tổng các file')
  })

  it('gives the reason of the server when nothing can be sent, and still offers an agent', async () => {
    for (const reason of ['no_permission', 'channel_off', 'account_changed', 'unsupported', 'not_configured', 'something_new']) {
      const { wrapper } = await box({ allowed: false, reason })
      expect(wrapper.find(find('reply-input')).exists()).toBe(false)
      expect(wrapper.get(find('reply-shut')).text()).not.toMatch(/msg_/)
      await wrapper.get(`${find('reply-shut')} button`).trigger('click')
      expect(wrapper.emitted('ask')).toHaveLength(1)
      wrapper.unmount()
    }
  })
})

describe('whose Zalo it goes out with', () => {
  const other = (id: string, over: Partial<OtherAccount> = {}): OtherAccount => ({ conversation_id: id, channel_id: `ch-${id}`, sender_name: `Zalo ${id}`, account: 'company', ...over })
  async function reads(store: ReturnType<typeof useConversationStore>, ...accounts: OtherAccount[]) {
    api.get.mockResolvedValueOnce({ data: { accounts } })
    await store.fetchOtherAccounts('t1', 'c1', true)
    await flushPromises()
  }
  // Shows the menu as if it stood open.
  const open = { VMenu: { template: '<div><slot name="activator" :props="{}" /><slot /></div>' }, VList: { template: '<div><slot /></div>' }, VListItem: { props: ['title', 'subtitle'], template: '<button><slot name="prepend" />{{ title }} {{ subtitle }}</button>' } }

  it('names it beside the logo, and asks nothing where there is no choice', async () => {
    for (const [rules, words] of [[{ account: 'mine' }, 'Zalo của tôi'], [{ account: 'company' }, 'Zalo công ty']] as const) {
      const { wrapper } = await box(rules)
      expect(wrapper.get(find('account-label')).text()).toBe(words)
      expect(wrapper.get(`${find('account-label')} img`).attributes('src')).toMatch(/zalo/i)
      expect(wrapper.find(find('account-switch')).exists()).toBe(false)
      wrapper.unmount()
    }
    const { wrapper } = await box()
    expect(wrapper.find(find('account-label')).exists()).toBe(false)
  })

  it('leads to the conversation another account has with the same group', async () => {
    const { wrapper, store } = await box({ account: 'mine' }, undefined, open)
    await reads(store, other('c2'), other('c3'))
    expect(wrapper.get(find('account-switch')).text()).toBe('Zalo của tôi')
    expect(wrapper.findAll(find('account-option')).map(o => o.text())).toEqual(['Zalo công ty Zalo c2', 'Zalo công ty Zalo c3'])
    await wrapper.findAll(find('account-option'))[1]!.trigger('click')
    expect(wrapper.emitted('account')).toEqual([['c3']])
  })

  it('takes no more files along than fit into one message', async () => {
    const { wrapper, store } = await box({ account: 'company' })
    store.writeDraft('c1', { text: 'Mẫu này ạ', files: [file('a.jpg'), file('b.jpg'), file('c.jpg')] })
    ;(wrapper.vm as unknown as { moved: () => void }).moved()
    await flushPromises()
    expect(store.drafts.c1).toMatchObject({ text: 'Mẫu này ạ', files: [{ name: 'a.jpg' }, { name: 'b.jpg' }] })
    expect(wrapper.get('[role=alert]').text()).toContain('2')
  })

  it('says whose it is where the person cannot write, and shows the way out in one press', async () => {
    for (const [rules, words] of [
      [{ reason: 'company_account', account: 'company' }, 'Zalo công ty'],
      [{ reason: 'staff_account', account: 'staff', account_owner: 'An' }, 'An'],
      [{ reason: 'staff_account', account: 'staff' }, 'chưa'],
    ] as const) {
      const { wrapper, store } = await box({ allowed: false, ...rules })
      const line = wrapper.get(find('reply-shut'))
      expect(line.text()).toContain(words)
      expect(line.text()).not.toMatch(/msg_|\{/)
      expect(line.get('img').attributes('src')).toMatch(/zalo/i)
      await reads(store, other('c2', { account: 'mine' }))
      await wrapper.get(find('account-switch')).trigger('click')
      expect(wrapper.emitted('account')).toEqual([['c2']])
      wrapper.unmount()
    }
  })
})

describe('words for an agent never reach the customer', () => {
  it('turns inward with a tag, and stays so when the tag is deleted', async () => {
    const { wrapper, type, enter, field, store } = await box()
    await type('Xem nợ giúp @ke')
    field().element.setSelectionRange(15, 15)
    await field().trigger('click')
    await wrapper.get('[data-testid=chat-tag-option]').trigger('click')
    await flushPromises()
    expect(store.drafts.c1).toMatchObject({ text: 'Xem nợ giúp @Kế toán nội bộ ', internal: true, mentions: [{ id: 'g1' }] })
    expect(wrapper.find(find('reply-internal')).exists()).toBe(true)
    await type('Xem nợ giúp')
    await enter()
    expect(wrapper.emitted('send')).toBeUndefined()
    expect(wrapper.emitted('work')).toMatchObject([[{ text: 'Xem nợ giúp', internal: true }]])
  })

  it('asks first when a name was typed and not chosen', async () => {
    const { wrapper, type, enter } = await box()
    await type('@kế xem nợ')
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('send')).toBeUndefined()
    // The person says that it is for the customer after all.
    await wrapper.get(find('reply-to-customer')).trigger('click')
    await enter({ key: 'Escape' })
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('send')).toMatchObject([[{ text: '@kế xem nợ', internal: false }]])
    expect(wrapper.emitted('work')).toBeUndefined()
  })

  it('sees the name before a comma, and asks again for a name that came later', async () => {
    const { wrapper, type } = await box()
    const send = () => wrapper.get('form').trigger('submit')
    await type('@Kế, khách này còn nợ không?')
    await send()
    expect(wrapper.emitted('send')).toBeUndefined()
    await wrapper.get(find('reply-to-customer')).trigger('click')
    await type('nhờ (@toán) xem giúp')
    await send()
    expect(wrapper.emitted('send')).toBeUndefined()
    expect(wrapper.find(find('reply-internal')).exists()).toBe(true)
  })

  it('leaves an address alone, and "@" to those who may give work', async () => {
    const { wrapper, type } = await box()
    await type('gui ke@bbi.vn')
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('send')).toHaveLength(1)
    wrapper.unmount()
    const other = await box({}, ['lookup_order'])
    expect(other.wrapper.find(find('reply-tag')).exists()).toBe(false)
  })

  it('looks at the files again when the words change their reader', async () => {
    const { wrapper, store } = await box()
    store.writeDraft('c1', { text: 'Đọc giúp', internal: true, files: [file('nợ.xlsx'), file('a.pdf')] })
    await flushPromises()
    await wrapper.get(find('reply-to-customer')).trigger('click')
    expect(store.drafts.c1).toMatchObject({ text: 'Đọc giúp', internal: false })
    expect(store.drafts.c1!.files.map(f => f.name)).toEqual(['a.pdf'])
    expect(wrapper.get('[role=alert]').text()).toContain('nợ.xlsx')
  })

  it('sends no "@" to the customer while it is not known whom the person can tag', async () => {
    const { wrapper, type, chat } = await box()
    chat.abilities = null
    chat.agents = null
    api.get.mockClear()
    api.get.mockRejectedValue(new Error('down'))
    await type('@kế xem nợ')
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('send')).toBeUndefined()
    expect(wrapper.find(find('reply-internal')).exists()).toBe(true)
    expect(api.get.mock.calls.map(([path]) => path)).toContain('/tenants/t1/app-chat')
    // Words without an "@" are for the customer all the same.
    await wrapper.get(find('reply-to-customer')).trigger('click')
    await type('')
    await type('Dạ chào chị')
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('send')).toMatchObject([[{ text: 'Dạ chào chị' }]])
  })
})

describe('a message that did not go out', () => {
  const state = (item: Partial<OutgoingMessage>, over: object = {}) => mount(SendState, {
    props: { item: { id: 'o1', client_id: 'x', text: 'Chào', content_type: 'text', attachments: [], status: 'failed', created_at: '', ...item }, app: 'Zalo', channelType: 'zalo_oa', mine: true, canSend: true, ...over },
    global: { plugins: [i18n], stubs: { VIcon: true } },
  })
  const does = (wrapper: ReturnType<typeof state>) => [wrapper.find(find('send-again')).exists(), wrapper.find(find('send-discard')).exists()]

  it('says why, and offers only what is true', () => {
    const failed = state({ error: 'gateway_offline' })
    expect(failed.text()).toContain('Chưa gửi được: Kênh đang mất kết nối.')
    expect(does(failed)).toEqual([true, true])
    // The channel is off: it cannot go again, but it can be dropped.
    expect(does(state({ error: 'channel_off' }, { canSend: false }))).toEqual([false, true])
    // It may be with the server already: dropped only here, it would still go out.
    const unsure = state({ status: 'unknown', local: true, error: 'offline' })
    expect(unsure.text()).toContain('chưa rõ tin đã đi chưa')
    expect(does(unsure)).toEqual([true, false])
    expect(does(state({ status: 'unknown' }))).toEqual([true, true])
    expect(does(state({}, { mine: false }))).toEqual([false, false])
  })

  it('sends the owner to where the refused token of this channel is kept', () => {
    const refused = (channelType: string) => state({ error: 'no_access' }, { channelType }).text()
    expect(refused('facebook')).toContain('Chất lượng CSKH › Phân loại › Pancake')
    for (const type of ['instagram', 'shopee']) {
      expect(refused(type)).toContain('trang Kênh chat')
      expect(refused(type)).not.toContain('Chất lượng CSKH')
    }
    for (const type of ['facebook', 'instagram', 'shopee']) expect(refused(type)).toContain('Page access token')
    // The other reasons are the same on every channel, and a new one is still words.
    expect(state({ error: 'channel_off' }, { channelType: 'facebook' }).text()).toContain('Kênh đang tắt.')
    expect(state({ error: 'not_known_yet' }, { channelType: 'facebook' }).text()).toContain('Kênh không nhận tin này.')
  })
})

describe('the words of an answer', () => {
  it('loses the marks a chat app does not know', () => {
    expect(plainAnswer('## Đơn SO-1\n\n**Đang giao**, xem [ở đây](https://a.vn/1).\n\n| Mã | SL |\n|---|---|\n| E8 | 2 |\n\n* một\n* `hai`')).toBe('Đơn SO-1\n\nĐang giao, xem ở đây: https://a.vn/1.\n\nMã - SL\nE8 - 2\n\n- một\n- hai')
    expect(plainAnswer('2 * 3 * 4 = 24, bên A * B')).toBe('2 * 3 * 4 = 24, bên A * B')
  })

  it('says what a cut message was about', () => {
    const t = (key: string) => key
    expect(lastWords({ text: '{"title":"Báo giá \\"E8\\"","description":"","href":"https://a.v' }, t)).toBe('Báo giá "E8"')
    expect(lastWords({ text: '{"href":"https://a.vn/x.jpg","thumb":"https://a.v', content_type: 'image' }, t)).toBe('msg_image_note')
    expect(lastWords({ text: '[sticker]' }, t)).toBe('msg_sticker_note')
    expect(lastWords({ text: '[gấp] gọi lại' }, t)).toBe('[gấp] gọi lại')
    // A message taken back in Zalo comes as its ids alone, here cut short.
    expect(lastWords({ text: '{"globalMsgId":7512345,"cliMsgId":17' }, t)).toBe('msg_recalled_note')
  })

  it('says what a reminder is about and when, where a message stands in one line', () => {
    const t = (key: string) => key
    const content = JSON.stringify({ title: '⏰ Họp sale', description: 'Thứ Sáu, 1 tháng 1 lúc 16:20', action: 'show.profile', type: '8', params: '{"actions":[{"actionId":"action.open.reminder"}]}' })
    expect(messageWords({ content, content_type: 'contact_card', attachments: '[]' }, t)).toBe('msg_reminder: ⏰ Họp sale · Thứ Sáu, 1 tháng 1 lúc 16:20')
    expect(lastWords({ text: 'Thứ Sáu, 1 tháng 1 lúc 16:20', words: '⏰ Họp sale · Thứ Sáu, 1 tháng 1 lúc 16:20', content_type: 'contact_card' }, t)).toBe('⏰ Họp sale · Thứ Sáu, 1 tháng 1 lúc 16:20')
  })
})
