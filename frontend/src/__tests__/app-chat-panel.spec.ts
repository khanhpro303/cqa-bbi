// @vitest-environment happy-dom
import { AxiosError } from 'axios'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick, reactive, ref } from 'vue'
import AppChat from '../components/app-chat/AppChat.vue'
import ChatLauncher from '../components/app-chat/ChatLauncher.vue'
import ChatPanel from '../components/app-chat/ChatPanel.vue'
import MascotStage from '../components/app-chat/MascotStage.vue'
import i18n from '../i18n'
import { useAppChatStore } from '../stores/appChat'
import { useArtifactPanelStore } from '../stores/artifactPanel'
import { useAuthStore } from '../stores/auth'
import { useGuideStore } from '../stores/guide'
import { useTestChatStore } from '../stores/testChat'

const mocks = vi.hoisted(() => ({ api: { get: vi.fn(), post: vi.fn(), patch: vi.fn(), delete: vi.fn() }, push: vi.fn(), replace: vi.fn(), stream: vi.fn(), guard: (): unknown => undefined, pop: (_to: string, _from: string, _how: { direction: string }): void => {} }))
const route = reactive({ path: '/t1/crm', fullPath: '/t1/crm?tab=orders', query: {} as Record<string, string> })
const display = { width: ref(1440), mdAndUp: ref(true) }
vi.mock('../api', () => ({ default: mocks.api }))
vi.mock('../utils/eventStream', () => ({ readEventStream: mocks.stream }))
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ push: mocks.push, replace: mocks.replace, beforeEach: (guard: () => unknown) => { mocks.guard = guard; return () => {} }, afterEach: () => () => {},
  options: { history: { listen: (tell: typeof mocks.pop) => { mocks.pop = tell; return () => {} } } } }) }))
vi.mock('vuetify', () => ({
  useDisplay: () => display,
  useLayout: () => ({ mainRect: ref({ left: 56, right: 420, top: 0, bottom: 0 }) }),
  useTheme: () => ({ current: ref({ dark: false }) }),
}))
enableAutoUnmount(afterEach)

const at = '2026-12-25T01:00:00Z'
const card = { id: 'a1', message_id: 'r1', tool: 'draft_order_create', status: 'pending', expires_at: '2999-01-01T00:00:00Z', card: { subject: 'Đơn cho chị Hạnh', fields: [{ key: 'customer', value: 'Hạnh' }] } }
const saved = {
  chat: { id: 'k1', title: 'Đơn chị Hạnh', created_at: at, updated_at: at },
  messages: [
    { id: 'q1', chat_id: 'k1', role: 'user', status: 'done', text: 'Lên đơn cho chị Hạnh', page: 'CRM (/crm)', created_at: at },
    { id: 'r1', chat_id: 'k1', role: 'assistant', status: 'done', text: 'Đơn đây.', steps: [], created_at: at },
  ],
  actions: [card],
}
const global = {
  plugins: [i18n],
  stubs: {
    VNavigationDrawer: { props: ['modelValue', 'width', 'permanent', 'temporary'], template: '<aside><slot /></aside>' },
    VMenu: { template: '<div><slot name="activator" :props="{}" /><slot /></div>' }, VDialog: { props: ['modelValue'], template: '<div v-if="modelValue"><slot /></div>' },
    VBtn: { template: '<button type="button"><slot /></button>' }, VListItem: { props: ['title'], template: '<button type="button">{{ title }}</button>' },
    VIcon: true, VList: { template: '<div><slot /></div>' }, VDivider: true, VSpacer: true, VCard: { template: '<div><slot /></div>' }, VCardText: { template: '<div><slot /></div>' },
    VCardActions: { template: '<div><slot /></div>' }, VAlert: { template: '<p><slot /></p>' }, VProgressCircular: true, VTextField: true, IdentityAvatar: { props: ['src'], template: '<img :src="src">' },
  },
}
const find = (id: string) => `[data-testid=${id}]`
let abilities: { ready: boolean; problem: string; tools: { name: string; writes: boolean }[]; max_text: number }

beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
  i18n.global.locale.value = 'vi'
  display.width.value = 1440
  display.mdAndUp.value = true
  Object.assign(route, { path: '/t1/crm', fullPath: '/t1/crm?tab=orders', query: {} })
  abilities = { ready: true, problem: '', max_text: 20, tools: [{ name: 'lookup_order', writes: false }] }
  mocks.push.mockReset()
  mocks.stream.mockReset().mockReturnValue(new Promise(() => {}))
  mocks.api.get.mockReset().mockImplementation((path: string) => Promise.resolve({ data: path.endsWith('/chats/k1') ? saved : path.endsWith('/chats') ? { chats: [saved.chat], more: false } : abilities }))
  mocks.api.post.mockReset().mockImplementation((path: string, body: { text: string }) => Promise.resolve({ data: path.endsWith('/messages')
    ? { chat: saved.chat, question: { ...saved.messages[0], id: 'q9', text: body.text }, answer: { ...saved.messages[1], id: 'r9', status: 'running', text: '' } }
    : { action: { ...card, status: path.endsWith('/confirm') ? 'done' : 'dismissed', result: 'Đã tạo đơn nháp SO-1.' } } }))
  const auth = useAuthStore()
  auth.user = { id: 'u1', email: 'a@b.c', name: 'Huỳnh Anh', avatar: 'mascot:fox' } as never
  auth.tenantPerms = { role: 'member', permissions: {} } as never
})

const menu = [{ route: '/t1', label: 'nav_dashboard' }, { route: '/t1/crm', label: 'nav_crm' }]
async function app() {
  const wrapper = mount(AppChat, { props: { tenantId: 't1', menu }, global, attachTo: document.body })
  await flushPromises()
  await vi.dynamicImportSettled()
  await flushPromises()
  return wrapper
}
const press = (key: string, more = {}) => window.dispatchEvent(new KeyboardEvent('keydown', { key, ...more }))

describe('the robot of the test chat', () => {
  const robot = find('test-chat-open')
  it('is there for whoever may try a bot, and opens the test chat', async () => {
    const wrapper = await app()
    expect(wrapper.find(robot).exists()).toBe(false)
    expect(wrapper.getComponent(ChatLauncher).props('stacked')).toBe(false)
    useAuthStore().tenantPerms = { role: 'member', permissions: { knowledge: 'r' } } as never
    await nextTick()
    expect(wrapper.getComponent(ChatLauncher).props('stacked')).toBe(true)
    await wrapper.get(robot).trigger('click')
    const test = useTestChatStore()
    expect([test.isOpen, test.mode]).toEqual([true, 'knowledge'])
    // The panel is on screen: its own button closes it.
    test.visible = true
    await nextTick()
    expect(wrapper.find(robot).exists()).toBe(false)
  })

  it('stays beside the in-app chat, steps aside for the guide, and leaves phones to the top bar', async () => {
    useAuthStore().tenantPerms = { role: 'owner', permissions: {} } as never
    const wrapper = await app()
    useAppChatStore().open()
    await nextTick()
    expect(wrapper.find(find('chat-open')).exists()).toBe(false)
    expect(wrapper.get('.test-launcher').classes()).toContain('is-low')
    useGuideStore().view = 'home'
    await nextTick()
    expect(wrapper.find(robot).exists()).toBe(false)
    useGuideStore().view = 'closed'
    display.mdAndUp.value = false
    await nextTick()
    expect(wrapper.find(robot).exists()).toBe(false)
  })

  it('calls out when the mouse rests on it, not when it passes by or a finger taps', async () => {
    vi.useFakeTimers()
    try {
      useAuthStore().tenantPerms = { role: 'owner', permissions: {} } as never
      const wrapper = mount(AppChat, { props: { tenantId: 't1', menu }, global, attachTo: document.body })
      const place = wrapper.get('.test-launcher').element, invite = () => wrapper.find(find('test-chat-invite'))
      const point = async (type: string, pointerType: string, ms: number) => {
        place.dispatchEvent(new PointerEvent(type, { pointerType }))
        vi.advanceTimersByTime(ms)
        await nextTick()
      }
      await point('pointerenter', 'touch', 500)
      expect(invite().exists()).toBe(false)
      await point('pointerenter', 'mouse', 60)
      await point('pointerleave', 'mouse', 500)
      expect(invite().exists()).toBe(false)
      await point('pointerenter', 'mouse', 500)
      expect(invite().text()).toBe('Chào bạn, muốn chat thử với các thể loại bot thì nhào vô!')
      await point('pointerleave', 'mouse', 0)
      vi.advanceTimersByTime(1000)
      expect(invite().exists()).toBe(false)
    } finally { vi.useRealTimers() }
  })
})

