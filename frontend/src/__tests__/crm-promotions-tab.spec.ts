// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { defineComponent, h, reactive } from 'vue'
import api from '../api'
import { useAuthStore } from '../stores/auth'
import CRM from '../views/CRM.vue'

const mockRoute = reactive({ params: { tenantId: 'tenant' }, query: { tab: 'customers' } as Record<string, string> })

vi.mock('../api', () => ({ default: { get: vi.fn(), post: vi.fn() } }))
vi.mock('vue-router', async (original) => ({
  ...(await original()),
  useRoute: () => mockRoute,
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const passthrough = (tag = 'div') => defineComponent({
  setup: (_, { attrs, slots }) => () => h(tag, attrs, slots.default?.()),
})

const stubs = {
  ...Object.fromEntries([
    'VAlert', 'VAutocomplete', 'VAvatar', 'VBtnToggle', 'VCard', 'VCardActions', 'VCardText', 'VCardTitle',
    'VCheckbox', 'VChip', 'VCol', 'VDivider', 'VForm', 'VIcon', 'VImg', 'VList', 'VListItem',
    'VListItemSubtitle', 'VListItemTitle', 'VPagination', 'VProgressCircular', 'VRow', 'VSelect',
    'VSnackbar', 'VSpacer', 'VSwitch', 'VTable', 'VTabs', 'VTextField', 'VTextarea',
    'CRMOrderTracking', 'CampaignList', 'CampaignDashboard', 'ProductGroupRequiredModal', 'PersonalZaloBulkLinkDialog',
  ].map(name => [name, true])),
  VTab: defineComponent({
    props: { value: String },
    setup: (props, { attrs, slots }) => () => h('button', { ...attrs, 'data-tab': props.value }, slots.default?.()),
  }),
  VWindow: passthrough('div'),
  VWindowItem: defineComponent({
    props: { value: String },
    setup: (props, { attrs, slots }) => () => h('div', { ...attrs, 'data-window': props.value }, slots.default?.()),
  }),
  VBtn: defineComponent({
    props: { icon: String },
    setup: (_, { attrs, slots }) => () => h('button', attrs, slots.default?.()),
  }),
  VDialog: defineComponent({
    props: { modelValue: Boolean },
    setup: (props, { slots }) => () => props.modelValue ? h('div', slots.default?.()) : null,
  }),
  CRMPromotions: defineComponent({
    props: ['tenantId', 'canManage'],
    setup: (props) => () => h('div', { 'data-testid': 'crm-promotions-panel', 'data-tenant': props.tenantId }),
  }),
}

let wrapper: VueWrapper | undefined
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  vi.unstubAllGlobals()
  mockRoute.query.tab = 'customers'
})

it('renders B2B promotions in its own dedicated tab instead of the Zalo customers tab', async () => {
  vi.mocked(api.get).mockResolvedValue({ data: [] })
  vi.stubGlobal('localStorage', { getItem: () => null })
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 401 })))

  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role: 'admin', permissions: {} }
  wrapper = mount(CRM, {
    global: {
      plugins: [pinia],
      mocks: { $t: (key: string) => key },
      stubs,
      renderStubDefaultSlot: true,
    },
  })
  await flushPromises()

  expect(wrapper.find('[data-tab="promotions"]').text()).toContain('crm_promotions')
  expect(wrapper.find('[data-window="customers"] [data-testid="crm-promotions-panel"]').exists()).toBe(false)
  expect(wrapper.text()).toContain('Tạo mã kích hoạt khách')

  mockRoute.query.tab = 'promotions'
  await flushPromises()

  expect(wrapper.find('[data-window="promotions"] [data-testid="crm-promotions-panel"]').exists()).toBe(true)
  expect(wrapper.text()).not.toContain('Tạo mã kích hoạt khách')
})
