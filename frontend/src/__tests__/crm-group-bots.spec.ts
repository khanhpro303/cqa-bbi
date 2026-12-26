// @vitest-environment happy-dom
import { flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import CRMGroupDirectory from '../components/crm/CRMGroupDirectory.vue'
import GroupBotChangeDialog from '../components/crm/GroupBotChangeDialog.vue'
import GroupBotConflicts from '../components/crm/GroupBotConflicts.vue'
import GroupBotPicker from '../components/crm/GroupBotPicker.vue'
import { onlyBot, type GroupBot } from '../components/crm/groupBots'
import en from '../i18n/en'
import viMessages from '../i18n/vi'
import { useAuthStore } from '../stores/auth'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
vi.mock('../api', () => ({ default: api }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ locale: 'vi', t: (key: string, params: Record<string, unknown> = {}) =>
  String((viMessages as Record<string, unknown>)[key]).replace(/\{(\w+)\}/g, (_, name) => String(params[name] ?? '')) }) }))

const box = { template: '<div v-bind="$attrs"><slot /></div>' }
const global = {
  stubs: {
    ChannelLabel: { props: ['name'], template: '<span><slot>{{ name }}</slot></span>' },
    RouterLink: RouterLinkStub,
    VIcon: true, VSpacer: true, VTextField: true, VSelect: true,
    VCard: box, VCardTitle: box, VCardText: box, VCardActions: box,
    VDialog: { props: ['modelValue'], template: '<div v-if="modelValue"><slot /></div>' },
    VAlert: { props: ['title', 'type'], template: '<div role="alert">{{ title }}<slot /></div>' },
    VBtn: { props: ['disabled'], emits: ['click'], template: '<button :disabled="disabled" @click="$emit(\'click\')"><slot /></button>' },
  },
}

const bot = (id: string, more: Partial<GroupBot> = {}): GroupBot => ({
  channel_id: id, channel_name: `Bot ${id.toUpperCase()}`, zalo_group_id: `9-${id}`,
  mode: 'chatbot', status: 'ready', can_serve: true, ...more,
})

beforeEach(() => {
  api.get.mockReset()
  api.put.mockReset()
  setActivePinia(createPinia())
  useAuthStore().tenantPerms = { role: 'admin', permissions: {} }
})

