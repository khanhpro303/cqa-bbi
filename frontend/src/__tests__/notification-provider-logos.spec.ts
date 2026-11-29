// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent, h, ref } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import NotificationProviderIcon from '../components/settings/NotificationProviderIcon.vue'
import NotificationRouteStatus from '../components/settings/NotificationRouteStatus.vue'
import CampaignAlertOutputs from '../components/channels/CampaignAlertOutputs.vue'
import NotificationLogs from '../views/NotificationLogs.vue'
import { resolveOutputBrand } from '../utils/notificationProvider'
import { useAuthStore } from '../stores/auth'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
vi.mock('../api', () => ({ default: api }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key, locale: ref('vi') }) }))
vi.mock('vue-router', () => ({ useRoute: () => ({ params: { tenantId: 'tenant-1' }, query: {} }) }))

const PassThrough = defineComponent({
  setup: (_, { slots, attrs }) => () => h('div', attrs, slots.default?.()),
})
const VIconStub = defineComponent({
  name: 'VIcon',
  props: ['size', 'color'],
  setup: (_, { slots }) => () => h('span', { class: 'v-icon-stub' }, slots.default?.()),
})
const VAvatarStub = defineComponent({
  name: 'VAvatar',
  props: ['size', 'color', 'variant', 'rounded'],
  setup: (_, { slots }) => () => h('div', { class: 'v-avatar-stub' }, slots.default?.()),
})
const VChipStub = defineComponent({
  name: 'VChip',
  props: ['size', 'color', 'variant'],
  setup: (_, { slots }) => () => h('span', { class: 'v-chip-stub' }, slots.default?.()),
})