describe('the chat beside the page', () => {
  it('opens from the mascot, sends the open page along and closes again', async () => {
    const wrapper = await app()
    expect(wrapper.find(find('chat-panel')).exists()).toBe(false)
    await wrapper.get(find('chat-open')).trigger('click')
    await flushPromises(); await vi.dynamicImportSettled(); await flushPromises()
    const chat = useAppChatStore()
    expect(chat.visible).toBe(true)
    expect(wrapper.find(find('chat-launcher')).exists()).toBe(false)
    expect(wrapper.get(find('chat-idea')).text()).toBeTruthy()
    await wrapper.get(find('chat-input')).setValue('Còn hàng không?')
    await wrapper.get(find('chat-input')).trigger('keydown', { key: 'Enter' })
    await flushPromises()
    const [path, body] = mocks.api.post.mock.calls[0]!
    expect(path).toBe('/tenants/t1/app-chat/messages')
    expect(body).toMatchObject({ text: 'Còn hàng không?', chat_id: '' })
    expect(body.page).toContain('(/crm?tab=orders)')
    expect((wrapper.get(find('chat-input')).element as HTMLTextAreaElement).value).toBe('')
    expect(wrapper.find(find('chat-stop')).exists()).toBe(true)
    await wrapper.get(find('chat-close')).trigger('click')
    await nextTick()
    expect(chat.visible).toBe(false)
    expect(document.activeElement).toBe(wrapper.get(find('chat-open')).element)
  })

  it('opens on the suggestions of the day from a link, which then leaves the address', async () => {
    useAuthStore().tenantPerms = { role: 'member', permissions: { work_suggestions: 'r' } } as never
    route.query = { tab: 'orders', chat: 'suggestions' }
    const wrapper = await app()
    expect(wrapper.find(find('suggestions-view')).exists()).toBe(true)
    expect(mocks.replace).toHaveBeenCalledWith({ query: { tab: 'orders' } })
    await wrapper.find(find('chat-back')).trigger('click')
    expect(wrapper.find(find('suggestions-view')).exists()).toBe(false)
  })

  it('takes the news of suggestions for read once the first ones stand in the empty chat', async () => {
    useAuthStore().tenantPerms = { role: 'member', permissions: { work_suggestions: 'r' } } as never
    const suggestion = { id: 's1', title: 'Kiểm kho', reason: '', todo: 'Kiểm kho', tool: '', at: null, past: false, unsure: false, group: { id: 'g', name: 'Kho', channel: '', channel_type: 'personal_zalo_import' }, conversation_id: 'c', evidence: [], sources: ['Kho'], shared: true, same_work: null, done: false, created_at: '', seen_at: '' }
    const answers = mocks.api.get.getMockImplementation()!
    mocks.api.get.mockImplementation((path: string, ...rest: unknown[]) => path.endsWith('/work-suggestions') ? Promise.resolve({ data: { suggestions: [suggestion] } })
      : path.endsWith('/news') ? Promise.resolve({ data: { chats: [{ id: 'k7', title: 'Đề xuất hôm nay', news_at: '2027-01-02T00:00:00Z', kind: 'suggestions', agent: '', work: 'Có 1 đề xuất mới' }], waiting: 0 } }) : answers(path, ...rest))
    const wrapper = await app()
    expect(mocks.api.post.mock.calls.filter(([path]) => String(path).endsWith('/seen'))).toEqual([]) // closed, nobody saw them
    useAppChatStore().open()
    await flushPromises()
    expect(wrapper.findAll(find('suggestion'))).toHaveLength(1)
    expect(wrapper.find(find('chat-news')).exists()).toBe(false)
    expect(wrapper.findAll(find('chat-idea'))).toHaveLength(0)
    expect(mocks.api.post.mock.calls.filter(([path]) => String(path).endsWith('/k7/seen'))).toHaveLength(1)
  })

  it('keeps the news while some of the suggestions do not stand in the empty chat', async () => {
    useAuthStore().tenantPerms = { role: 'member', permissions: { work_suggestions: 'r' } } as never
    const suggestion = { title: 'Kiểm kho', reason: '', todo: 'Kiểm kho', tool: '', at: null, past: false, unsure: false, group: { id: 'g', name: 'Kho', channel: '', channel_type: 'personal_zalo_import' }, conversation_id: 'c', evidence: [], sources: ['Kho'], shared: true, same_work: null, done: false, created_at: '', seen_at: '' }
    const answers = mocks.api.get.getMockImplementation()!
    mocks.api.get.mockImplementation((path: string, ...rest: unknown[]) => path.endsWith('/work-suggestions') ? Promise.resolve({ data: { suggestions: ['a', 'b', 'c', 'd'].map(id => ({ ...suggestion, id })) } })
      : path.endsWith('/news') ? Promise.resolve({ data: { chats: [{ id: 'k7', title: 'Đề xuất hôm nay', news_at: '2027-01-02T00:00:00Z', kind: 'suggestions', agent: '', work: 'Có 4 đề xuất mới' }], waiting: 0 } }) : answers(path, ...rest))
    const wrapper = await app()
    useAppChatStore().open()
    await flushPromises()
    expect(wrapper.find(find('chat-news')).exists()).toBe(true)
    await wrapper.find(find('suggestions-all')).trigger('click')
    await flushPromises()
    expect(mocks.api.post.mock.calls.filter(([path]) => String(path).endsWith('/k7/seen'))).toHaveLength(1)
  })

  it('makes room for an open file and for the guide', async () => {
    const wrapper = await app()
    const chat = useAppChatStore(), files = useArtifactPanelStore(), guide = useGuideStore()
    chat.open()
    await nextTick()
    expect(chat.visible).toBe(true)
    files.open({ id: 'a', name: 'a.md', href: '/a', tenantId: 't1' })
    await nextTick()
    expect(chat.visible).toBe(false)
    // The mascot brings the chat back in place of the file.
    await wrapper.get(find('chat-open')).trigger('click')
    expect(files.isOpen).toBe(false)
    expect(chat.visible).toBe(true)
    guide.view = 'tour'
    await nextTick()
    expect(chat.visible).toBe(false)
    expect(wrapper.getComponent(ChatLauncher).props('plain')).toBe(true)
    guide.view = 'home'
    await nextTick()
    expect(wrapper.findComponent(ChatLauncher).exists()).toBe(false)
  })

  it('shows the real controls without sending, acknowledging replies or changing saved chat preferences', async () => {
    const wrapper = await app()
    const guide = useGuideStore(), chat = useAppChatStore()
    chat.unread = true
    chat.view = 'history'
    chat.draft = 'Bản nháp'
    guide.view = 'tour'
    guide.chatPanel = 'chat'
    await vi.dynamicImportSettled()
    await flushPromises()
    expect(wrapper.get('[data-guide="chat-input"]').element).toBe(wrapper.get(find('chat-input')).element)
    expect(wrapper.get('[data-guide="chat-page"]').text()).toContain('CRM')
    expect(wrapper.get('[data-guide="chat-history"]').element).toBe(wrapper.get(find('chat-history-open')).element)
    guide.chatPanel = 'abilities'
    await flushPromises()
    expect(wrapper.get(find('chat-abilities')).text()).toContain(i18n.global.t('apc_can_read'))
    expect(wrapper.get(find('chat-abilities')).text()).not.toContain(i18n.global.t('apc_can_write'))
    const highlight = '[data-guide="chat-abilities"]'
    expect(wrapper.get(highlight).text()).toContain(i18n.global.t('ag_tool_lookup_order'))
    chat.abilities!.tools.push({ name: 'draft_order_create', writes: true })
    await nextTick()
    expect(wrapper.findAll(highlight)).toHaveLength(1)
    expect(wrapper.get(highlight).text()).toContain(i18n.global.t('apc_do_draft_order_create'))
    expect(chat.visible).toBe(false)
    guide.close()
    await nextTick()
    expect(chat.unread).toBe(true)
    expect(chat.isOpen).toBe(false)
    expect(chat.view).toBe('history')
    expect(chat.draft).toBe('Bản nháp')
    expect(localStorage.getItem('cqa_app_chat:u1:t1')).toBeNull()
    expect(mocks.api.get.mock.calls.map(([path]) => path)).toEqual(['/tenants/t1/app-chat/news', '/tenants/t1/app-chat'])
    expect(mocks.api.post).not.toHaveBeenCalled()
  })

  it('dismisses the temporary panel on phone Back without trapping navigation', async () => {
    display.width.value = 390
    display.mdAndUp.value = false
    await app()
    const guide = useGuideStore()
    guide.view = 'tour'
    guide.chatPanel = 'abilities'
    await nextTick()
    mocks.pop('/a', '/b', { direction: 'back' })
    expect(mocks.guard()).toBe(false)
    await nextTick()
    expect(guide.view).toBe('closed')
    expect(guide.chatPanel).toBeNull()
    expect(mocks.guard()).toBeUndefined()
    expect(localStorage.getItem('cqa_app_chat:u1:t1')).toBeNull()
  })

  it('pushes the page on a wide screen, lies over it on a narrow one, and fills a phone', async () => {
    const wrapper = await app()
    useAppChatStore().open()
    await nextTick()
    const drawer = () => wrapper.findComponent('aside') as unknown as { props: () => { width: number; permanent: boolean } }
    expect(drawer().props()).toMatchObject({ width: 420, permanent: true })
    display.width.value = 1100
    await nextTick()
    expect(drawer().props()).toMatchObject({ width: 420, permanent: false })
    display.width.value = 390
    display.mdAndUp.value = false
    await nextTick()
    expect(drawer().props()).toMatchObject({ width: 390, permanent: false })
    expect(wrapper.findComponent(ChatLauncher).exists()).toBe(false)
  })

  it('closes with the Back button of a phone, and stays on the page', async () => {
    display.width.value = 390
    display.mdAndUp.value = false
    const page = document.body.appendChild(document.createElement('main'))
    page.className = 'v-main'
    try {
      await app()
      const chat = useAppChatStore()
      chat.open()
      await nextTick()
      expect(page.hasAttribute('inert')).toBe(true)
      expect(mocks.guard()).toBeUndefined()
      expect(chat.isOpen).toBe(true)
      mocks.pop('/a', '/b', { direction: 'back' })
      expect(mocks.guard()).toBe(false)
      await nextTick()
      expect(chat.isOpen).toBe(false)
      expect(page.hasAttribute('inert')).toBe(false)
      chat.open()
      await nextTick()
      route.path = '/t1/users'
      await nextTick()
      expect(chat.isOpen).toBe(false)
    } finally { page.remove() }
  })

  it('opens and closes with Ctrl J, but not under the guide', async () => {
    await app()
    const chat = useAppChatStore()
    press('j', { ctrlKey: true })
    await nextTick()
    expect(chat.isOpen).toBe(true)
    press('j', { metaKey: true })
    await nextTick()
    expect(chat.isOpen).toBe(false)
    useGuideStore().view = 'tour'
    await nextTick()
    press('j', { ctrlKey: true })
    expect(chat.isOpen).toBe(false)
  })

  it('is not there for somebody without a role in the company', async () => {
    useAuthStore().tenantPerms = { role: '', permissions: {} } as never
    const wrapper = await app()
    expect(wrapper.find(find('chat-launcher')).exists()).toBe(false)
    expect(mocks.api.get).not.toHaveBeenCalled()
  })

  it('shows the mascot of the app for a person with a photo', async () => {
    useAuthStore().user!.avatar = 'photo:123e4567-e89b-12d3-a456-426614174000'
    const wrapper = await app()
    expect(wrapper.getComponent(ChatLauncher).props('mascot')).toBe('robot')
  })
})

