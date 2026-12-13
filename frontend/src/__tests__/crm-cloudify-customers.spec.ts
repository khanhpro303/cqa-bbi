// @vitest-environment happy-dom
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { defineComponent, h } from 'vue'
import api from '../api'
import { useAuthStore } from '../stores/auth'
import CRM from '../views/CRM.vue'

vi.mock('../api', () => ({ default: { get: vi.fn(), post: vi.fn() } }))
vi.mock('vue-router', async (original) => ({
  ...(await original()),
  useRoute: () => ({ params: { tenantId: 'tenant' }, query: { tab: 'cloudify_customers' } }),
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const passthrough = (tag = 'div') => defineComponent({
  setup: (_, { attrs, slots }) => () => h(tag, attrs, slots.default?.()),
})

const stubs = {
  ...Object.fromEntries([
    'VAutocomplete', 'VAvatar', 'VBtnToggle', 'VCheckbox', 'VCol', 'VDivider', 'VIcon', 'VImg',
    'VList', 'VListItem', 'VListItemSubtitle', 'VListItemTitle', 'VProgressCircular', 'VRow',
    'VSnackbar', 'VSpacer', 'VSwitch', 'VTab', 'VTabs', 'VTextarea',
    'CRMOrderTracking', 'CampaignList', 'CampaignDashboard', 'ProductGroupRequiredModal',
  ].map(name => [name, true])),
  VCard: passthrough('div'),
  VCardTitle: defineComponent({
    setup: (_, { attrs, slots }) => () => h('div', { ...attrs, class: ['v-card-title', attrs.class] }, slots.default?.()),
  }),
  VCardText: passthrough('div'),
  VCardActions: passthrough('div'),
  VWindow: passthrough('div'),
  VWindowItem: defineComponent({
    props: { value: String },
    setup: (props, { attrs, slots }) => () =>
      props.value === 'cloudify_customers' ? h('div', attrs, slots.default?.()) : null,
  }),
  VTable: defineComponent({
    setup: (_, { attrs, slots }) => () => h('table', attrs, slots.default?.()),
  }),
  VChip: defineComponent({
    setup: (_, { attrs, slots }) => () => h('span', { ...attrs, class: ['v-chip', attrs.class] }, slots.default?.()),
  }),
  VBtn: defineComponent({
    props: { disabled: Boolean, loading: Boolean, icon: String },
    emits: ['click'],
    setup: (props, { attrs, emit, slots }) => () =>
      h('button', {
        ...attrs,
        class: ['v-btn', attrs.class],
        disabled: props.disabled,
        'data-loading': props.loading ? 'true' : undefined,
        onClick: () => emit('click'),
      }, slots.default?.() ?? (props.icon ? [props.icon] : [])),
  }),
  VTextField: defineComponent({
    props: ['modelValue', 'placeholder', 'ariaLabel'],
    emits: ['update:modelValue'],
    setup: (props, { attrs, emit }) => () => h('input', {
      ...attrs,
      value: props.modelValue ?? '',
      placeholder: props.placeholder,
      'aria-label': attrs['aria-label'] ?? props.ariaLabel,
      onInput: (e: Event) => emit('update:modelValue', (e.target as HTMLInputElement).value),
    }),
  }),
  VSelect: defineComponent({
    props: ['modelValue', 'items'],
    emits: ['update:modelValue'],
    setup: (props, { attrs, emit }) => () => h('select', {
      ...attrs,
      value: props.modelValue,
      onChange: (e: Event) => emit('update:modelValue', (e.target as HTMLSelectElement).value),
    }, (props.items || []).map((item: any) => {
      const value = typeof item === 'object' ? item.value : item
      const title = typeof item === 'object' ? item.title : item
      return h('option', { value }, title)
    })),
  }),
  VPagination: defineComponent({
    props: ['modelValue', 'length'],
    emits: ['update:modelValue'],
    setup: (props, { attrs }) => () => h('nav', {
      ...attrs,
      'data-page': String(props.modelValue),
      'data-length': String(props.length),
    }),
  }),
  VForm: defineComponent({
    setup: (_, { expose, slots }) => {
      expose({ validate: async () => ({ valid: true }) })
      return () => h('form', slots.default?.())
    },
  }),
  VDialog: defineComponent({
    props: { modelValue: Boolean },
    setup: (props, { slots }) => () => props.modelValue ? h('div', { class: 'v-dialog-stub' }, slots.default?.()) : null,
  }),
}

const sampleCustomers = [
  {
    customer_code: 'DEMO-01',
    name: '',
    address: '',
    region: '',
    cloudify_phone: '',
    cqa_phone: '',
    zalo_user_id: '',
    verify_token: '',
  },
  {
    customer_code: 'DEMO-02 - Đen Mới',
    name: 'Đại lý mẫu',
    address: 'Địa chỉ kiểm thử dài, Phường Mẫu, Tỉnh Mẫu, toàn bộ nội dung cần hiển thị',
    region: 'Miền Nam',
    province: 'Hồ Chí Minh',
    cloudify_phone: '0000000002',
    cqa_phone: '',
    zalo_user_id: '',
    verify_token: '',
  },
  {
    customer_code: 'DEMO-03',
    name: 'Đại lý kiểm thử 3',
    address: 'Địa chỉ mẫu 3',
    region: 'Miền Nam',
    cloudify_phone: '0000000003',
    cqa_phone: '0000000003',
    zalo_user_id: '',
    verify_token: '000000',
  },
  {
    customer_code: 'DEMO-04',
    name: 'Cửa hàng kiểm thử 4',
    address: 'Địa chỉ mẫu 4',
    region: 'Miền Trung',
    cloudify_phone: '0000000004',
    cqa_phone: '0000000004',
    zalo_user_id: 'demo-zalo-04',
    verify_token: '',
  },
]

let wrapper: VueWrapper | undefined
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  vi.unstubAllGlobals()
  vi.clearAllMocks()
})

function mountCRM(customers = sampleCustomers, role: 'admin' | 'member' = 'admin') {
  vi.mocked(api.get).mockImplementation(async (url) => {
    if (url.endsWith('/crm/cloudify-customers')) return { data: customers }
    return { data: [] }
  })
  vi.stubGlobal('localStorage', { getItem: () => null })
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 401 })))

  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = role === 'admin'
    ? { role: 'admin', permissions: {} }
    : { role: 'member', permissions: { crm: 'r' } }

  wrapper = mount(CRM, {
    global: {
      plugins: [pinia],
      mocks: { $t: (key: string) => key },
      stubs,
      renderStubDefaultSlot: true,
    },
  })
  return wrapper
}

