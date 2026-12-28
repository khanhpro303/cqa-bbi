// @vitest-environment happy-dom
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick, reactive, ref } from 'vue'
import ChatThread from '../components/messages/ChatThread.vue'
import TestChat from '../components/test-chat/TestChat.vue'
import TestPhone from '../components/test-chat/TestPhone.vue'
import i18n from '../i18n'
import { useArtifactPanelStore } from '../stores/artifactPanel'
import { useAuthStore } from '../stores/auth'
import { useGuideStore } from '../stores/guide'
import { useTestChatStore } from '../stores/testChat'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), delete: vi.fn() }))
const nav = { guard: (): unknown => undefined, pop: (_to: string, _from: string, _how: { direction: string }): void => {} }
const rect = ref({ left: 56, right: 460, top: 0, bottom: 0 })
const route = reactive({ path: '/t1/crm' })
const display = { width: ref(1440), mdAndUp: ref(true) }
vi.mock('../api', () => ({ default: api }))
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({
  beforeEach: (guard: () => unknown) => { nav.guard = guard; return () => {} }, afterEach: () => () => {},
  options: { history: { listen: (tell: typeof nav.pop) => { nav.pop = tell; return () => {} } } },
}) }))
vi.mock('vuetify', () => ({ useDisplay: () => display, useLayout: () => ({ mainRect: rect }) }))
enableAutoUnmount(afterEach)

const box = { template: '<div><slot /></div>' }
const global = {
  plugins: [i18n],
  stubs: {
    VNavigationDrawer: { props: ['modelValue', 'width', 'permanent', 'temporary'], template: '<aside><slot /></aside>' },
    VBtn: { template: '<button type="button"><slot /></button>' }, VIcon: true, VAlert: { template: '<p><slot /></p>' },
    VSelect: true, VAutocomplete: true, VSwitch: true, VBtnToggle: box, ChannelSelect: true, ChannelAvatar: true, IdentityAvatar: true,
    SalesSetup: true, SalesMissionState: true, KnowledgeImagePreview: true, VDialog: true, VMenu: true, VProgressCircular: true,
  },
}
const find = (id: string) => `[data-testid=${id}]`
const mission = { id: 'sb1', customer_code: 'S062', customer_name: 'Minh Anh', agent_key: 'sale', status: 'active' }
const later = () => new Date(Date.now() + 3600_000).toISOString()

function can(permissions: Record<string, string>, role = 'member') {
  useAuthStore().tenantPerms = { role, permissions } as never
}

beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
  i18n.global.locale.value = 'vi'
  display.width.value = 1440
  display.mdAndUp.value = true
  rect.value = { left: 56, right: 460, top: 0, bottom: 0 }
  route.path = '/t1/crm'
  // Reduced motion: every message comes at once.
  vi.stubGlobal('matchMedia', (query: string) => ({ matches: query.includes('reduced-motion') }))
  api.get.mockReset().mockImplementation((url: string) => Promise.resolve({ data: url.endsWith('/options') ? { agents: [{ key: 'sale', name: 'Lan', is_active: true }] } : url.endsWith('/ai-teams') ? { teams: [] } : [] }))
  api.post.mockReset()
  api.delete.mockReset().mockResolvedValue({ data: {} })
  can({ sales_missions: 'rw', knowledge: 'r', ai_agent_management: 'rw' })
})
afterEach(() => { vi.unstubAllGlobals() })

function panel() {
  return mount(TestChat, { props: { tenantId: 't1' }, global, attachTo: document.body })
}
async function salesChat() {
  const wrapper = panel()
  useTestChatStore().open('sales')
  await flushPromises()
  api.post.mockResolvedValueOnce({ data: { session_id: 's1', state: { mission, events: [], questions: [] } } })
  const test = reactive((wrapper.getComponent({ name: 'SalesTest' }).vm as any).test) as any
  test.draft.open_first = false
  await test.start()
  await flushPromises()
  return wrapper
}
/** The customer writes something the bot must ask about. */
async function ask(wrapper: ReturnType<typeof panel>) {
  api.post.mockResolvedValueOnce({ data: {
    reply: 'Dạ em xin ý kiến quản lý chút ạ',
    state: { mission, events: [{ id: 'e1', kind: 'asked_manager', text: 'Khách trả 1tr45, bán không?' }], questions: [{ id: 'q1', code: 'NV4K7Q', status: 'pending', question: 'Khách trả 1tr45, bán không?', expires_at: later() }] },
  } })
  await wrapper.get(find('sc-input')).setValue('1tr45 được không')
  await wrapper.get(find('sc-input')).trigger('keydown', { key: 'Enter' })
  await flushPromises()
}