describe('Bot in charge of a personal Zalo group', () => {
  it('starts with a bot only when there is no choice', () => {
    expect(onlyBot([bot('a')])).toBe('a')
    expect(onlyBot([bot('a'), bot('b', { status: 'needs_approval', can_serve: false })])).toBe('a')
    expect(onlyBot([bot('a'), bot('b')])).toBe('')
    expect(onlyBot([bot('a'), bot('b', { mode: 'off' })])).toBe('')
  })

  it('has every text in both languages', () => {
    const keys = (messages: object) => Object.keys(messages).filter(key => key.startsWith('crm_bot_'))
    expect(keys(en)).toEqual(keys(viMessages))
  })

  it('says what each choice means and why a bot cannot be chosen', async () => {
    const bots = [bot('a'), bot('b', { mode: 'off' }), bot('c', { status: 'needs_approval', can_serve: false })]
    const wrapper = mount(GroupBotPicker, { props: { modelValue: '', bots, tenantId: 't1', missing: true }, global })
    expect(wrapper.get('[role="alert"]').text()).toContain('chỉ một bot được trả lời')
    expect((wrapper.get('[data-testid="crm-bot-c"]').element as HTMLInputElement).disabled).toBe(true)
    expect(wrapper.text()).toContain('Chưa được duyệt cho nhóm này')
    expect(wrapper.getComponent(RouterLinkStub).props('to')).toEqual({
      name: 'channel-detail', params: { tenantId: 't1', channelId: 'c' }, hash: '#personal-zalo-approvals',
    })

    // The approval screen is for owners and admins only.
    useAuthStore().tenantPerms = { role: 'member', permissions: { crm: 'rw', channels: 'rw' } }
    await flushPromises()
    expect(wrapper.findComponent(RouterLinkStub).exists()).toBe(false)
    expect(wrapper.text()).toContain('nhờ chủ sở hữu hoặc quản trị viên')

    await wrapper.get('[data-testid="crm-bot-b"]').setValue()
    expect(wrapper.emitted('update:modelValue')).toEqual([['b']])
    await wrapper.setProps({ modelValue: 'b' })
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="crm-bot-result"]').text())
      .toBe('Bot B đang tắt trả lời, nên nhóm này chưa có bot nào trả lời. Bot A, Bot C vẫn ở trong nhóm nhưng im lặng.')
  })

  it('shows what stops before handing the group over', async () => {
    api.get.mockResolvedValue({ data: { unknown_staff: ['An'], campaigns: ['Chào hàng'], jobs: [], hidden_jobs: 1, open_orders: 2, open_works: 0, unconfirmed: true } })
    const wrapper = mount(GroupBotChangeDialog, {
      props: { modelValue: true, tenantId: 't1', bots: [bot('a'), bot('b')], group: { id: 'g1', name: 'Đại lý Minh', channel_id: 'a', channel: { name: 'Bot A' } } },
      global,
    })
    const submit = () => wrapper.get('[data-testid="crm-bot-change-submit"]')
    expect((submit().element as HTMLButtonElement).disabled).toBe(true)
    await flushPromises()
    expect(api.get).toHaveBeenCalledWith('/tenants/t1/crm/groups/g1/bot-change', expect.objectContaining({ params: { channel_id: 'b', from_channel_id: 'a' } }))
    expect((wrapper.get('[data-testid="crm-bot-a"]').element as HTMLInputElement).disabled).toBe(true)
    expect(wrapper.text()).toContain('Đang phụ trách')
    expect(wrapper.get('[data-testid="crm-bot-change-effects"]').findAll('li').map(item => item.text())).toEqual([
      'Bot B chưa nhận ra nhân viên: An. Hãy liên kết họ trong Kênh chat của Bot B.',
      'Bot B chưa được xác nhận đây là nhóm chỉ có nhân viên, nên chưa gửi được việc và cảnh báo nội bộ vào nhóm. Hãy chọn và xác nhận nhóm này trong Kênh chat của Bot B.',
      'Chiến dịch gửi qua Bot A sẽ ngừng gửi vào nhóm này: Chào hàng.',
      '1 Tác vụ AI có dùng nhóm này. Hãy nhờ người quản lý Tác vụ AI kiểm tra lại sau khi đổi.',
      '2 giỏ hàng hoặc đơn đang chờ khách xác nhận sẽ bị huỷ.',
    ])

    api.put.mockRejectedValueOnce({ response: { data: { details: 'Nhóm đang nhận cảnh báo.' } } })
    await submit().trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Nhóm đang nhận cảnh báo.')
    expect(wrapper.emitted('changed')).toBeUndefined()

    // The page learns that nobody knows whether B is still in the group.
    await wrapper.setProps({ bots: [bot('a'), bot('b', { status: 'unverified' })] })
    expect((submit().element as HTMLButtonElement).disabled).toBe(true)
    expect((wrapper.get('[data-testid="crm-bot-b"]').element as HTMLInputElement).disabled).toBe(true)
    // B is back. What stops may have changed since, so it is checked again.
    api.get.mockResolvedValue({ data: { unknown_staff: [], campaigns: [], jobs: [], hidden_jobs: 0, open_orders: 3, open_works: 0, unconfirmed: false } })
    await wrapper.setProps({ bots: [bot('a'), bot('b')] })
    expect((submit().element as HTMLButtonElement).disabled).toBe(true)
    await flushPromises()
    expect(wrapper.get('[data-testid="crm-bot-change-effects"]').findAll('li').map(item => item.text()))
      .toEqual(['3 giỏ hàng hoặc đơn đang chờ khách xác nhận sẽ bị huỷ.'])

    // A colleague hands the group to C meanwhile.
    const handed = { id: 'g1', name: 'Đại lý Minh', channel: { name: 'Bot C' } }
    await wrapper.setProps({ bots: [bot('a'), bot('b'), bot('c')], group: { ...handed, channel_id: 'c' } })
    await flushPromises()
    expect(api.get).toHaveBeenLastCalledWith('/tenants/t1/crm/groups/g1/bot-change', expect.objectContaining({ params: { channel_id: 'b', from_channel_id: 'c' } }))
    await wrapper.setProps({ bots: [bot('a'), bot('b')], group: { ...handed, channel_id: 'a', channel: { name: 'Bot A' } } })
    await flushPromises()

    api.put.mockResolvedValueOnce({ data: { channel_id: 'b', channel_name: 'Bot B' } })
    await submit().trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenLastCalledWith('/tenants/t1/crm/groups/g1/bot', { channel_id: 'b', from_channel_id: 'a' })
    expect(wrapper.emitted('changed')).toEqual([['Bot B']])
    expect(wrapper.emitted('update:modelValue')).toEqual([[false]])
  })

  const group = (id: string, channel: string, name = 'Đại lý Minh') => ({
    id, name, channel_id: channel, channel: { name: `Bot ${channel.toUpperCase()}`, channel_type: 'personal_zalo_import' }, zalo_group_id: `9-${id}`,
  })

  it('names the bot in charge and warns when nobody or two bots serve a group', () => {
    const wrapper = mount(CRMGroupDirectory, {
      props: {
        groups: [group('fine', 'a', 'Nhóm 1'), group('left', 'a', 'Nhóm 2'), group('off', 'x', 'Nhóm 3'), group('twice', 'a', 'Nhóm 4'), group('unknown', 'a', 'Nhóm 5')],
        archived: false, loading: false, codesOf: () => [], isPersonal: () => true, memberCounts: {},
        bots: {
          fine: { bots: [bot('a'), bot('b')], duplicates: [] },
          left: { bots: [bot('b'), bot('a', { status: 'left', can_serve: false })], duplicates: [] },
          off: { bots: [bot('b')], duplicates: [] },
          twice: { bots: [bot('a'), bot('b')], duplicates: [{ id: 'other', name: 'Nhóm 4', channel_id: 'b' }] },
        },
      },
      global,
    })
    const text = (id: string) => wrapper.get(`[data-group-id="${id}"] .group-toggle`).text()
    expect(text('fine')).toContain('Bot phụ trách: Bot A')
    expect(text('fine')).toContain('Bot B im lặng')
    expect(wrapper.find('[data-group-id="fine"] .bot-warning').exists()).toBe(false)
    expect(text('left')).toContain('không còn ở trong nhóm')
    expect(text('off')).toContain('đang tắt kênh')
    expect(text('twice')).toContain('hai câu trả lời')
    expect(text('twice')).not.toContain('im lặng')
    expect(wrapper.find('[data-group-id="unknown"] .bot-warning').exists()).toBe(false)
  })

  it('lists a Zalo group linked to two bots once, with a way to keep either bot', async () => {
    const twins = [group('g1', 'a'), group('g2', 'b')]
    const wrapper = mount(GroupBotConflicts, {
      props: {
        groups: [...twins, group('g3', 'a', 'Nhóm khác')], codesOf: () => ['S001'], canArchive: true, busy: null,
        bots: {
          g1: { bots: [], duplicates: [{ id: 'g2', name: 'Đại lý Minh', channel_id: 'b' }] },
          g2: { bots: [], duplicates: [{ id: 'g1', name: 'Đại lý Minh', channel_id: 'a' }] },
          g3: { bots: [], duplicates: [] },
        },
      },
      global,
    })
    expect(wrapper.text()).toContain('1 nhóm Zalo đang gắn cho nhiều bot')
    expect(wrapper.findAll('li')).toHaveLength(2)
    await wrapper.findAll('button')[1]!.trigger('click')
    expect(wrapper.emitted('keep')).toEqual([[twins[1], [twins[0]]]])

    await wrapper.setProps({ groups: [twins[0]!] })
    expect(wrapper.find('[data-testid="crm-bot-conflicts"]').exists()).toBe(false)
  })
})
