// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createVuetify } from 'vuetify'
import GuideHost from '../components/guide/GuideHost.vue'
import en from '../i18n/en'
import vi_ from '../i18n/vi'
import { useAppChatStore } from '../stores/appChat'
import { useAuthStore } from '../stores/auth'
import { useGuideStore } from '../stores/guide'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
vi.mock('../api', () => ({ default: api }))

const menu = ['messages', 'chat-memory', 'agent-memory'].map(page => ({ route: `/c1/${page}`, icon: 'mdi-circle', label: 'nav_messages' }))
const Page = { template: '<i />' }
// The spotlight measures the page; here only what it is asked to light up matters.
const Spotlight = { name: 'GuideSpotlight', props: ['target', 'ready', 'phone'], emits: ['lit', 'touch'], template: '<div><slot /></div>' }

async function open(guideSeen: boolean | undefined, permissions: Record<string, string> = { messages: 'r', cases: 'r' }) {
  setActivePinia(createPinia())
  const auth = useAuthStore()
  auth.user = { id: 'u1', email: 'a@b.c', name: 'Trân', guide_seen: guideSeen } as never
  auth.tenantPerms = { role: 'member', permissions } as never
  const guide = useGuideStore()
  guide.open()
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/c1', component: Page }, { path: '/c1/:page', component: Page }] })
  await router.push('/c1')
  const wrapper = mount(GuideHost, {
    props: { menu, base: '/c1' },
    attachTo: document.body,
    global: {
      plugins: [router, createVuetify(), createI18n({ legacy: false, locale: 'vi', messages: { vi: vi_, en } })],
      stubs: {
        teleport: true, GuideSpotlight: Spotlight, transition: true,
        VDialog: { template: '<div><slot /></div>' }, VCard: { template: '<div><slot /></div>' }, VSpacer: true, VIcon: true,
        VBtn: { template: '<button><slot /></button>' },
      },
    },
  })
  const press = async (id: string) => { await wrapper.get(`[data-testid="${id}"]`).trigger('click'); await flushPromises() }
  const key = async (name: string) => { window.dispatchEvent(new KeyboardEvent('keydown', { key: name })); await flushPromises() }
  const target = () => wrapper.getComponent(Spotlight).props('target')
  return { auth, guide, router, wrapper, press, key, target }
}

beforeEach(() => {
  localStorage.clear()
  document.body.innerHTML = ''
  api.put.mockReset().mockResolvedValue({ data: {} })
})