describe('notification provider brand logos', () => {
  beforeEach(() => {
    vi.stubGlobal('localStorage', {
      getItem: vi.fn(() => null),
      setItem: vi.fn(),
      removeItem: vi.fn(),
      clear: vi.fn(),
    })
    api.get.mockReset()
    api.post.mockReset()
  })

  it('renders official Telegram, Resend, and Zalo SVG logos and MDI fallback for SMTP/Email', () => {
    const telegram = mount(NotificationProviderIcon, {
      props: { provider: 'telegram', size: 40, variant: 'badge' },
      global: { stubs: { VAvatar: VAvatarStub, VIcon: VIconStub } },
    })
    expect(telegram.get('img').attributes('src')).toBe('/assets/brand/telegram-logo.svg')
    expect(telegram.get('img').attributes('alt')).toBe('Telegram')

    const resend = mount(NotificationProviderIcon, {
      props: { provider: 'resend', size: 40, variant: 'badge' },
      global: { stubs: { VAvatar: VAvatarStub, VIcon: VIconStub } },
    })
    expect(resend.get('img').attributes('src')).toBe('/assets/brand/resend-logo.svg')
    expect(resend.get('img').attributes('alt')).toBe('Resend')

    const zalo = mount(NotificationProviderIcon, {
      props: { provider: 'zalo', size: 16, variant: 'mark' },
      global: { stubs: { VAvatar: VAvatarStub, VIcon: VIconStub } },
    })
    expect(zalo.get('img').attributes('src')).toBe('/assets/brand/zalo-logo.svg')

    const smtp = mount(NotificationProviderIcon, {
      props: { provider: 'smtp', size: 40, variant: 'badge' },
      global: { stubs: { VAvatar: VAvatarStub, VIcon: VIconStub } },
    })
    expect(smtp.find('img').exists()).toBe(false)
    expect(smtp.get('.v-icon-stub').text()).toBe('mdi-email-fast-outline')
  })

  it('resolves output brands accurately from route_id and legacy output types', () => {
    const routes = [
      { id: 'r-resend', name: 'Thông báo chung', provider: 'resend' },
      { id: 'r-smtp', name: 'SMTP', provider: 'smtp' },
      { id: 'r-tg', name: 'Telegram', provider: 'telegram' },
    ]
    expect(resolveOutputBrand({ type: 'email', route_id: 'r-resend' }, routes).logoUrl).toBe('/assets/brand/resend-logo.svg')
    expect(resolveOutputBrand({ type: 'telegram', route_id: 'r-tg' }, routes).logoUrl).toBe('/assets/brand/telegram-logo.svg')
    expect(resolveOutputBrand({ type: 'email', route_id: 'r-smtp' }, routes).icon).toBe('mdi-email-fast-outline')
    expect(resolveOutputBrand({ type: 'zalo' }, routes).logoUrl).toBe('/assets/brand/zalo-logo.svg')
    expect(resolveOutputBrand({ type: 'telegram' }, routes).logoUrl).toBe('/assets/brand/telegram-logo.svg')
    expect(resolveOutputBrand({ type: 'email' }, routes).icon).toBe('mdi-email-outline')
  })

  it('renders corresponding logos inside NotificationRouteStatus chips', () => {
    const wrapper = mount(NotificationRouteStatus, {
      props: {
        tenantId: 'tenant-1',
        loading: false,
        failed: false,
        statuses: [
          { key: 'smtp', provider: 'SMTP', status: 'Đang tắt' },
          { key: 'resend', provider: 'Resend', status: 'Đang bật' },
          { key: 'telegram', provider: 'Telegram', status: 'Chưa cấu hình' },
        ],
      },
      global: {
        stubs: {
          RouterLink: PassThrough,
          VBtn: PassThrough,
          VChip: VChipStub,
          VAvatar: VAvatarStub,
          VIcon: VIconStub,
        },
      },
    })

    const srcs = wrapper.findAll('img').map(img => img.attributes('src'))
    expect(srcs).toEqual([
      '/assets/brand/resend-logo.svg',
      '/assets/brand/telegram-logo.svg',
    ])
    expect(wrapper.findAll('.v-icon-stub').map(icon => icon.text())).toEqual(['mdi-email-fast-outline'])
  })

  it('renders corresponding logos in CampaignAlertOutputs chips', async () => {
    api.get.mockResolvedValueOnce({
      data: {
        routes: [
          { id: 'r-resend', name: 'Resend Alerts', provider: 'resend', enabled: true, configured: true },
          { id: 'r-tg', name: 'Telegram Alerts', provider: 'telegram', enabled: true, configured: true },
        ],
      },
    })

    const wrapper = mount(CampaignAlertOutputs, {
      props: {
        tenantId: 'tenant-1',
        modelValue: [
          { type: 'email', route_id: 'r-resend' },
          { type: 'telegram', route_id: 'r-tg' },
        ],
      },
      global: {
        mocks: { $t: (key: string) => key },
        stubs: {
          RouterLink: PassThrough,
          VAlert: PassThrough,
          VBtn: PassThrough,
          VCard: PassThrough,
          VChip: VChipStub,
          VIcon: VIconStub,
          VSelect: PassThrough,
          VSpacer: PassThrough,
        },
      },
    })
    await flushPromises()

    const chipImgs = wrapper.findAll('.v-chip-stub img').map(img => img.attributes('src'))
    expect(chipImgs).toEqual([
      '/assets/brand/resend-logo.svg',
      '/assets/brand/telegram-logo.svg',
      '/assets/brand/resend-logo.svg',
      '/assets/brand/telegram-logo.svg',
    ])
  })

  it('renders Telegram and Zalo brand logos in NotificationLogs table chips', async () => {
    const pinia = createPinia()
    setActivePinia(pinia)
    useAuthStore().tenantPerms = { role: 'owner', permissions: { jobs: 'r' } }

    api.get.mockResolvedValueOnce({
      data: {
        data: [
          { id: 'log-1', sent_at: '2026-11-29T08:00:00Z', source: 'job', channel_type: 'telegram', recipient: '-1001', body: 'hi', status: 'sent' },
          { id: 'log-2', sent_at: '2026-11-29T08:01:00Z', source: 'campaign', channel_type: 'zalo_oa', recipient: 'group-1', body: 'hi', status: 'sent' },
          { id: 'log-3', sent_at: '2026-11-29T08:02:00Z', source: 'job', channel_type: 'email', recipient: 'a@b.com', body: 'hi', status: 'sent' },
        ],
        total: 3,
      },
    })

    const wrapper = mount(NotificationLogs, {
      global: {
        plugins: [pinia],
        mocks: { $t: (key: string) => key },
        stubs: {
          DeleteLogsDialog: PassThrough,
          VAlert: PassThrough,
          VBtn: PassThrough,
          VBtnToggle: PassThrough,
          VCard: PassThrough,
          VCardActions: PassThrough,
          VCardText: PassThrough,
          VChip: VChipStub,
          VIcon: VIconStub,
          VPagination: PassThrough,
          VSnackbar: PassThrough,
          VTable: { template: '<table><slot /></table>' },
        },
      },
    })
    await flushPromises()

    const logImgs = wrapper.findAll('tbody img').map(img => img.attributes('src'))
    expect(logImgs).toEqual([
      '/assets/brand/telegram-logo.svg',
      '/assets/brand/zalo-logo.svg',
    ])
  })
})