describe('who may try which bot', () => {
  it('follows the permissions the API asks for', () => {
    const modes = (permissions: Record<string, string>, role?: string) => {
      can(permissions, role)
      return useTestChatStore().modes
    }
    expect(modes({ sales_missions: 'r', ai_agent_management: 'r', messages: 'rwd' })).toEqual([])
    expect(modes({ sales_missions: 'rw' })).toEqual(['sales'])
    expect(modes({ sales_agent_management: 'rw' })).toEqual(['sales'])
    expect(modes({ knowledge: 'r' })).toEqual(['knowledge'])
    expect(modes({ ai_agent_management: 'rw' })).toEqual(['team'])
    expect(modes({}, 'owner')).toEqual(['sales', 'knowledge', 'team'])
  })

  it('opens nothing for a person who may try nothing, and falls back to what they may', () => {
    const test = useTestChatStore()
    can({ messages: 'r' })
    test.open('sales')
    expect(test.isOpen).toBe(false)
    can({ knowledge: 'r' })
    test.open('sales')
    expect(test.mode).toBe('knowledge')
  })

  it('starts from the robot with the bot the page is about, or with the last one', () => {
    const test = useTestChatStore()
    const from = (path: string, tab?: string) => { test.openOn({ path, query: { tab } }); return test.mode }
    expect(from('/t1/knowledge')).toBe('knowledge')
    expect(from('/t1/ai-agents', 'teams')).toBe('team')
    expect(from('/t1/crm')).toBe('team')
    expect(from('/t1/sales-missions')).toBe('sales')
    test.wanted = 'knowledge'
    test.close()
    expect(from('/t1/crm')).toBe('knowledge')
    test.wanted = 'team'
    expect(from('/t1/knowledge')).toBe('knowledge')
    expect(test.isOpen).toBe(true)
    // Not theirs to try: what they had stays.
    can({ knowledge: 'r' })
    expect(from('/t1/ai-agents', 'teams')).toBe('knowledge')
    expect(test.wanted).toBe('knowledge')
  })
})