describe('the mascot by the button', () => {
  const props = { mascot: 'fox', person: 'Anh', plain: false, unread: false, working: false, covered: false, firstGreeting: () => true }
  it('steps out when the mouse rests on it, says hello and leaves', async () => {
    vi.useFakeTimers()
    try {
      const wrapper = mount(ChatLauncher, { props, global })
      const box = wrapper.get(find('chat-launcher'))
      await box.trigger('pointerenter', { pointerType: 'mouse' })
      expect(wrapper.findComponent(MascotStage).exists()).toBe(false)
      await vi.advanceTimersByTimeAsync(300)
      const stage = wrapper.getComponent(MascotStage)
      expect(stage.props()).toMatchObject({ name: 'fox', first: ['enter', 'greet'] })
      expect(wrapper.text()).toContain('Chào Anh!')
      await box.trigger('pointerleave')
      await vi.advanceTimersByTimeAsync(700)
      expect(wrapper.text()).not.toContain('Chào Anh!')
    } finally { vi.useRealTimers() }
  })

  it.each([['passing by', { ...props }, 'mouse', 100], ['a finger', { ...props }, 'touch', 900], ['the 3D turned off', { ...props, plain: true }, 'mouse', 900]] as const)('stays in for %s', async (_name, given, pointerType, stay) => {
    vi.useFakeTimers()
    try {
      const wrapper = mount(ChatLauncher, { props: given, global })
      await wrapper.get(find('chat-launcher')).trigger('pointerenter', { pointerType })
      await vi.advanceTimersByTimeAsync(stay)
      await wrapper.get(find('chat-launcher')).trigger('pointerleave')
      await vi.advanceTimersByTimeAsync(900)
      expect(wrapper.findComponent(MascotStage).exists()).toBe(false)
    } finally { vi.useRealTimers() }
  })
})

