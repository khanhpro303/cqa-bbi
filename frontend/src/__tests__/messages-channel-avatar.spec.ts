// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent, h, nextTick, ref } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import Messages from '../views/Messages.vue'
import ChatAttachmentLink from '../components/ChatAttachmentLink.vue'
import type { Channel } from '../stores/channels'
import type { Conversation, Message } from '../stores/conversations'

const mocks = vi.hoisted(() => ({
  get: vi.fn(),
  replace: vi.fn(),
  push: vi.fn(),
  canView: vi.fn(),
  canEdit: vi.fn(),
}))
const routeQuery = ref<Record<string, string>>({})
const display = { mdAndUp: ref(true) }

vi.mock('../composables/useTenantEvents', async original => ({ ...await original<object>(), useTenantEvents: () => ({ connected: ref(false) }) }))
vi.mock('../api', () => ({
  default: {
    get: mocks.get,
    post: vi.fn().mockResolvedValue({ data: {} }),
  },
}))
vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { tenantId: 'tenant-1' }, get query() { return routeQuery.value } }),
  useRouter: () => ({ replace: mocks.replace, push: mocks.push }),
}))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string) => key, te: () => true, locale: ref('vi') }),
}))
vi.mock('vuetify', () => ({
  useDisplay: () => display,
  useLayout: () => ({ mainRect: ref({ top: 0 }) }),
}))
vi.mock('../stores/auth', () => ({
  useAuthStore: () => ({ user: { id: 'u1', name: 'Vy' }, canView: mocks.canView, canEdit: mocks.canEdit }),
}))
vi.mock('../components/MessengerJourneyPanel.vue', () => ({
  default: defineComponent({ setup: () => () => null }),
}))

// Shows what opens the menu, not the menu.
const MenuStub = defineComponent({ setup: (_, { slots }) => () => slots.activator?.({ props: {} }) })

const Container = defineComponent({
  setup: (_, { slots, attrs }) => () => h('div', attrs, slots.default?.()),
})

const VAvatarStub = defineComponent({
  name: 'VAvatar',
  props: ['size', 'color', 'rounded'],
  setup: (props, { slots, attrs }) => () =>
    h('div', { ...attrs, class: ['v-avatar-stub', attrs.class], 'data-size': props.size, 'data-color': props.color }, slots.default?.()),
})

const VImgStub = defineComponent({
  name: 'VImg',
  props: ['src', 'alt', 'cover', 'eager'],
  emits: ['error'],
  setup: (props, { slots }) => () =>
    h('div', { class: 'v-img-stub', 'data-src': props.src, 'data-alt': props.alt }, [
      h('img', { src: props.src, alt: props.alt }),
      slots.placeholder ? h('div', { class: 'v-img-placeholder-stub' }, slots.placeholder()) : null,
    ]),
})

const VIconStub = defineComponent({
  name: 'VIcon',
  props: ['color', 'size', 'icon'],
  setup: (props, { slots, attrs }) => () =>
    h(
      'span',
      { ...attrs, class: ['v-icon-stub', attrs.class], 'data-color': props.color, 'data-size': props.size },
      props.icon || slots.default?.(),
    ),
})

const VListItemStub = defineComponent({
  name: 'VListItem',
  emits: ['click'],
  setup: (_, { slots, attrs, emit }) => () =>
    h('div', { ...attrs, class: ['v-list-item-stub', attrs.class], onClick: () => emit('click') }, [
      slots.prepend ? h('div', { class: 'list-item-prepend' }, slots.prepend()) : null,
      slots.default?.(),
    ]),
})

const VCardTitleStub = defineComponent({
  name: 'VCardTitle',
  setup: (_, { slots, attrs }) => () => h('div', { ...attrs, class: ['v-card-title-stub', attrs.class] }, slots.default?.()),
})

const HiddenStub = defineComponent({ setup: () => () => null })
const ButtonStub = defineComponent({
  setup: (_, { attrs, slots }) => () => h('button', attrs, slots.default?.()),
})