describe('the test chat beside the page', () => {
  it('asks for nothing before it opens, then closes with Escape and gives the focus back', async () => {
    const from = document.body.appendChild(document.createElement('button'))
    const wrapper = panel()
    await flushPromises()
    expect(wrapper.find(find('test-chat')).exists()).toBe(false)
    expect(api.get).not.toHaveBeenCalled()
    from.focus()
    const test = useTestChatStore()
    test.open('knowledge')
    await flushPromises()
    expect(test.visible).toBe(true)
    expect(document.activeElement).toBe(wrapper.get('h2').element)
    await wrapper.get('h2').trigger('keydown', { key: 'Escape' })
    await flushPromises()
    expect(test.visible).toBe(false)
    expect(document.activeElement).toBe(from)
    // The robot goes as the panel opens: the one that comes back gets the focus.
    from.remove()
    test.open('knowledge')
    await flushPromises()
    const robot = document.body.appendChild(document.createElement('button'))
    robot.dataset.testid = 'test-chat-open'
    await wrapper.get('h2').trigger('keydown', { key: 'Escape' })
    await flushPromises()
    expect(document.activeElement).toBe(robot)
    robot.remove()
  })

  it('wears the look of Zalo or Messenger, keeps the choice and the chat', async () => {
    const wrapper = panel()
    useTestChatStore().open('knowledge')
    await flushPromises()
    await wrapper.get(find('kb-chat-input')).setValue('Bảo hành bao lâu?')
    expect(wrapper.getComponent(TestPhone).attributes('data-platform')).toBe('zalo')
    await wrapper.get(find('tc-skin-messenger')).trigger('click')
    expect(wrapper.getComponent(TestPhone).attributes('data-platform')).toBe('messenger')
    expect((wrapper.get(find('kb-chat-input')).element as HTMLTextAreaElement).value).toBe('Bảo hành bao lâu?')
    setActivePinia(createPinia())
    expect(useTestChatStore().skin).toBe('messenger')
  })

  it('keeps each chat while the person looks at another', async () => {
    const wrapper = panel()
    useTestChatStore().open('knowledge')
    await flushPromises()
    await wrapper.get(find('kb-chat-input')).setValue('Bảo hành bao lâu?')
    await wrapper.get(find('tc-mode-team')).trigger('click')
    expect(wrapper.find(find('kb-chat-input')).exists()).toBe(false)
    await wrapper.get(find('tc-mode-knowledge')).trigger('click')
    expect((wrapper.get(find('kb-chat-input')).element as HTMLTextAreaElement).value).toBe('Bảo hành bao lâu?')
  })

  it('makes room for an open file and for the guide', async () => {
    panel()
    const test = useTestChatStore(), files = useArtifactPanelStore(), guide = useGuideStore()
    test.open('knowledge')
    await flushPromises()
    files.open({ id: 'a', name: 'a.md', href: '/a', tenantId: 't1' })
    await nextTick()
    expect(test.visible).toBe(false)
    files.close()
    await nextTick()
    expect(test.visible).toBe(true)
    guide.$patch({ view: 'home' })
    await nextTick()
    expect(test.visible).toBe(false)
  })

  it('is a screen of its own on a phone, and closes when the person goes to another page', async () => {
    const main = document.body.appendChild(document.createElement('main'))
    main.className = 'v-main'
    display.width.value = 390
    display.mdAndUp.value = false
    const wrapper = panel()
    const test = useTestChatStore()
    test.open('knowledge')
    await flushPromises()
    expect(wrapper.getComponent(global.stubs.VNavigationDrawer).props('width')).toBe(390)
    expect(main.hasAttribute('inert')).toBe(true)
    route.path = '/t1/messages'
    await flushPromises()
    expect(test.isOpen).toBe(false)
    expect(main.hasAttribute('inert')).toBe(false)
    main.remove()
  })

  it('closes with the Back button of a phone, and the page behind it stays', async () => {
    display.width.value = 390
    display.mdAndUp.value = false
    panel()
    const test = useTestChatStore()
    test.open('knowledge')
    await flushPromises()
    nav.pop('/t1', '/t1/crm', { direction: 'back' })
    expect(nav.guard()).toBe(false)
    expect(test.isOpen).toBe(false)
    expect(nav.guard()).toBeUndefined()
  })
})