describe('Cloudify customers tab UI/UX', () => {
  it('declares Vuetify cascade layer order in index.html before split stylesheets', () => {
    const html = readFileSync(resolve(process.cwd(), 'index.html'), 'utf8')
    expect(html).toContain('@layer vuetify-core, vuetify-components, vuetify-overrides, vuetify-utilities, vuetify-final;')
  })

  it('renders full customer codes and addresses without truncation or wrapping toolbar inside v-card-title', async () => {
    const w = mountCRM()
    await flushPromises()

    const toolbar = w.get('.cloudify-toolbar')
    expect(toolbar.classes()).not.toContain('v-card-title')
    expect(toolbar.find('.v-card-title').exists()).toBe(false)

    const refreshBtn = toolbar.get('.cloudify-toolbar-btn')
    expect(refreshBtn.text()).toContain('Lấy lại dữ liệu')

    const headers = w.findAll('.cloudify-table thead th').map(th => th.text())
    expect(headers).toEqual([
      'Mã KH', 'Tên KH', 'Địa chỉ', 'Tỉnh/thành', 'SĐT Cloudify', 'SĐT CQA', 'Trạng thái', 'Verify', 'Hành động',
    ])

    const codeChips = w.findAll('.cloudify-code-chip')
    expect(codeChips[1]!.text()).toBe('DEMO-02 - Đen Mới')
    expect(codeChips[1]!.classes()).not.toContain('text-truncate')
    expect(w.find('.cloudify-table [style*="max-width: 85px"]').exists()).toBe(false)

    const addressTexts = w.findAll('.cloudify-address-text')
    expect(addressTexts[0]!.text()).toBe(sampleCustomers[1]!.address)
    expect(addressTexts[0]!.classes()).not.toContain('text-truncate')

    expect(w.get('.cloudify-verify-code').text()).toBe('verify 000000')
    expect(w.findAll('.cloudify-action-btn').map(b => b.text())).toEqual([
      'Gán SĐT', 'Gán SĐT', 'Đổi SĐT', 'Đổi SĐT',
    ])
  })

  it('filters by search and status, paginates, and resets page to 1 when filters change', async () => {
    const many = Array.from({ length: 12 }, (_, idx) => ({
      customer_code: `KH-${idx + 1}`,
      name: `Khách ${idx + 1}`,
      address: `Địa chỉ ${idx + 1}`,
      region: 'Miền Nam',
      cloudify_phone: `09000000${String(idx + 1).padStart(2, '0')}`,
      cqa_phone: idx === 11 ? '0900000012' : '',
      zalo_user_id: idx === 11 ? 'zalo-12' : '',
      verify_token: '',
    }))
    const w = mountCRM(many)
    await flushPromises()

    expect(w.findAll('.cloudify-table tbody tr')).toHaveLength(10)
    expect(w.get('.cloudify-footer').text()).toContain('Hiển thị 1–10 / 12 khách hàng')
    expect(w.get('nav.cloudify-pagination').attributes('data-length')).toBe('2')

    await w.get('select[aria-label="Lọc theo trạng thái liên kết"]').setValue('linked')
    await flushPromises()
    expect(w.findAll('.cloudify-table tbody tr')).toHaveLength(1)
    expect(w.get('.cloudify-code-chip').text()).toBe('KH-12')

    await w.get('select[aria-label="Lọc theo trạng thái liên kết"]').setValue('all')
    await w.get('input[aria-label="Tìm kiếm khách hàng Cloudify"]').setValue('  kh-11  ')
    await flushPromises()
    expect(w.findAll('.cloudify-table tbody tr')).toHaveLength(1)
    expect(w.get('.cloudify-code-chip').text()).toBe('KH-11')
  })

  it('opens assign-phone and QR dialogs with customer_code fallback and submits trimmed phone', async () => {
    vi.mocked(api.post).mockResolvedValue({ data: {} })
    const w = mountCRM()
    await flushPromises()

    // First row has blank name; dialog must still show customer_code cleanly
    await w.findAll('.cloudify-action-btn')[0]!.trigger('click')
    await flushPromises()
    const assignDialog = w.get('.v-dialog-stub')
    expect(assignDialog.text()).toContain('DEMO-01')
    expect(assignDialog.text()).not.toContain('(DEMO-01)')

    const phoneInput = assignDialog.get('input')
    await phoneInput.setValue(' 0000000001 ')
    const confirmButton = assignDialog.findAll('button').find(b => b.text() === 'Xác nhận')!
    await Promise.all([assignDialog.get('form').trigger('submit'), confirmButton.trigger('click')])
    await flushPromises()

    expect(api.post).toHaveBeenCalledExactlyOnceWith('/tenants/tenant/crm/cloudify-customers/assign-phone', {
      customer_code: 'DEMO-01',
      name: 'DEMO-01',
      phone_number: '0000000001',
    })

    // Refresh button triggers reload
    const getCountBefore = vi.mocked(api.get).mock.calls.filter(([u]) => u.endsWith('/crm/cloudify-customers')).length
    await w.get('.cloudify-toolbar-btn').trigger('click')
    await flushPromises()
    const getCountAfter = vi.mocked(api.get).mock.calls.filter(([u]) => u.endsWith('/crm/cloudify-customers')).length
    expect(getCountAfter).toBe(getCountBefore + 1)

    // QR dialog opens cleanly
    await w.get('.cloudify-qr-btn').trigger('click')
    await flushPromises()
    expect(w.get('.v-dialog-stub').text()).toContain('verify 000000')
  })

  it('hides action column when user only has read-only CRM permission', async () => {
    const w = mountCRM(sampleCustomers, 'member')
    await flushPromises()

    const headers = w.findAll('.cloudify-table thead th').map(th => th.text())
    expect(headers).not.toContain('Hành động')
    expect(w.findAll('.cloudify-action-btn')).toHaveLength(0)
  })
})