describe('guide for new users', () => {
  it('walks through the pages of this person and remembers that it was seen', async () => {
    const { auth, guide, router, wrapper, press, target } = await open(false)
    expect(wrapper.text()).toContain('Trân')
    await press('guide-begin')
    expect(api.put).toHaveBeenCalledWith('/profile/guide')
    expect(auth.user?.guide_seen).toBe(true)

    const seen = []
    for (let step = 0; step < 6; step++) {
      seen.push(`${router.currentRoute.value.fullPath} ${target()}`)
      await press('guide-next')
    }
    expect(seen).toEqual([
      '/c1 menu',
      '/c1/messages messages',
      '/c1/messages messages-work',
      '/c1/chat-memory?tab=cases cases',
      '/c1/chat-memory?tab=internal-work work',
      '/c1/agent-memory?tab=memories memory-add',
    ])
    expect(target()).toBe('assistant')
    await press('guide-next')
    expect(target()).toBe('profile')
    await press('guide-next')
    expect(guide.view).toBe('closed')
    expect(api.put).toHaveBeenCalledTimes(1)
  })

  it.each(['owner', 'admin', 'member'])('offers the chat steps to %s without a menu chapter', async role => {
    const { auth, guide, router, wrapper, press, target } = await open(true)
    auth.tenantPerms = { role, permissions: {} }
    await wrapper.setProps({ menu: [{ route: '/c1', icon: 'mdi-home', label: 'nav_home' }] })
    const chat = useAppChatStore()
    chat.abilities = { ready: true, problem: '', max_text: 4000, tools: [
      { name: 'draft_order_create', writes: true }, { name: 'lookup_order', writes: false },
    ] }
    chat.draft = 'Đang soạn'
    chat.view = 'history'
    await press('guide-chapter-app-chat')
    expect(target()).toBe('assistant')
    expect(guide.chatPanel).toBeNull()
    wrapper.getComponent(Spotlight).vm.$emit('touch')
    await flushPromises()
    expect(target()).toBe('chat-input')
    expect(guide.chatPanel).toBe('chat')
    expect(wrapper.text()).toContain(vi_.apc_ask_order)
    await press('guide-next')
    expect(target()).toBe('chat-page')
    expect(wrapper.text()).toContain(vi_.guide_chat_page_text)
    await press('guide-next')
    expect(target()).toBe('chat-abilities')
    expect(guide.chatPanel).toBe('abilities')
    expect(wrapper.text()).toContain(vi_.apc_do_draft_order_create)
    chat.abilities.tools = [{ name: 'lookup_order', writes: false }]
    await flushPromises()
    expect(wrapper.text()).toContain(vi_.guide_chat_read_only)
    expect(wrapper.text()).not.toContain(vi_.apc_do_draft_order_create)
    await press('guide-next')
    expect(target()).toBe('chat-history')
    expect(guide.chatPanel).toBe('chat')
    await press('guide-back')
    expect(guide.chatPanel).toBe('abilities')
    await press('guide-next')
    await press('guide-next')
    if (role !== 'member') { // who may see the suggestions of the day hears of them; here there are none yet
      expect(target()).toBe('chat-suggestions')
      expect(wrapper.text()).toContain(vi_.guide_chat_suggestions_text)
      await press('guide-next')
    }
    expect(guide.view).toBe('closed')
    expect(guide.chatPanel).toBeNull()
    expect(chat.isOpen).toBe(false)
    expect(chat.view).toBe('history')
    expect(chat.draft).toBe('Đang soạn')
    expect(router.currentRoute.value.fullPath).toBe('/c1')
    expect(JSON.parse(localStorage.getItem('cqa_guide_done:u1')!)).toEqual(['app-chat'])
  })

  it('adds Telegram and the second brain for those the server gives them to', async () => {
    const { auth, wrapper, press, target } = await open(true, { app_chat_telegram: 'rw' })
    const chat = useAppChatStore()
    chat.abilities = { ready: true, problem: '', max_text: 4000, telegram: true, tools: [{ name: 'second_brain_draft', writes: true }] }
    await press('guide-chapter-app-chat')
    expect(wrapper.get('[data-testid="guide-progress"]').text()).toContain('1/7')
    for (let step = 0; step < 5; step++) await press('guide-next')
    expect(target()).toBe('chat-menu')
    expect(wrapper.text()).toContain(vi_.apc_tg)
    expect(wrapper.find('img[src*="telegram-logo"]').exists()).toBe(true)
    await press('guide-next')
    expect(target()).toBe('chat-input')
    expect(wrapper.text()).toContain(vi_.apc_do_second_brain_draft)
    // The bot stays linked when the right is taken away: no longer something to teach.
    auth.tenantPerms = { role: 'member', permissions: {} }
    await flushPromises()
    expect(wrapper.find('[data-testid="guide-home"]').exists()).toBe(true)
    await press('guide-chapter-app-chat')
    expect(wrapper.get('[data-testid="guide-progress"]').text()).toContain('1/6')
  })

  it('shows the microphone only where the server writes speech down', async () => {
    const { wrapper, press, target } = await open(true)
    const chat = useAppChatStore()
    chat.abilities = { ready: true, problem: '', max_text: 4000, voice: 120, tools: [] }
    await press('guide-chapter-app-chat')
    expect(wrapper.get('[data-testid="guide-progress"]').text()).toContain('1/6')
    for (let step = 0; step < 5; step++) await press('guide-next')
    expect(target()).toBe('chat-voice')
    expect(wrapper.text()).toContain(vi_.guide_chat_voice_text)
    chat.abilities = { ...chat.abilities, voice: 0 }
    await flushPromises()
    expect(wrapper.text()).not.toContain(vi_.guide_chat_voice_text)
  })

  it('does not advertise unavailable tools or ask to change an earlier message', async () => {
    const { wrapper, press, guide } = await open(true)
    const chat = useAppChatStore()
    await press('guide-chapter-app-chat')
    await press('guide-next')
    expect(wrapper.text()).toContain(vi_.apc_abilities)
    chat.abilities = { ready: false, problem: 'ai_not_configured', max_text: 4000, tools: [] }
    await flushPromises()
    expect(wrapper.text()).toContain(vi_.guide_chat_unavailable)
    chat.abilities.ready = true
    await flushPromises()
    expect(wrapper.text()).toContain(vi_.guide_chat_example)
    chat.editing = { id: 'a', page: '', text: 'Câu cũ', files: [], mentions: [], keep: [] }
    await press('guide-next')
    expect(wrapper.text()).toContain(vi_.guide_chat_editing)
    chat.editing = null
    await flushPromises()
    expect(wrapper.text()).toContain(vi_.guide_chat_no_page)
    await press('guide-next')
    expect(wrapper.text()).toContain(vi_.guide_chat_no_tools)
    await press('guide-contents')
    expect(guide.chatPanel).toBeNull()
    await press('guide-begin')
    expect(guide.chatPanel).toBeNull()
  })

  it('hands the chat to the person and resumes at the same control', async () => {
    const { wrapper, press, guide, target } = await open(true)
    const chat = useAppChatStore()
    const openPanel = vi.spyOn(chat, 'open').mockImplementation(() => { chat.isOpen = true })
    await press('guide-chapter-app-chat')
    await press('guide-next')
    wrapper.getComponent(Spotlight).vm.$emit('touch')
    await flushPromises()
    expect(openPanel).toHaveBeenCalledOnce()
    expect(guide.view).toBe('paused')
    expect(guide.chatPanel).toBeNull()
    chat.draft = 'Giữ bản nháp'
    await press('guide-resume')
    expect(target()).toBe('chat-input')
    await press('guide-close')
    expect(guide.chatPanel).toBeNull()
    expect(chat.draft).toBe('Giữ bản nháp')
    expect(chat.isOpen).toBe(true)
  })

  it('counts as seen when closed at the start, with a word on where to find it', async () => {
    const { guide, wrapper, press } = await open(false)
    await press('guide-later')
    expect(guide.view).toBe('closed')
    expect(wrapper.emitted('later')).toHaveLength(1)
    expect(api.put).toHaveBeenCalledTimes(1)
  })

  it('can be opened again without asking the server or repeating the hint', async () => {
    const { wrapper, press } = await open(true)
    expect(wrapper.find('[data-testid="guide-later"]').exists()).toBe(false)
    await press('guide-home-close')
    expect(wrapper.emitted('later')).toBeUndefined()
    expect(api.put).not.toHaveBeenCalled()
  })

  it('folds away when the person takes over, and comes back to the same step', async () => {
    const { guide, router, wrapper, press, key, target } = await open(true)
    await press('guide-chapter-chat-memory')
    expect(target()).toBe('cases')

    await key('Escape')
    expect(guide.view).toBe('paused')
    await press('guide-resume')
    expect(target()).toBe('cases')

    wrapper.getComponent(Spotlight).vm.$emit('touch')
    await flushPromises()
    expect(guide.view).toBe('paused')
    await router.push('/c1/messages')
    await press('guide-resume')
    expect(router.currentRoute.value.fullPath).toBe('/c1/chat-memory?tab=cases')

    // The page moved to another tab without saying so in the address.
    await key('Escape')
    const asked: unknown[] = []
    const stop = router.afterEach(to => { asked.push(to.query.tab) })
    await press('guide-resume')
    stop()
    expect(asked).toEqual([undefined, 'cases'])
    expect(guide.view).toBe('tour')

    // Another tab of the same page is elsewhere too.
    await router.push('/c1/chat-memory?tab=internal-work')
    await flushPromises()
    expect(guide.view).toBe('paused')
  })

  it('moves with the arrow keys and ticks the chapters that were finished', async () => {
    const { wrapper, press, key, target } = await open(true)
    await press('guide-chapter-messages')
    expect(target()).toBe('messages')
    await key('ArrowRight')
    expect(target()).toBe('messages-work')
    await key('ArrowRight')
    expect(target()).toBe('cases')
    await key('ArrowLeft')
    expect(target()).toBe('messages-work')
    await press('guide-contents')
    expect(wrapper.get('[data-testid="guide-chapter-messages"]').html()).toContain('Đã xem')
    expect(wrapper.get('[data-testid="guide-chapter-agent-memory"]').html()).not.toContain('Đã xem')
  })
})