describe('the person in charge', () => {
  it('gets the question in a chat that opens by itself, and the answer goes back to the customer', async () => {
    const wrapper = await salesChat()
    expect(wrapper.find(find('sc-manager')).exists()).toBe(false)
    await ask(wrapper)
    const manager = wrapper.get(find('sc-manager'))
    expect(manager.classes()).toContain('is-beside')
    expect(manager.text()).toContain('Khách trả 1tr45, bán không?')
    // Asked over Zalo, whatever the customer writes from.
    await wrapper.get(find('tc-skin-messenger')).trigger('click')
    expect(manager.get('.test-phone').attributes('data-platform')).toBe('zalo')
    expect(useTestChatStore().beside).toBe(true)

    api.post.mockResolvedValueOnce({ data: { answer: { ack: 'Đã nhận chỉ thị' }, state: { mission, events: [{ id: 'e2', kind: 'follow_up', text: 'Dạ quản lý đồng ý 1tr45 ạ' }], questions: [] } } })
    await wrapper.get(find('sc-answer-input')).setValue('ok bán')
    await wrapper.get(find('sc-answer-input')).trigger('keydown', { key: 'Enter' })
    await flushPromises()
    expect(api.post).toHaveBeenLastCalledWith('/tenants/t1/sales-console/sessions/sb1/answer', { text: 'ok bán' })
    expect(manager.text()).toContain('Đã nhận chỉ thị')
    expect(wrapper.get(find('sc-chat')).text()).toContain('Dạ quản lý đồng ý 1tr45 ạ')
    expect((wrapper.get(find('sc-answer-input')).element as HTMLTextAreaElement).disabled).toBe(true)
  })

  it('is told by a message on top of the chat when there is no room for a second one', async () => {
    display.width.value = 390
    display.mdAndUp.value = false
    const wrapper = await salesChat()
    await ask(wrapper)
    expect(wrapper.find(find('sc-manager')).exists()).toBe(false)
    expect(wrapper.get(find('tc-push')).text()).toContain('Khách trả 1tr45, bán không?')
    await wrapper.get(find('tc-push')).trigger('click')
    expect(wrapper.get(find('sc-manager')).classes()).not.toContain('is-beside')
    expect(wrapper.find(find('tc-push')).exists()).toBe(false)
    expect(useTestChatStore().beside).toBe(false)
  })

  it('shows the dots while the bot writes, and decodes what the bot says in both chats', async () => {
    const wrapper = await salesChat()
    let answer!: (value: unknown) => void
    api.post.mockReturnValueOnce(new Promise(resolve => { answer = resolve }))
    await wrapper.get(find('sc-input')).setValue('giá sao em')
    await wrapper.get(find('sc-input')).trigger('keydown', { key: 'Enter' })
    await flushPromises()
    expect(wrapper.find(`${find('sc-chat')} ${find('bot-waiting')}`).exists()).toBe(true)
    answer({ data: { reply: 'Dạ 1tr7 ạ', state: { mission, events: [], questions: [] } } })
    await flushPromises()
    expect(wrapper.find(find('bot-waiting')).exists()).toBe(false)

    await ask(wrapper)
    const chats = wrapper.findAllComponents(ChatThread)
    expect(chats).toHaveLength(2)
    for (const chat of chats) {
      const { messages, reveal } = chat.props() as any
      expect(messages.some(reveal)).toBe(true)
      for (const message of messages) expect(reveal(message)).toBe(message.sender_type === 'customer')
    }
  })
  it('leaves the page with the panel, and comes back with it', async () => {
    const wrapper = await salesChat()
    const test = useTestChatStore()
    expect(wrapper.find(find('tc-manager-head')).exists()).toBe(true)
    test.close()
    await flushPromises()
    expect(wrapper.find(find('tc-manager-head')).exists()).toBe(false)
    test.open()
    await flushPromises()
    await ask(wrapper)
    expect(wrapper.find(find('sc-manager')).exists()).toBe(true)
    test.close()
    await flushPromises()
    expect(wrapper.find(find('sc-manager')).exists()).toBe(false)
    expect(test.beside).toBe(false)
    test.open()
    await flushPromises()
    expect(wrapper.get(find('sc-manager')).text()).toContain('Khách trả 1tr45, bán không?')
  })

  it('takes the focus only from a person who is in the panel', async () => {
    const wrapper = await salesChat()
    const field = document.body.appendChild(document.createElement('input'))
    await wrapper.get(find('sc-input')).setValue('1tr45 được không')
    field.focus()
    await ask(wrapper)
    expect(document.activeElement).toBe(field)
    field.remove()
  })

  it('shows on one screen why the customer got nothing after the answer', async () => {
    display.width.value = 390
    display.mdAndUp.value = false
    const wrapper = await salesChat()
    await ask(wrapper)
    await wrapper.get(find('tc-push')).trigger('click')
    api.post.mockResolvedValueOnce({ data: { answer: { ack: 'Đã nhận', follow_up_error: 'Bot chưa nhắn được cho khách' }, state: { mission, events: [], questions: [] } } })
    await wrapper.get(find('sc-answer-input')).setValue('ok bán')
    await wrapper.get(find('sc-answer-send')).trigger('submit')
    await flushPromises()
    expect(wrapper.find(find('sc-manager')).exists()).toBe(false)
    expect(wrapper.get(find('sc-chat')).text()).toContain('Bot chưa nhắn được cho khách')
  })

  it('gives a message back to the box when the bot could not answer it', async () => {
    const wrapper = await salesChat()
    api.post.mockRejectedValueOnce({ response: { data: { error: 'console_reply_failed' } } })
    await wrapper.get(find('sc-input')).setValue('giá sao em')
    await wrapper.get(find('sc-input')).trigger('keydown', { key: 'Enter' })
    await flushPromises()
    expect((wrapper.get(find('sc-input')).element as HTMLTextAreaElement).value).toBe('giá sao em')
    expect(wrapper.getComponent(TestPhone).props('lines')).toEqual([])
  })
})
