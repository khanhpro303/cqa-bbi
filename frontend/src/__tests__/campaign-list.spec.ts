// @vitest-environment happy-dom
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createI18n } from 'vue-i18n'
import CampaignWarningBell from '../components/CampaignWarningBell.vue'
import { useCampaignWarningsStore } from '../stores/campaignWarnings'
import CampaignList from '../components/crm-campaigns/CampaignList.vue'
import type { Campaign } from '../components/crm-campaigns/types'
import { useAuthStore } from '../stores/auth'
import { useChannelStore } from '../stores/channels'
import viMessages from '../i18n/vi'

const apiMock = vi.hoisted(() => ({
  get: vi.fn(),
}))
const campaignsApiMock = vi.hoisted(() => ({
  listCampaigns: vi.fn(),
  sendNow: vi.fn(),
  sendHeld: vi.fn(),
  setCampaignStatus: vi.fn(),
  deleteCampaign: vi.fn(),
}))

vi.mock('../api', () => ({ default: apiMock }))
vi.mock('../components/crm-campaigns/campaignsApi', () => campaignsApiMock)
vi.mock('vue-router', async (original) => ({
  ...(await original()),
  useRouter: () => ({ push: vi.fn() }),
  useRoute: () => ({ params: { tenantId: 'tenant-1' } }),
}))

const passthrough = (tag = 'div') => defineComponent({
  setup: (_, { attrs, slots }) => () => h(tag, attrs, slots.default?.()),
})

const VBtnStub = defineComponent({
  props: {
    icon: String,
    size: String,
    density: String,
    variant: String,
    color: String,
    loading: Boolean,
  },
  setup(props, { attrs, slots }) {
    return () => h('button', {
      ...attrs,
      'data-icon': props.icon,
      'data-size': props.size,
      'data-density': props.density,
      type: 'button',
    }, slots.default?.())
  },
})

const VTableStub = defineComponent({
  setup: (_, { attrs, slots }) => () => h('table', attrs, slots.default?.()),
})

const CampaignDashboardModalStub = defineComponent({
  props: {
    modelValue: Boolean,
    campaign: Object,
  },
  setup: (props) => () => props.modelValue
    ? h('div', { 'data-testid': 'campaign-dashboard-modal' }, props.campaign?.name)
    : null,
})

const CampaignFormDialogStub = defineComponent({
  props: {
    modelValue: Boolean,
    editing: Object,
  },
  setup: (props) => () => props.modelValue
    ? h('div', { 'data-testid': 'campaign-form-dialog' }, props.editing?.name ?? 'new')
    : null,
})

const sampleCampaigns: Campaign[] = [
  {
    id: 'cmp-followup',
    name: 'Follow up đơn đã giao thành công theo BKGH',
    description: '',
    channelId: 'ch-1',
    status: 'active',
    message: { text: 'Cảm ơn quý khách' },
    followUp: {
      trigger: 'delivery_completed',
      days: 1,
      time: '09:00',
    },
    segments: [],
    sentThisMonth: 0,
    createdAt: '2026-12-01T00:00:00Z',
  },
  {
    id: 'cmp-debt',
    name: 'Nhắc công nợ qua Internbot',
    description: 'Bản nhắc công nợ để nhóm Giám Thị Chatbot BBI kiểm tra trước khi chuyển tiếp cho khách.',
    channelId: 'ch-1',
    status: 'active',
    message: { text: 'Xin chào' },
    debt: {
      upcomingEnabled: true,
      upcomingDays: 3,
      dueEnabled: true,
      overdueEnabled: true,
      overdueMaxReminders: 2,
      overdueWindowDays: 7,
      upcomingTemplate: '',
      dueTemplate: '',
      overdueTemplate: '',
    },
    segments: [
      {
        id: 'seg-1',
        groupId: 'grp-1',
        groupName: 'S062 - LS22 - BBI Scoyco VN',
        scheduleKind: 'recurring',
        cron: '0 9 * * *',
        nextRunAt: '2026-12-10T09:00:00+07:00',
      },
    ],
    sentThisMonth: 3,
    createdAt: '2026-12-01T00:00:00Z',
  },
  {
    id: 'cmp-offer',
    name: 'Chào hàng sản phẩm mới tháng 12',
    description: '',
    channelId: 'ch-1',
    status: 'paused',
    message: { text: 'Sản phẩm mới' },
    offer: {
      sku: 'SKU-100',
      historyMonths: 6,
      greetingTemplate: 'Xin chào {{name}},',
      prompt: 'Tư vấn ngắn gọn',
      sourceType: 'manual',
    },
    segments: [],
    sentThisMonth: 0,
    createdAt: '2026-12-02T00:00:00Z',
  },
]