function mountMessages(channels: Channel[], conversations: Conversation[], messages: Message[] = [], workMessageIds?: string[]) {
  const pinia = createPinia()
  setActivePinia(pinia)

  mocks.get.mockImplementation((url: string) => {
    if (url === '/tenants/tenant-1/channels') {
      return Promise.resolve({ data: channels })
    }
    if (url === '/tenants/tenant-1/conversations') {
      return Promise.resolve({ data: { data: conversations, total: conversations.length } })
    }
    if (url === '/tenants/tenant-1/conversations/evaluated') {
      return Promise.resolve({ data: {} })
    }
    if (url.endsWith('/messages')) {
      return Promise.resolve({
        data: {
          conversation: { id: conversations[0]?.id || 'conv-1', customer_name: 'Khách hàng', message_count: 1 },
          messages,
          work_message_ids: workMessageIds,
        },
      })
    }
    if (url.endsWith('/evaluations')) {
      return Promise.resolve({ data: null })
    }
    if (url.endsWith('/threads')) {
      return Promise.resolve({ data: { threads: [] } })
    }
    if (url.endsWith('/app-chat')) {
      return Promise.resolve({ data: { ready: false, problem: 'off', max_text: 4000, tools: [] } })
    }
    if (url.endsWith('/app-chat/agents')) {
      return Promise.resolve({ data: { agents: [] } })
    }
    return Promise.resolve({ data: {} })
  })

  return mount(Messages, {
    global: {
      plugins: [pinia],
      mocks: { $t: (key: string) => key },
      stubs: {
        VRow: Container,
        VCol: Container,
        VCard: Container,
        VCardText: Container,
        VCardTitle: VCardTitleStub,
        VCardActions: HiddenStub,
        VList: Container,
        VListItem: VListItemStub,
        VListItemTitle: Container,
        VListItemSubtitle: Container,
        VAvatar: VAvatarStub,
        VImg: VImgStub,
        VIcon: VIconStub,
        VChip: Container,
        VSelect: HiddenStub,
        VTextField: HiddenStub,
        VBtn: ButtonStub,
        VDivider: HiddenStub,
        VExpandTransition: Container,
        VSpacer: HiddenStub,
        VDialog: HiddenStub,
        VMenu: MenuStub,
        VTabs: HiddenStub,
        VTab: HiddenStub,
        VProgressCircular: HiddenStub,
        VPagination: HiddenStub,
        VSnackbar: HiddenStub,
      },
    },
  })
}