describe('inside the panel', () => {
  const props = { mascot: 'fox', person: 'Anh', page: { title: 'CRM', section: 'crm', text: 'CRM (/crm)' }, fresh: true, focusFirst: false, full: false }
  async function panel(chatId = 'k1') {
    const chat = useAppChatStore()
    chat.enter('t1', 'u1', true)
    chat.open()
    if (chatId) await chat.openChat(chatId)
    await flushPromises()
    return { chat, wrapper: mount(ChatPanel, { props, global, attachTo: document.body }) }
  }

  it('carries out what is on a card only when its button is pressed', async () => {
    const { wrapper } = await panel()
    const action = wrapper.get(find('chat-action'))
    expect(action.text()).toContain('Chờ bạn xác nhận')
    expect(mocks.api.post).not.toHaveBeenCalled()
    await wrapper.get(find('chat-action-confirm')).trigger('click')
    await flushPromises()
    expect(mocks.api.post.mock.calls.map(([path]) => path)).toEqual(['/tenants/t1/app-chat/actions/a1/confirm'])
    expect(wrapper.get(find('chat-action')).text()).toContain('Đã tạo đơn nháp SO-1.')
    expect(wrapper.find(find('chat-action-confirm')).exists()).toBe(false)
  })

  it('leaves the view where a card is pressed, and moves it for what is new', async () => {
    const { chat, wrapper } = await panel()
    const scrollTo = vi.fn()
    ;(wrapper.get('.chat-list').element as HTMLElement).scrollTo = scrollTo as never
    await wrapper.get(find('chat-action-confirm')).trigger('click')
    await flushPromises()
    await chat.openChat('k1')
    await flushPromises()
    expect(scrollTo).not.toHaveBeenCalled()
    chat.messages = [...chat.messages, { ...chat.messages[0]!, id: 'q9' }]
    await flushPromises()
    expect(scrollTo).toHaveBeenCalled()
  })

  it('edits an earlier question in place, and gives the draft back when that is called off', async () => {
    const { chat, wrapper } = await panel()
    const field = () => wrapper.get(find('chat-input')).element as HTMLTextAreaElement
    await wrapper.get(find('chat-input')).setValue('đang viết dở')
    await wrapper.get(find('chat-edit')).trigger('click')
    expect(field().value).toBe('Lên đơn cho chị Hạnh')
    await wrapper.get(find('chat-input')).trigger('keydown', { key: 'Escape' })
    expect(field().value).toBe('đang viết dở')
    expect(chat.isOpen).toBe(true)
    await wrapper.get(find('chat-edit')).trigger('click')
    await wrapper.get(find('chat-input')).setValue('Lên 2 đơn')
    await wrapper.get(find('chat-input')).trigger('keydown', { key: 'Enter' })
    await flushPromises()
    expect(mocks.api.post.mock.calls[0]![1]).toMatchObject({ chat_id: 'k1', replace: 'q1', text: 'Lên 2 đơn', page: 'CRM (/crm)' })
    expect(field().value).toBe('đang viết dở')
  })

  it('keeps the draft and the edit when the person leaves while editing', async () => {
    const { chat, wrapper } = await panel()
    await wrapper.get(find('chat-input')).setValue('đang viết dở')
    await wrapper.get(find('chat-edit')).trigger('click')
    await wrapper.get(find('chat-input')).setValue('Lên 2 đơn')
    wrapper.unmount()
    expect(chat.draft).toBe('đang viết dở')
    expect(chat.editing).toMatchObject({ id: 'q1', text: 'Lên 2 đơn' })
  })

  it('shows what was done, not the lost connection, on a card that turns out to be done', async () => {
    const { wrapper } = await panel()
    mocks.api.post.mockRejectedValue(new AxiosError('Network Error'))
    mocks.api.get.mockResolvedValue({ data: { ...saved, actions: [{ ...card, status: 'done', result: 'Đã tạo đơn nháp SO-1.' }] } })
    await wrapper.get(find('chat-action-confirm')).trigger('click')
    await flushPromises()
    expect(wrapper.get(find('chat-action')).text()).toContain('Đã tạo đơn nháp SO-1.')
    expect(wrapper.get(find('chat-action')).text()).not.toContain('Mất kết nối')
  })

  it('begins a suggestion that lacks its order for the person to finish', async () => {
    const { wrapper } = await panel('')
    await wrapper.get(find('chat-idea')).trigger('click')
    expect(mocks.api.post).not.toHaveBeenCalled()
    expect((wrapper.get(find('chat-input')).element as HTMLTextAreaElement).value).toBe('Tra tình trạng đơn hàng ')
    expect(document.activeElement).toBe(wrapper.get(find('chat-input')).element)
  })

  it.each([['vi', 'Ghi vào second brain: '], ['en', 'Add to the second brain: ']] as const)('begins what to teach the second brain, and sends nothing without it (%s)', async (locale, begun) => {
    i18n.global.locale.value = locale
    abilities = { ...abilities, tools: [{ name: 'second_brain_draft', writes: true }] }
    const { wrapper } = await panel('')
    await wrapper.get(find('chat-idea')).trigger('click')
    await nextTick(); await nextTick()
    const field = wrapper.get(find('chat-input')).element as HTMLTextAreaElement
    expect(mocks.api.post).not.toHaveBeenCalled()
    expect(field.value).toBe(begun)
    expect(document.activeElement).toBe(field)
    expect(field.selectionStart).toBe(begun.length)
  })

  it('brings the focus back to the field from the history', async () => {
    const { chat, wrapper } = await panel()
    chat.view = 'history'
    await nextTick()
    chat.view = 'chat'
    await nextTick(); await nextTick()
    expect(document.activeElement).toBe(wrapper.get(find('chat-input')).element)
  })

  it('leaves Enter to the keyboard while a Vietnamese word is being typed', async () => {
    const { wrapper } = await panel('')
    await wrapper.get(find('chat-input')).setValue('chào')
    await wrapper.get(find('chat-input')).trigger('keydown', { key: 'Enter', isComposing: true })
    await wrapper.get(find('chat-input')).trigger('keydown', { key: 'Enter', shiftKey: true })
    expect(mocks.api.post).not.toHaveBeenCalled()
  })

  it('does not send the page once it is taken off, nor a text that is too long', async () => {
    const { chat, wrapper } = await panel('')
    await wrapper.get(find('chat-page-remove')).trigger('click')
    // A look at the history does not put it back.
    chat.view = 'history'
    await nextTick()
    chat.view = 'chat'
    await nextTick(); await nextTick()
    expect(wrapper.find(find('chat-page-remove')).exists()).toBe(false)
    await wrapper.get(find('chat-input')).setValue('x'.repeat(21))
    expect(wrapper.get(find('chat-send')).attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('20 ký tự')
    await wrapper.get(find('chat-input')).setValue('ngắn')
    await wrapper.get(find('chat-input')).trigger('keydown', { key: 'Enter' })
    await flushPromises()
    expect(mocks.api.post.mock.calls[0]![1]).toMatchObject({ text: 'ngắn', page: '' })
  })

  it('says why it cannot answer, and asks nothing', async () => {
    abilities = { ...abilities, ready: false, problem: 'ai_not_configured' }
    const { wrapper } = await panel('')
    expect(wrapper.get('[role=alert]').text()).toContain('chưa cài đặt AI')
    expect(wrapper.find(find('chat-idea')).exists()).toBe(false)
    await wrapper.get(find('chat-input')).setValue('chào')
    expect(wrapper.get(find('chat-send')).attributes('disabled')).toBeDefined()
  })

  it('plays the mascot with what happens', async () => {
    const { chat, wrapper } = await panel()
    const stage = () => wrapper.getComponent(MascotStage)
    expect(stage().props('working')).toBe(false)
    void chat.send('nữa')
    await flushPromises()
    expect(stage().props('working')).toBe(true)
    expect(wrapper.get(find('chat-now')).text()).toBe('Đang suy nghĩ')
  })
})