async function mountCampaignList(campaigns: Campaign[] = sampleCampaigns) {
  apiMock.get.mockResolvedValue({ data: [] })
  campaignsApiMock.listCampaigns.mockResolvedValue(campaigns)
  campaignsApiMock.setCampaignStatus.mockResolvedValue(undefined)

  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role: 'owner', permissions: {} }
  const channelStore = useChannelStore(pinia)
  channelStore.fetchChannels = vi.fn().mockResolvedValue(undefined)
  channelStore.channels = [
    {
      id: 'ch-1',
      tenant_id: 'tenant-1',
      channel_type: 'zalo_oa',
      name: 'OA Chính',
      external_id: 'oa-1',
      is_active: true,
      supports_auto_reply: true,
      auto_reply_enabled: true,
      metadata: '{}',
      last_sync_at: null,
      last_sync_status: 'ok',
      conversation_count: 0,
      created_at: '2026-12-01T00:00:00Z',
    },
  ]

  const wrapper = mount(CampaignList, {
    global: {
      plugins: [
        pinia,
        createI18n({ legacy: false, locale: 'vi', messages: { vi: viMessages } }),
      ],
      stubs: {
        VAlert: passthrough('div'),
        VCard: passthrough('div'),
        VCardTitle: passthrough('div'),
        VCardText: passthrough('div'),
        VCardActions: passthrough('div'),
        VChip: passthrough('span'),
        VDialog: passthrough('div'),
        VIcon: true,
        VAvatar: true,
        VSpacer: true,
        VTable: VTableStub,
        VTextField: defineComponent({ name: 'VTextField', emits: ['update:modelValue'], setup: () => () => h('input') }),
        VBtn: VBtnStub,
        CampaignDashboardModal: CampaignDashboardModalStub,
        CampaignFormDialog: CampaignFormDialogStub,
      },
    },
  })

  await flushPromises()
  return wrapper
}