describe('Messages channel placeholders and avatars', () => {
  beforeEach(() => {
    Object.values(mocks).forEach((mock) => mock.mockReset())
    mocks.canView.mockReturnValue(true)
    mocks.canEdit.mockReturnValue(true)
    routeQuery.value = {}
    display.mdAndUp.value = true
  })

  it('opens the conversations of staff who may not see the channel list', async () => {
    mocks.canView.mockImplementation((resource: string) => resource !== 'channels')
    const wrapper = mountMessages([], [])
    await flushPromises()
    const asked = mocks.get.mock.calls.map(([url]) => url)
    expect(asked).toContain('/tenants/tenant-1/conversations')
    expect(asked).not.toContain('/tenants/tenant-1/channels')
    wrapper.unmount()
  })

  it('filters by the kind of channel and says when nothing matches', async () => {
    const wrapper = mountMessages([], [])
    await flushPromises()
    expect(wrapper.text()).toContain('msg_empty_desc')
    expect(wrapper.text()).toContain('go_to_channels')
    const kinds = wrapper.findAll('.inbox-kind')
    expect(kinds.map(kind => kind.get('.inbox-kind__name').text())).toEqual(['Messenger', 'channel_zalo', 'channel_personal_zalo', 'channel_instagram', 'channel_shopee', 'channel_tiktok'])
    // Not connected: it leads to where that is done.
    await wrapper.get('[data-testid="source-shopee"]').trigger('click')
    expect(mocks.push).toHaveBeenCalledWith('/tenant-1/channels')
    await kinds[1]!.trigger('click')
    await flushPromises()
    expect(kinds[1]!.attributes('aria-pressed')).toBe('true')
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/tenant-1/conversations', { params: { per_page: 30, channel_type: 'zalo_oa' } })
    expect(wrapper.text()).toContain('msg_empty_filtered')
    expect(wrapper.text()).not.toContain('go_to_channels')
    // Pressed again, it lets go.
    await kinds[1]!.trigger('click')
    await flushPromises()
    expect(kinds[1]!.attributes('aria-pressed')).toBe('false')
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/tenant-1/conversations', { params: { per_page: 30 } })
    wrapper.unmount()
  })

  it('goes between the kinds of Zalo groups, once there are groups', async () => {
    const none = mountMessages([], [])
    await flushPromises()
    expect(none.find('.inbox-groups').exists()).toBe(false)
    none.unmount()

    const wrapper = mountMessages([], [])
    const answer = mocks.get.getMockImplementation()!
    mocks.get.mockImplementation((url: string) => url.endsWith('/conversations')
      ? Promise.resolve({ data: { data: [], total: 0, counts: { unread: 0, waiting: 0 }, group_unread: { internal: 2, crm: 0, other: 120 } } })
      : answer(url))
    await flushPromises()
    await wrapper.findAll('.inbox-kind')[0]!.trigger('click') // Messenger
    await flushPromises()
    const tabs = wrapper.findAll('.inbox-groups button')
    expect(tabs.map(tab => tab.text())).toEqual(['msg_group_all', 'msg_group_internal2', 'msg_group_crm', 'msg_group_other99+'])

    // Messenger has no groups: choosing one lets go of it.
    await tabs[1]!.trigger('click')
    await flushPromises()
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/tenant-1/conversations', { params: { per_page: 30, group: 'internal' } })
    expect(wrapper.findAll('.inbox-kind').map(kind => kind.get('.inbox-kind__name').text())).toEqual(['channel_zalo', 'channel_personal_zalo'])
    expect(wrapper.text()).toContain('msg_empty_internal')
    await wrapper.get('[data-testid="inbox-group-all"]').trigger('click')
    await flushPromises()
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/tenant-1/conversations', { params: { per_page: 30 } })
    wrapper.unmount()
  })

  it('offers what the person may do: export with edit rights, the channel page with channel rights', async () => {
    mocks.canEdit.mockReturnValue(false)
    mocks.canView.mockImplementation((resource: string) => resource !== 'channels')
    const wrapper = mountMessages([], [])
    await flushPromises()
    expect(mocks.canEdit).toHaveBeenCalledWith('messages')
    expect(wrapper.find('[data-testid="messages-export"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('go_to_channels')
    wrapper.unmount()
  })

  it('opens the folded filters and counts them when a link comes with a channel', async () => {
    routeQuery.value = { channel_id: 'ch-oa' }
    const wrapper = mountMessages([], [])
    await flushPromises()
    const toggle = wrapper.get('[data-testid="messages-filter-toggle"]')
    expect(toggle.attributes('aria-expanded')).toBe('true')
    expect(toggle.attributes('aria-label')).toBe('filter (1)')
    expect(mocks.get).toHaveBeenCalledWith('/tenants/tenant-1/conversations', { params: { per_page: 30, channel_id: 'ch-oa' } })
    wrapper.unmount()
  })

  it('focuses the newest work message and steps through related messages only', async () => {
    routeQuery.value = { conv: 'conv-1', tab: 'messages', work: 'work-1' }
    const scroll = vi.spyOn(HTMLElement.prototype, 'scrollTo')
    const messages: Message[] = ['first', 'unrelated', 'updated', 'latest'].map((id, index) => ({
      id, sender_type: 'customer', sender_name: 'Khách', content: id,
      content_type: 'text', attachments: '[]', sent_at: `2026-12-05T01:0${index}:00Z`,
    }))
    const wrapper = mountMessages([], [], messages, ['first', 'updated', 'latest'])
    try {
      await flushPromises()
      expect(mocks.get).toHaveBeenCalledWith('/tenants/tenant-1/conversations/conv-1/messages', {
        params: { limit: 50, work_id: 'work-1' }, signal: expect.any(AbortSignal),
      })
      const focused = () => wrapper.get('[aria-current="true"][data-message-id]').attributes('data-message-id')
      const older = wrapper.get('button[aria-label="msg_work_source_older"]')
      const newer = wrapper.get('button[aria-label="msg_work_source_newer"]')
      expect(focused()).toBe('latest')
      expect(scroll).toHaveBeenCalledWith(expect.objectContaining({ behavior: 'instant' }))
      expect(newer.attributes()).toHaveProperty('disabled')

      await older.trigger('click')
      expect(focused()).toBe('updated')
      await older.trigger('click')
      expect(focused()).toBe('first')
      expect(older.attributes()).toHaveProperty('disabled')
      await newer.trigger('click')
      expect(focused()).toBe('updated')

      await wrapper.get('button[aria-label="msg_close_conversation"]').trigger('click')
      expect(mocks.replace).toHaveBeenCalledWith({ query: {} })
      expect(wrapper.find('.messages-work-navigation').exists()).toBe(false)
    } finally {
      scroll.mockRestore()
      wrapper.unmount()
    }
  })

  it('keeps the transcript usable when the source message was not archived', async () => {
    routeQuery.value = { conv: 'conv-1', work: 'old-work' }
    const wrapper = mountMessages([], [], [{
      id: 'unrelated', sender_type: 'customer', sender_name: 'Khách', content: 'Một tin khác',
      content_type: 'text', attachments: '[]', sent_at: '2026-12-05T01:00:00Z',
    }], [])
    await flushPromises()
    expect(wrapper.get('.messages-work-navigation').text()).toContain('msg_work_sources_unavailable')
    expect(wrapper.get('[data-message-id="unrelated"]').text()).toContain('Một tin khác')
    expect(wrapper.find('.message-row--work-focused').exists()).toBe(false)
    wrapper.unmount()
  })

  it('puts the cursor in the reply box when a conversation is opened with the mouse', async () => {
    const wrapper = mountMessages([], [{ id: 'conv-1', customer_name: 'Khách', channel_id: 'ch', channel_name: 'OA', channel_type: 'zalo_oa', last_message_at: '2026-12-05T01:00:00Z', message_count: 1 } as unknown as Conversation])
    document.body.append(wrapper.element.parentElement ?? wrapper.element)
    await flushPromises()
    await wrapper.get('.inbox-row').trigger('click', { detail: 1 })
    await flushPromises()
    expect(document.activeElement).toBe(wrapper.get('[data-testid="reply-input"]').element)
    wrapper.unmount()
  })

  it('is one screen on a phone while a conversation is open, and part of the page otherwise', async () => {
    // `is-screen` is what DefaultLayout looks for to put the notices of the page away.
    const list = mountMessages([], [])
    await flushPromises()
    expect(list.get('.messages-page').classes()).not.toContain('is-screen')
    list.unmount()

    routeQuery.value = { conv: 'conv-1' }
    const wide = mountMessages([], [])
    await flushPromises()
    expect(wide.get('.messages-page').classes()).not.toContain('is-screen')
    wide.unmount()

    display.mdAndUp.value = false
    const phone = mountMessages([], [])
    await flushPromises()
    expect(phone.get('.messages-page').classes()).toContain('is-screen')
    await phone.get('.messages-detail-header > button').trigger('click')
    expect(phone.get('.messages-page').classes()).not.toContain('is-screen')
    phone.unmount()
  })

  it('renders channel avatars in conversation rows and detail headers', async () => {
    const facebookAvatarUrl = 'https://scontent.example.fbcdn.net/fanpage.jpg'
    const channels: Channel[] = [
      {
        id: 'ch-oa',
        tenant_id: 'tenant-1',
        channel_type: 'zalo_oa',
        name: 'Zalo OA BBI',
        external_id: 'oa-1',
        is_active: true,
        supports_auto_reply: true,
        auto_reply_enabled: true,
        metadata: '{}',
        last_sync_at: null,
        last_sync_status: '',
        conversation_count: 1,
        created_at: '2026-11-26T00:00:00Z',
      },
      {
        id: 'ch-pz',
        tenant_id: 'tenant-1',
        channel_type: 'personal_zalo_import',
        name: 'Zalo Cá Nhân Khải',
        external_id: 'pz-1',
        avatar_url: 'https://s120-ava-talk.zadn.vn/personal.jpg',
        is_active: true,
        supports_auto_reply: true,
        auto_reply_enabled: true,
        metadata: '{}',
        last_sync_at: null,
        last_sync_status: '',
        conversation_count: 1,
        created_at: '2026-11-26T00:00:00Z',
      },
      {
        id: 'ch-fb',
        tenant_id: 'tenant-1',
        channel_type: 'facebook',
        name: 'Fanpage BBI',
        external_id: 'fb-1',
        avatar_url: facebookAvatarUrl,
        is_active: true,
        supports_auto_reply: false,
        auto_reply_enabled: false,
        metadata: '{}',
        last_sync_at: null,
        last_sync_status: '',
        conversation_count: 1,
        created_at: '2026-11-26T00:00:00Z',
      },
    ]

    const conversations: Conversation[] = [
      {
        id: 'conv-oa',
        channel_id: 'ch-oa',
        channel_name: 'Zalo OA BBI',
        channel_type: 'zalo_oa',
        customer_name: 'Khách OA',
        last_message_at: '2026-11-27T08:00:00Z',
        message_count: 3,
        created_at: '2026-11-27T08:00:00Z',
      },
      {
        id: 'conv-pz',
        channel_id: 'ch-pz',
        channel_name: 'Zalo Cá Nhân Khải',
        channel_type: 'personal_zalo_import',
        customer_name: 'Khách Cá Nhân',
        last_message_at: '2026-11-27T08:00:00Z',
        message_count: 2,
        created_at: '2026-11-27T08:00:00Z',
      },
      {
        id: 'conv-fb',
        channel_id: 'ch-fb',
        channel_name: 'Fanpage BBI',
        channel_type: 'facebook',
        customer_name: 'Khách FB',
        last_message_at: '2026-11-27T08:00:00Z',
        message_count: 1,
        created_at: '2026-11-27T08:00:00Z',
      },
    ]

    const wrapper = mountMessages(channels, conversations)
    await flushPromises()

    const items = wrapper.findAll('[data-testid="inbox-row"]')
    expect(items).toHaveLength(3)

    // 1. Zalo OA uses official Zalo logo instead of chat icon
    const oaImg = items[0]!.find('.inbox-face').getComponent(VImgStub)
    expect(oaImg.props('src')).toBe('/assets/brand/zalo-logo.svg')
    expect(items[0]!.find('.inbox-face').findAll('.v-icon-stub')).toHaveLength(0)

    // 2. Personal Zalo uses the linked channel avatar
    const pzImg = items[1]!.find('.inbox-face').getComponent(VImgStub)
    expect(pzImg.props('src')).toBe('https://s120-ava-talk.zadn.vn/personal.jpg')

    const facebookAvatar = items[2]!.find('.inbox-face')
    const fbImg = facebookAvatar.getComponent(VImgStub)
    expect(fbImg.props('src')).toBe(facebookAvatarUrl)
    expect(fbImg.props('alt')).toBe('Fanpage BBI')

    // Selecting Zalo OA conversation shows Zalo logo in detail header
    await items[0]!.trigger('click')
    await flushPromises()
    expect(wrapper.get('.messages-detail-card').attributes('data-platform')).toBe('zalo')
    const headerTitle = wrapper.find('.conversation-face')
    expect(headerTitle.getComponent(VImgStub).props('src')).toBe('/assets/brand/zalo-logo.svg')

    // Selecting Personal Zalo conversation shows personal avatar in detail header
    await items[1]!.trigger('click')
    await flushPromises()
    await nextTick()
    expect(wrapper.get('.messages-detail-card').attributes('data-platform')).toBe('zalo')
    expect(wrapper.find('.conversation-face').getComponent(VImgStub).props('src')).toBe('https://s120-ava-talk.zadn.vn/personal.jpg')

    await items[2]!.trigger('click')
    await flushPromises()
    expect(wrapper.get('.messages-detail-card').attributes('data-platform')).toBe('messenger')
    expect(wrapper.find('.conversation-face').getComponent(VImgStub).props('src')).toBe(facebookAvatarUrl)

    fbImg.vm.$emit('error')
    await nextTick()
    expect(facebookAvatar.getComponent(VImgStub).props('src')).toBe('/assets/brand/messenger-logo.svg')

    wrapper.unmount()
  })

  it('groups consecutive messages by sender and separates days in the thread', async () => {
    const sentAt = '2026-11-27T08:00:00Z'
    const messages: Message[] = [
      { id: '1', sender_type: 'customer', sender_name: 'Khách hàng', content: 'Xin chào', content_type: 'text', attachments: '[]', sent_at: sentAt },
      { id: '2', sender_type: 'customer', sender_name: 'Khách hàng', content: 'Còn hàng không?', content_type: 'text', attachments: '[]', sent_at: '2026-11-27T08:01:00Z' },
      { id: '3', sender_type: 'agent', sender_name: 'BBI', content: 'Còn hàng ạ', content_type: 'text', attachments: '[]', sent_at: '2026-11-27T08:02:00Z' },
      { id: '4', sender_type: 'agent', sender_name: 'BBI', content: 'Bạn cần thêm thông tin không?', content_type: 'text', attachments: '[]', sent_at: '2026-11-28T08:00:00Z' },
    ]
    const wrapper = mountMessages([], [{
      id: 'conv-1',
      channel_id: 'ch-fb',
      channel_name: 'BBI',
      channel_type: 'facebook',
      customer_name: 'Khách hàng',
      last_message_at: messages[3]!.sent_at,
      message_count: messages.length,
      created_at: sentAt,
    }], messages)

    await flushPromises()
    await wrapper.get('[data-testid="inbox-row"]').trigger('click')
    await flushPromises()

    const thread = wrapper.get('[role="log"][aria-label="Khách hàng"]')
    expect(thread.attributes('tabindex')).toBe('0')
    expect(thread.findAll('.messages-thread-date')).toHaveLength(2)
    expect(thread.findAll('.message-sender').map(sender => sender.text())).toEqual(['Khách hàng', 'BBI', 'BBI'])
    expect(thread.findAll('.message-row--outgoing')).toHaveLength(2)
    expect(thread.findAll('time').map(time => time.attributes('datetime'))).toEqual(messages.map(message => message.sent_at))
    wrapper.unmount()
  })

  it('renders Zalo staff photos once per group and falls back to initials when unavailable', async () => {
    const sentAt = '2026-11-27T08:00:00Z'
    const staffAvatar = 'https://example.invalid/staff.png'
    const outgoingAvatar = 'https://example.invalid/outgoing.png'
    const message = { sender_name: 'Khách Hàng', content: 'Tin nhắn', content_type: 'text', attachments: '[]', sent_at: sentAt }
    const wrapper = mountMessages([], [{
      id: 'conv-1',
      channel_id: 'ch-pz',
      channel_name: 'BBI',
      channel_type: 'personal_zalo_import',
      customer_name: 'Nhóm Zalo',
      last_message_at: sentAt,
      message_count: 4,
      created_at: sentAt,
    }], [
      { ...message, id: '1', sender_type: 'customer', sender_avatar_url: staffAvatar },
      { ...message, id: '2', sender_type: 'customer', sender_avatar_url: staffAvatar },
      { ...message, id: '3', sender_type: 'customer' },
      { ...message, id: '4', sender_type: 'agent', sender_name: 'BBI', sender_avatar_url: outgoingAvatar },
    ])

    await flushPromises()
    await wrapper.get('[data-testid="inbox-row"]').trigger('click')
    await flushPromises()

    // As in Zalo, the photo stands at the first message of a group.
    const rows = wrapper.findAll('.message-row')
    expect(rows[1]!.find('.message-avatar img').exists()).toBe(false)
    const photo = rows[0]!.get('.message-avatar img')
    expect(photo.attributes('src')).toBe(staffAvatar)
    expect(photo.attributes('referrerpolicy')).toBe('no-referrer')
    expect(rows[2]!.get('.message-avatar').text()).toBe('KH')
    expect(rows[3]!.get('.message-avatar img').attributes('src')).toBe(outgoingAvatar)
    await photo.trigger('error')
    expect(rows[0]!.get('.message-avatar').text()).toBe('KH')
    wrapper.unmount()
  })

  it('keeps the latest message visible on resize until the viewer scrolls up', async () => {
    let onResize: () => void = () => {}
    vi.stubGlobal('ResizeObserver', class {
      constructor(callback: () => void) { onResize = callback }
      observe() {}
      disconnect() {}
    })
    const sentAt = '2026-11-27T08:00:00Z'
    const wrapper = mountMessages([], [{
      id: 'conv-1',
      channel_id: 'ch-fb',
      channel_name: 'BBI',
      channel_type: 'facebook',
      customer_name: 'Khách hàng',
      last_message_at: sentAt,
      message_count: 1,
      created_at: sentAt,
    }], [{ id: '1', sender_type: 'customer', sender_name: 'Khách hàng', content: 'Xin chào', content_type: 'text', attachments: '[]', sent_at: sentAt }])

    try {
      await flushPromises()
      await wrapper.get('[data-testid="inbox-row"]').trigger('click')
      await flushPromises()

      const thread = wrapper.get<HTMLElement>('.messages-thread')
      let viewportHeight = 100
      let scrollTop = 0
      Object.defineProperties(thread.element, {
        clientHeight: { get: () => viewportHeight },
        scrollHeight: { value: 500 },
        scrollTop: {
          get: () => scrollTop,
          set: (value: number) => { scrollTop = Math.min(value, 500 - viewportHeight) },
        },
      })
      onResize()
      expect(scrollTop).toBe(400)

      viewportHeight = 60
      thread.element.scrollTop = 415
      await thread.trigger('scroll')
      onResize()
      expect(scrollTop).toBe(440)

      thread.element.scrollTop = 80
      await thread.trigger('scroll')
      viewportHeight = 100
      onResize()
      expect(scrollTop).toBe(80)
    } finally {
      wrapper.unmount()
      vi.unstubAllGlobals()
    }
  })

  it('renders the saved photo and downloads a stored file without a preview by its original name', async () => {
    const photo = new Blob(['photo'], { type: 'image/jpeg' })
    const file = new Blob(['file'])
    const fetch = vi.fn().mockResolvedValue({ ok: true, blob: async () => photo })
    vi.stubGlobal('fetch', fetch)
    vi.stubGlobal('localStorage', { getItem: () => 'test-token' })
    const toObjectURL = vi.spyOn(URL, 'createObjectURL')
      .mockImplementation(blob => blob === photo ? 'blob:stored-photo' : 'blob:stored-file')
    const downloads: string[] = []
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      downloads.push(this.download)
    })
    const sentAt = '2026-11-27T08:00:00Z'
    const originalImageUrl = 'https://photo-stal-33.zdn.vn/gr/jpg/example.jpg'
    const localImagePath = 'tenant-1/conv-1/personal-zalo/photo.jpg'
    const fileName = 'Báo giá.rar'
    const wrapper = mountMessages([], [{
      id: 'conv-1',
      channel_id: 'ch-pz',
      channel_name: 'Personal Zalo',
      channel_type: 'personal_zalo_import',
      customer_name: 'Khách hàng',
      last_message_at: sentAt,
      message_count: 2,
      created_at: sentAt,
    }], [{
      id: 'photo',
      sender_type: 'customer',
      sender_name: 'Khách hàng',
      content_type: 'image',
      content: JSON.stringify({ href: originalImageUrl, title: 'Ảnh mẫu' }),
      attachments: JSON.stringify([{ type: 'image', local_path: localImagePath }]),
      sent_at: sentAt,
    }, {
      id: 'file',
      sender_type: 'customer',
      sender_name: 'Khách hàng',
      content_type: 'file',
      content: JSON.stringify({ href: 'https://file.zadn.vn/original', title: fileName }),
      attachments: JSON.stringify([{ type: 'file', local_path: 'tenant-1/conv-1/personal-zalo/report #1.bin', name: fileName }]),
      sent_at: sentAt,
    }])
    try {
      await flushPromises()
      await wrapper.get('[data-testid="inbox-row"]').trigger('click')
      await flushPromises()

      expect(fetch).toHaveBeenCalledExactlyOnceWith('/api/v1/files/' + localImagePath, {
        headers: { Authorization: 'Bearer test-token' },
      })
      expect(wrapper.find('img[src="blob:stored-photo"]').exists()).toBe(true)
      expect(wrapper.text()).toContain('Ảnh mẫu')
      expect(wrapper.text()).not.toContain(originalImageUrl)
      expect(wrapper.text()).not.toContain('https://file.zadn.vn/original')

      mocks.get.mockResolvedValueOnce({ data: file })
      await wrapper.getComponent(ChatAttachmentLink).get('[tag="button"]').trigger('click')
      await flushPromises()

      expect(mocks.get).toHaveBeenCalledWith('/files/tenant-1/conv-1/personal-zalo/report%20%231.bin', { responseType: 'blob' })
      expect(downloads).toEqual([fileName])
    } finally {
      wrapper.unmount()
      toObjectURL.mockRestore()
      click.mockRestore()
      vi.unstubAllGlobals()
    }
  })

  it('shows a filename without a link when the attachment URL is unsafe', async () => {
    const wrapper = mount(ChatAttachmentLink, {
      props: { fileName: 'Báo giá.pdf', externalUrl: 'javascript:void(0)' },
      global: { stubs: { VChip: Container, VIcon: Container } },
    })
    expect(wrapper.text()).toContain('Báo giá.pdf')
    expect(wrapper.find('[href]').exists()).toBe(false)
    await wrapper.setProps({ externalUrl: 'https://file.zadn.vn/invoice.pdf' })
    expect(wrapper.get('[href]').attributes('href')).toBe('https://file.zadn.vn/invoice.pdf')
    wrapper.unmount()
  })

  it.each([
    { channelType: 'personal_zalo_import', logo: '/assets/brand/zalo-logo.svg' },
    { channelType: 'facebook', logo: '/assets/brand/messenger-logo.svg' },
  ])('falls back to the logo of the app for $channelType when avatar_url is missing', async ({ channelType, logo }) => {
    const channels: Channel[] = [
      {
        id: 'ch-no-avatar',
        tenant_id: 'tenant-1',
        channel_type: channelType,
        name: 'Kênh BBI',
        external_id: 'ch-2',
        is_active: true,
        supports_auto_reply: true,
        auto_reply_enabled: true,
        metadata: '{}',
        last_sync_at: null,
        last_sync_status: '',
        conversation_count: 1,
        created_at: '2026-11-26T00:00:00Z',
      },
    ]

    const conversations: Conversation[] = [
      {
        id: 'conv-no-avatar',
        channel_id: 'ch-no-avatar',
        channel_name: 'Kênh BBI',
        channel_type: channelType,
        customer_name: 'Khách A',
        last_message_at: '2026-11-27T08:00:00Z',
        message_count: 1,
        created_at: '2026-11-27T08:00:00Z',
      },
    ]

    const wrapper = mountMessages(channels, conversations)
    await flushPromises()

    const prepend = wrapper.find('.inbox-face')
    expect(prepend.getComponent(VImgStub).props('src')).toBe(logo)

    wrapper.unmount()
  })
})