describe('CampaignList table UI/UX', () => {
  afterEach(() => {
    vi.clearAllMocks()
  })

  it('lists only active campaigns on disabled Zalo channels and updates the bell after pausing', async () => {
    const base = sampleCampaigns[0]!
    const campaigns: Campaign[] = [
      { ...base, name: 'Sau giao hàng' },
      { ...base, id: 'second', name: 'Nhắc hẹn', channelId: 'personal' },
      ...(['paused', 'draft', 'done'] as const).map(status => ({
        ...base, id: status, name: status, status, channelId: 'personal',
      })),
      { ...base, id: 'other', name: 'Khác', channelId: 'other' },
    ]
    const wrapper = await mountCampaignList(campaigns)
    try {
      const channels = useChannelStore()
      const oa = { ...channels.channels[0]!, is_active: false }
      channels.channels = [
        oa,
        { ...oa, id: 'personal', name: 'Minh', channel_type: 'personal_zalo_import' },
        { ...oa, id: 'other', name: 'Messenger', channel_type: 'facebook' },
      ]
      await flushPromises()
      const rows = wrapper.findAll('[type="warning"] li')
      expect(rows.map(row => row.text())).toEqual([
        'Sau giao hàng — Zalo OA “OA Chính” đã tắt',
        'Nhắc hẹn — Zalo cá nhân “Minh” đã tắt',
      ])
      const store = useCampaignWarningsStore()
      expect(store.count).toBe(2)
      campaignsApiMock.listCampaigns.mockResolvedValueOnce([{ ...base, status: 'paused' }, ...campaigns.slice(1)])
      await wrapper.get('button[data-icon="mdi-pause"]').trigger('click')
      await flushPromises()
      expect(store.count).toBe(1)
      expect(wrapper.get('[type="warning"] li').text()).toContain('Nhắc hẹn')
      channels.channels[1]!.is_active = true
      await flushPromises()
      expect(store.count).toBe(0)
      expect(wrapper.find('[type="warning"]').exists()).toBe(false)
    } finally {
      wrapper.unmount()
    }
  })

  it('shows both channel types in the bell outside the CRM page and skips paused campaigns', async () => {
    const pinia = createPinia()
    useAuthStore(pinia).tenantPerms = { role: 'owner', permissions: {} }
    const store = useCampaignWarningsStore(pinia)
    apiMock.get.mockResolvedValueOnce({ data: [
      sampleCampaigns[0], { ...sampleCampaigns[1], channelId: 'personal' }, sampleCampaigns[2],
    ] }).mockResolvedValueOnce({ data: [
      { tenant_id: 'tenant-1', id: 'ch-1', name: 'Cửa hàng', channel_type: 'zalo_oa', is_active: false },
      { tenant_id: 'tenant-1', id: 'personal', name: 'Lan', channel_type: 'personal_zalo_import', is_active: false },
    ] })
    await store.fetchWarnings('tenant-1')
    const wrapper = mount(CampaignWarningBell, {
      global: {
        plugins: [pinia, createI18n({ legacy: false, locale: 'vi', messages: { vi: viMessages } })],
        stubs: {
          VMenu: passthrough(), VCard: passthrough(), VCardTitle: passthrough(), VIcon: true,
          VDivider: true, VList: passthrough(), VListItem: passthrough('li'),
          VListItemTitle: passthrough(), VListItemSubtitle: passthrough(), VBtn: true, VBadge: true,
        },
      },
    })
    try {
      const rows = wrapper.findAll('li')
      expect(rows).toHaveLength(2)
      expect(rows[0]!.text()).toContain(sampleCampaigns[0]!.name)
      expect(rows[0]!.text()).toContain('Zalo OA “Cửa hàng” đã tắt')
      expect(rows[1]!.text()).toContain(sampleCampaigns[1]!.name)
      expect(rows[1]!.text()).toContain('Zalo cá nhân “Lan” đã tắt')
    } finally {
      wrapper.unmount()
    }
  })

  it('ignores a late bell response after the CRM list has loaded a paused campaign', async () => {
    const pinia = createPinia()
    useAuthStore(pinia).tenantPerms = { role: 'owner', permissions: {} }
    const store = useCampaignWarningsStore(pinia)
    const campaign = sampleCampaigns[0]!
    apiMock.get.mockResolvedValueOnce({ data: [campaign] }).mockResolvedValueOnce({ data: [
      { tenant_id: 'tenant-1', id: campaign.channelId, name: 'Lan', channel_type: 'personal_zalo_import', is_active: false },
    ] })
    const pending = store.fetchWarnings('tenant-1')
    store.setCampaigns('tenant-1', [{ ...campaign, status: 'paused' }])
    await pending
    expect(store.count).toBe(0)
  })

  it('keeps the latest campaign status when list reloads finish out of order', async () => {
    const campaign = sampleCampaigns[0]!
    const wrapper = await mountCampaignList([campaign])
    try {
      useChannelStore().channels[0]!.is_active = false
      const store = useCampaignWarningsStore()
      expect(store.count).toBe(1)
      let finishOlder!: (campaigns: Campaign[]) => void
      campaignsApiMock.listCampaigns
        .mockReturnValueOnce(new Promise<Campaign[]>(resolve => { finishOlder = resolve }))
        .mockResolvedValueOnce([{ ...campaign, status: 'paused' }])
      const older = wrapper.vm.reload()
      await wrapper.vm.reload()
      finishOlder([campaign])
      await older
      expect(store.count).toBe(0)
      expect(wrapper.find('[type="warning"]').exists()).toBe(false)
    } finally {
      wrapper.unmount()
    }
  })

  it('ignores the previous page response after leaving and reopening CRM', async () => {
    const campaign = sampleCampaigns[0]!
    const wrapper = await mountCampaignList([campaign])
    useChannelStore().channels[0]!.is_active = false
    const store = useCampaignWarningsStore()
    let finish!: (rows: Campaign[]) => void
    campaignsApiMock.listCampaigns.mockReturnValueOnce(new Promise<Campaign[]>(resolve => { finish = resolve }))
    const pending = wrapper.vm.reload()
    wrapper.unmount()
    store.setCampaigns('tenant-1', [{ ...campaign, status: 'paused' }])
    finish([campaign])
    await pending
    expect(store.count).toBe(0)
  })

  it.each(['pause', 'save', 'delete'])('keeps a confirmed %s when refreshing campaigns fails', async action => {
    const campaign = sampleCampaigns[0]!
    const wrapper = await mountCampaignList([campaign])
    try {
      useChannelStore().channels[0]!.is_active = false
      const store = useCampaignWarningsStore()
      expect(store.count).toBe(1)
      campaignsApiMock.listCampaigns.mockRejectedValueOnce(new Error('offline'))
      const paused = { ...campaign, status: 'paused' }
      if (action === 'pause') {
        campaignsApiMock.setCampaignStatus.mockResolvedValueOnce(paused)
        await wrapper.get('button[data-icon="mdi-pause"]').trigger('click')
      } else if (action === 'save') {
        wrapper.getComponent(CampaignFormDialogStub).vm.$emit('saved', paused, 'campaign_autopaused_channel_inactive')
      } else {
        await wrapper.get('button[data-icon="mdi-delete"]').trigger('click')
        await wrapper.findAll('button').find(btn => btn.text() === viMessages.delete)!.trigger('click')
      }
      await flushPromises()
      expect(store.count).toBe(0)
      expect(wrapper.find('[type="warning"]').exists()).toBe(false)
      expect(wrapper.findAll('tr.campaign-row')).toHaveLength(action === 'delete' ? 0 : 1)
      if (action !== 'delete') expect(wrapper.find('button[data-icon="mdi-play"]').exists()).toBe(true)
    } finally {
      wrapper.unmount()
    }
  })

  it.each([
    { status: 500, rows: 1, notice: [viMessages.campaign_delete_failed, 'error'] },
    // Already deleted in another tab.
    { status: 404, rows: 0, notice: ['Đã xóa chiến dịch', 'success'] },
  ])('sends one delete request and handles a $status answer', async ({ status, rows, notice }) => {
    const wrapper = await mountCampaignList([sampleCampaigns[0]!])
    try {
      campaignsApiMock.deleteCampaign.mockClear()
      campaignsApiMock.deleteCampaign.mockRejectedValueOnce(Object.assign(new Error(), { isAxiosError: true, response: { status } }))
      if (status === 404) campaignsApiMock.listCampaigns.mockResolvedValueOnce([])
      await wrapper.get('button[data-icon="mdi-delete"]').trigger('click')
      const confirm = wrapper.findAll('button').find(btn => btn.text() === viMessages.delete)!
      confirm.trigger('click')
      confirm.trigger('click')
      await wrapper.vm.$nextTick()
      const dialog = confirm.element.closest('[max-width="420"]')!
      expect(dialog.getAttribute('persistent')).toBe('true')
      await flushPromises()
      expect(dialog.getAttribute('persistent')).toBe('false')
      expect(campaignsApiMock.deleteCampaign).toHaveBeenCalledTimes(1)
      expect(wrapper.findAll('tr.campaign-row')).toHaveLength(rows)
      expect(wrapper.emitted('notify')).toEqual([notice])
    } finally {
      wrapper.unmount()
    }
  })

  it('deletes a campaign that is still being sent', async () => {
    const wrapper = await mountCampaignList([{ ...sampleCampaigns[0]!, followUp: undefined }])
    try {
      campaignsApiMock.deleteCampaign.mockClear()
      campaignsApiMock.deleteCampaign.mockResolvedValueOnce(undefined)
      campaignsApiMock.sendNow.mockReturnValueOnce(new Promise(() => {}))
      await wrapper.get('button[data-icon="mdi-send"]').trigger('click')
      expect(campaignsApiMock.sendNow).toHaveBeenCalled()
      campaignsApiMock.listCampaigns.mockResolvedValueOnce([])
      await wrapper.get('button[data-icon="mdi-delete"]').trigger('click')
      const confirm = wrapper.findAllComponents(VBtnStub).find(btn => btn.text() === viMessages.delete)!
      expect(confirm.props('loading')).toBe(false)
      await confirm.trigger('click')
      await flushPromises()
      expect(campaignsApiMock.deleteCampaign).toHaveBeenCalledTimes(1)
      expect(wrapper.findAll('tr.campaign-row')).toHaveLength(0)
    } finally {
      wrapper.unmount()
    }
  })

  it('sends to the customers the AI held only after a person confirms', async () => {
    const once = { id: 'seg-once', groupId: 'grp-1', groupName: 'Shop Thuần', scheduleKind: 'once' as const }
    const held: Campaign = { ...sampleCampaigns[1]!, segments: [{ ...once, heldCount: 2 }, { ...once, id: 'seg-2', heldCount: 1 }] }
    const wrapper = await mountCampaignList([held, sampleCampaigns[2]!])
    try {
      expect(wrapper.find('[data-testid="campaign-held-cmp-offer"]').exists()).toBe(false)
      const button = wrapper.get('[data-testid="campaign-held-cmp-debt"]')
      expect(button.text()).toBe('AI đang giữ 3 khách · Gửi lại')
      await button.trigger('click')
      expect(campaignsApiMock.sendHeld).not.toHaveBeenCalled()
      campaignsApiMock.sendHeld.mockResolvedValueOnce({ sent: 3, fail: 0, held: 0 })
      await wrapper.get('[data-testid="campaign-held-send"]').trigger('click')
      await flushPromises()
      expect(campaignsApiMock.sendHeld).toHaveBeenCalledWith('cmp-debt', true)
      expect(campaignsApiMock.sendNow).not.toHaveBeenCalled()
      expect(wrapper.emitted('notify')).toEqual([['Đã gửi 3 tin', 'success']])
    } finally {
      wrapper.unmount()
    }
  })

  it('tells how many messages the AI held back', async () => {
    const wrapper = await mountCampaignList([{ ...sampleCampaigns[0]!, followUp: undefined }])
    try {
      campaignsApiMock.sendNow.mockResolvedValueOnce({ sent: 4, fail: 1, held: 2 })
      await wrapper.get('button[data-icon="mdi-send"]').trigger('click')
      await flushPromises()
      expect(wrapper.emitted('notify')).toEqual([['Đã gửi 4 tin, AI giữ lại 2 tin theo điều đã được dạy. 1 lượt gửi lỗi.', 'warning']])
    } finally {
      wrapper.unmount()
    }
  })

  it.each(['crm', 'channels'])('hides cached campaign and channel names without %s access', async permission => {
    const wrapper = await mountCampaignList([sampleCampaigns[0]!])
    try {
      useChannelStore().channels[0]!.is_active = false
      const store = useCampaignWarningsStore()
      expect(store.count).toBe(1)
      useAuthStore().tenantPerms = { role: 'member', permissions: { crm: 'r', channels: 'r', [permission]: '' } }
      await flushPromises()
      expect(store.count).toBe(0)
      expect(wrapper.find('[type="warning"]').exists()).toBe(false)
    } finally {
      wrapper.unmount()
    }
  })

  it('identifies a disabled personal channel when activation fails', async () => {
    const wrapper = await mountCampaignList([sampleCampaigns[2]!])
    try {
      Object.assign(useChannelStore().channels[0]!, { name: 'Lan', channel_type: 'personal_zalo_import', is_active: false })
      campaignsApiMock.setCampaignStatus.mockRejectedValueOnce({ response: { data: { error: 'channel_inactive' } } })
      await wrapper.get('button[data-icon="mdi-play"]').trigger('click')
      await flushPromises()
      const message = wrapper.emitted('notify')?.[0]?.[0]
      expect(message).toContain(sampleCampaigns[2]!.name)
      expect(message).toContain('Zalo cá nhân “Lan”')
      expect(message).not.toContain('Zalo OA')
      expect(useCampaignWarningsStore().count).toBe(0)
    } finally {
      wrapper.unmount()
    }
  })

  it('keeps row action icons in a compact non-wrapping horizontal row while preserving descriptions and campaign kinds', async () => {
    const wrapper = await mountCampaignList()
    try {
      const headers = wrapper.findAll('.campaign-table thead th')
      expect(headers.map((th) => th.text())).toEqual([
        'Tên chiến dịch',
        'Trạng thái',
        'Nhóm Zalo',
        'Lượt gửi kế tiếp',
        'Đã gửi (tháng)',
        'Thao tác',
      ])
      expect(headers.every((th) => th.attributes('scope') === 'col')).toBe(true)
      expect(headers[4]!.classes()).toContain('campaign-col-sent')
      expect(headers[5]!.classes()).toContain('campaign-col-actions')

      const rows = wrapper.findAll('.campaign-table tbody tr.campaign-row')
      expect(rows).toHaveLength(3)

      // Follow-up row keeps its channel, kind, linked-groups chip, and 3 horizontal action buttons
      expect(rows[0]!.find('.campaign-name-desc').exists()).toBe(false)
      expect(rows[0]!.get('.channel-label').text()).toBe('OA Chính')
      expect(rows[0]!.text()).toContain('Chăm sóc sau mốc Cloudify')
      expect(rows[0]!.get('.campaign-col-groups').text()).toContain('Tất cả nhóm liên kết')
      expect(rows[0]!.get('.campaign-actions').findAll('button').map((b) => b.attributes('data-icon'))).toEqual([
        'mdi-pause',
        'mdi-pencil',
        'mdi-delete',
      ])

      // Debt row preserves description and 4 horizontal action buttons
      expect(rows[1]!.get('.campaign-name-desc').text()).toContain('Bản nhắc công nợ')
      expect(rows[1]!.text()).toContain('Nhắc công nợ')
      const actionWrap = rows[1]!.get('.campaign-actions')
      expect(actionWrap.classes()).toEqual(
        expect.arrayContaining(['d-flex', 'align-center', 'justify-end', 'flex-nowrap']),
      )
      const buttons = actionWrap.findAll('button')
      expect(buttons.map((b) => b.attributes('data-icon'))).toEqual([
        'mdi-send',
        'mdi-pause',
        'mdi-pencil',
        'mdi-delete',
      ])
      for (const btn of buttons) {
        expect(btn.attributes('data-size')).toBe('small')
        expect(btn.attributes('data-density')).toBe('comfortable')
        expect(btn.attributes('aria-label')).toContain('Nhắc công nợ qua Internbot')
      }

      // Paused offer row shows kind + SKU and play button
      expect(rows[2]!.text()).toContain('Chào hàng sản phẩm mới · SKU-100')
      expect(rows[2]!.get('.campaign-actions').findAll('button').map((b) => b.attributes('data-icon'))).toEqual([
        'mdi-send',
        'mdi-play',
        'mdi-pencil',
        'mdi-delete',
      ])
    } finally {
      wrapper.unmount()
    }
  })

  it('defines non-wrapping CSS rules for table headers, utility columns, and horizontal action strips', () => {
    const source = readFileSync(
      resolve(process.cwd(), 'src/components/crm-campaigns/CampaignList.vue'),
      'utf8',
    )
    expect(source).toMatch(/\.campaign-table :deep\(thead th\)[\s\S]*white-space:\s*nowrap;/)
    expect(source).toMatch(/\.campaign-col-status,\s*\.campaign-col-groups,\s*\.campaign-col-sent,\s*\.campaign-col-actions[\s\S]*width:\s*1%;[\s\S]*white-space:\s*nowrap;/)
    expect(source).toMatch(/\.campaign-actions[\s\S]*flex-wrap:\s*nowrap;/)
  })

  it('counts campaigns by status, and the tiles and the search narrow the same list', async () => {
    const wrapper = await mountCampaignList()
    const names = () => wrapper.findAll('.campaign-name-title').map(name => name.text())
    const count = (status: string) => wrapper.get(`[data-testid="campaign-status-${status}"] .status-count`).text()
    try {
      expect(['all', 'active', 'paused', 'draft', 'done'].map(count)).toEqual(['3', '2', '1', '0', '0'])
      await wrapper.get('[data-testid="campaign-status-paused"]').trigger('click')
      expect(names()).toEqual(['Chào hàng sản phẩm mới tháng 12'])

      // The counts follow the search; the group is found without its accents or case.
      await wrapper.getComponent({ name: 'VTextField' }).vm.$emit('update:modelValue', 'scoyco vn')
      expect(['all', 'active', 'paused'].map(count)).toEqual(['1', '1', '0'])
      expect(wrapper.find('[data-testid="campaign-empty"]').text()).toContain('Không có chiến dịch nào khớp.')
      await wrapper.get('[data-testid="campaign-empty"] button').trigger('click')
      expect(names()).toHaveLength(3)
    } finally {
      wrapper.unmount()
    }
  })

  it('stops row dashboard drill-down when clicking action buttons', async () => {
    const wrapper = await mountCampaignList()
    try {
      const row = wrapper.findAll('.campaign-table tbody tr.campaign-row')[1]!
      const editBtn = row.get('button[data-icon="mdi-pencil"]')
      await editBtn.trigger('click')
      await flushPromises()

      expect(wrapper.find('[data-testid="campaign-form-dialog"]').exists()).toBe(true)
      expect(wrapper.find('[data-testid="campaign-dashboard-modal"]').exists()).toBe(false)

      await row.trigger('click')
      await flushPromises()
      expect(wrapper.find('[data-testid="campaign-dashboard-modal"]').text()).toBe('Nhắc công nợ qua Internbot')
    } finally {
      wrapper.unmount()
    }
  })
})
