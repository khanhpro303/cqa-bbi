// @vitest-environment happy-dom
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { defineComponent, h } from 'vue'
import api from '../api'
import CloudifyCustomers from '../components/crm/CloudifyCustomers.vue'
import { useAuthStore } from '../stores/auth'
import CRM from '../views/CRM.vue'

vi.mock('../api', () => ({ default: { get: vi.fn(), post: vi.fn() } }))
vi.mock('vue-router', async (original) => ({
  ...(await original()),
  useRoute: () => ({ params: { tenantId: 'tenant' }, query: { tab: 'cloudify_customers' } }),
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string, params?: object) => params ? `${key} ${JSON.stringify(params)}` : key }) }))

const box = (tag = 'div') => defineComponent({ setup: (_, { slots }) => () => h(tag, slots.default?.()) })
const field = defineComponent({
  props: ['modelValue'], emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('input', {
    value: props.modelValue ?? '', onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value),
  }),
})
const pagination = defineComponent({
  props: ['modelValue', 'length'], emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('nav', { 'data-page': props.modelValue }, Array.from({ length: props.length }, (_, index) =>
    h('button', { onClick: () => emit('update:modelValue', index + 1) }, String(index + 1)))),
})
const form = defineComponent({
  setup: (_, { expose, slots }) => {
    expose({ validate: async () => ({ valid: true }) })
    return () => h('form', slots.default?.())
  },
})
const dialog = defineComponent({
  props: { modelValue: Boolean },
  setup: (props, { slots }) => () => props.modelValue ? h('div', { class: 'dialog' }, slots.default?.()) : null,
})
const stubs = {
  VCard: box(), VCardTitle: box(), VCardText: box(), VCardActions: box(), VBtn: box('button'), VTextField: field, VPagination: pagination,
  VForm: form, VDialog: dialog, VIcon: true, VSpacer: true, VProgressLinear: true, VSkeletonLoader: true,
}

const customer = (code: string, extra = {}) => ({
  customer_code: code, name: '', address: '', region: '', province: '', province_code: '', cloudify_phone: '', cqa_phone: '',
  zalo_user_id: '', verify_token: '', avatar: '', ...extra,
})
const hcm = { province: 'Hồ Chí Minh', province_code: '79', region: 'Miền Nam' }
const samples = [
  customer('DEMO-01'),
  customer('DEMO-02 - Đen Mới', {
    ...hcm, name: 'Đại lý mẫu', cloudify_phone: '0000000002',
    address: 'Địa chỉ kiểm thử dài, Phường Mẫu, Tỉnh Mẫu, toàn bộ nội dung cần hiển thị',
  }),
  customer('DEMO-03', { ...hcm, cloudify_phone: '000 000 0003', cqa_phone: '0000000003', verify_token: '000000' }),
  customer('DEMO-04', {
    province: 'Hà Nội', province_code: '01', region: 'Miền Bắc', name: 'Cửa hàng 4', cloudify_phone: '0000000004',
    cqa_phone: '0000000005', zalo_user_id: 'demo-zalo-04', avatar: 'https://zalo.test/4.jpg',
  }),
]

let wrapper: VueWrapper | undefined
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  vi.unstubAllGlobals()
  vi.clearAllMocks()
})

async function list(customers: unknown = samples, canEdit = true) {
  vi.mocked(api.get).mockResolvedValue({ data: customers })
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 404 })))
  wrapper = mount(CloudifyCustomers, { props: { tenantId: 'tenant', canEdit }, global: { stubs } })
  await flushPromises()
  return wrapper
}
const codes = (w: VueWrapper) => w.findAll('li.row .code').map(code => code.text())
const status = (w: VueWrapper, name: string) => w.get(`[data-testid="cloudify-status-${name}"]`)
const count = (w: VueWrapper, name: string) => status(w, name).get('.status-count').text()
const province = (w: VueWrapper, key: string) => w.get(`[data-testid="cloudify-province-${key}"]`)

describe('Cloudify customers', () => {
  it('declares Vuetify cascade layer order in index.html before split stylesheets', () => {
    const html = readFileSync(resolve(process.cwd(), 'index.html'), 'utf8')
    expect(html).toContain('@layer vuetify-core, vuetify-components, vuetify-overrides, vuetify-utilities, vuetify-final;')
  })

  it('shows every detail of a customer in full and says what is missing', async () => {
    const w = await list()
    const rows = w.findAll('li.row')
    expect(codes(w)).toEqual(samples.map(sample => sample.customer_code))
    expect(rows[1]!.get('.name').text()).toBe('Đại lý mẫu')
    expect(rows[1]!.get('.place').text()).toBe('Hồ Chí Minh · Miền Nam')
    expect(rows[1]!.get('.address').text()).toBe(samples[1]!.address)

    // A blank name takes no room; blank contact details are said once.
    expect(rows[0]!.find('.name').exists()).toBe(false)
    expect(rows[0]!.text()).toContain('crm_cloudify_no_address')
    expect(rows[0]!.text()).toContain('crm_cloudify_no_phone')
    expect(rows[0]!.get('.place').text()).toBe('crm_cloudify_province_unknown')

    // One line when both systems hold the same number, two when they differ.
    expect(rows[2]!.findAll('.phone').map(phone => phone.text())).toEqual(['000 000 0003crm_cloudify_phone_cloudify · crm_cloudify_phone_cqa'])
    expect(rows[3]!.findAll('.number').map(number => number.text())).toEqual(['0000000004', '0000000005'])

    expect(rows.map(row => row.get('.badge').text())).toEqual([
      'crm_cloudify_status_unconfigured', 'crm_cloudify_status_unconfigured', 'crm_cloudify_status_pending_qr', 'crm_cloudify_status_linked',
    ])
    expect(rows[3]!.get('.badge img').attributes('src')).toBe('https://zalo.test/4.jpg')
    expect(rows[2]!.get('.verify code').text()).toBe('verify 000000')
    await rows[2]!.get('[data-testid="cloudify-qr"]').trigger('click')
    expect(w.emitted('qr')![0]![0]).toMatchObject({ customer_code: 'DEMO-03', verify_token: '000000' })
  })

  it('filters by status, province and unaccented search together, and each count says what a click shows', async () => {
    const w = await list()
    expect(['all', 'linked', 'pending_qr', 'unconfigured'].map(name => count(w, name))).toEqual(['4', '1', '1', '2'])

    await province(w, '79').trigger('click')
    expect(province(w, '79').attributes('aria-pressed')).toBe('true')
    expect(codes(w)).toEqual(['DEMO-02 - Đen Mới', 'DEMO-03'])
    expect(['all', 'linked', 'pending_qr', 'unconfigured'].map(name => count(w, name))).toEqual(['2', '0', '1', '1'])

    await status(w, 'pending_qr').trigger('click')
    expect(codes(w)).toEqual(['DEMO-03'])
    expect(province(w, '01').classes()).toContain('is-empty')

    await w.get('[data-testid="cloudify-province-clear"]').trigger('click')
    await status(w, 'all').trigger('click')
    await w.get('[data-testid="cloudify-search"]').setValue('  den   moi ')
    expect(codes(w)).toEqual(['DEMO-02 - Đen Mới'])

    // Customers whose address names no province can be found too.
    await w.get('[data-testid="cloudify-search"]').setValue('')
    await province(w, 'unknown').trigger('click')
    expect(codes(w)).toEqual(['DEMO-01'])
    await w.get('[data-testid="cloudify-search"]').setValue('không có')
    expect(w.get('[data-testid="cloudify-empty"]').text()).toContain('crm_cloudify_no_match')
    await w.get('[data-testid="cloudify-empty"] button').trigger('click')
    expect(codes(w)).toHaveLength(4)
  })

  it('finds a phrase inside one field, not its words scattered over the row', async () => {
    const w = await list([
      customer('012 - BT', { address: '1 Đường Mẫu, Quận 7, Thành Phố Hồ Chí Minh' }),
      customer('082 - BT', { address: '2 Đường Mẫu, Phường 7, Quận Gò Vấp', cloudify_phone: '0912012777' }),
      customer('083', { name: 'Quận', address: '7 Đường Mẫu' }),
    ])
    await w.get('[data-testid="cloudify-search"]').setValue('quan 7')
    expect(codes(w)).toEqual(['012 - BT'])
    await w.get('[data-testid="cloudify-search"]').setValue('012 - bt')
    expect(codes(w)).toEqual(['012 - BT'])
  })

  it('pages ten at a time and starts over when a filter changes', async () => {
    const w = await list(Array.from({ length: 12 }, (_, index) => customer(`KH-${index + 1}`, index === 11 ? { cqa_phone: '0900000012', zalo_user_id: 'z' } : {})))
    expect(codes(w)).toHaveLength(10)
    expect(w.get('.foot').text()).toContain('"from":1,"to":10,"total":12')
    await w.findAll('nav button')[1]!.trigger('click')
    expect(codes(w)).toEqual(['KH-11', 'KH-12'])
    await status(w, 'linked').trigger('click')
    expect(codes(w)).toEqual(['KH-12'])
    expect(w.find('nav').exists()).toBe(false)
    await status(w, 'all').trigger('click')
    expect(w.get('nav').attributes('data-page')).toBe('1')
    // No address named a province: there is nothing to group by.
    expect(w.find('.provinces').exists()).toBe(false)
  })

  it('keeps five provinces in sight, the busiest first, and never hides the chosen one', async () => {
    const w = await list(['01', '04', '08', '11', '12', '14', '15', '79'].flatMap((code, index) =>
      Array.from({ length: 8 - index }, (_, n) => customer(`${code}-${n}`, { province: `Tỉnh ${code}`, province_code: code }))))
    const tiles = () => w.findAll('.tile:not(.toggle)').map(tile => tile.get('.tile-name').text())
    expect(tiles()).toEqual(['Tỉnh 01', 'Tỉnh 04', 'Tỉnh 08', 'Tỉnh 11', 'Tỉnh 12'])
    const toggle = w.get('[data-testid="cloudify-provinces-toggle"]')
    await toggle.trigger('click')
    expect(tiles()).toHaveLength(8)
    await province(w, '79').trigger('click')
    await toggle.trigger('click')
    expect(tiles()).toEqual(['Tỉnh 01', 'Tỉnh 04', 'Tỉnh 08', 'Tỉnh 11', 'Tỉnh 79'])
  })

  it('assigns a trimmed phone under the customer code when there is no name, then reloads', async () => {
    vi.mocked(api.post).mockResolvedValue({ data: {} })
    const w = await list()
    await w.findAll('[data-testid="cloudify-assign"]')[0]!.trigger('click')
    expect(w.get('.dialog').text()).toContain('DEMO-01')
    await w.get('[data-testid="cloudify-assign-phone"]').setValue(' 0000000001 ')
    // Enter and the button at once still save one time.
    await Promise.all([w.get('.dialog form').trigger('submit'), w.get('[data-testid="cloudify-assign-save"]').trigger('click')])
    await flushPromises()
    expect(api.post).toHaveBeenCalledExactlyOnceWith('/tenants/tenant/crm/cloudify-customers/assign-phone', {
      customer_code: 'DEMO-01', name: 'DEMO-01', phone_number: '0000000001',
    })
    expect(w.find('.dialog').exists()).toBe(false)
    expect(w.emitted('assigned')).toHaveLength(1)
    expect(api.get).toHaveBeenCalledTimes(2)
  })

  it('keeps the last good list when a reload fails, and offers a retry when there is none', async () => {
    const w = await list()
    vi.mocked(api.get).mockRejectedValueOnce(new Error('offline'))
    await w.get('[data-testid="cloudify-refresh"]').trigger('click')
    await flushPromises()
    expect(codes(w)).toHaveLength(4)
    expect(w.emitted('notify')).toEqual([['crm_cloudify_load_error', 'error']])

    vi.mocked(api.get).mockRejectedValueOnce(new Error('offline'))
    await w.setProps({ tenantId: 'other' })
    await flushPromises()
    expect(w.get('[role="alert"]').text()).toContain('crm_cloudify_load_error')
    await w.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(codes(w)).toHaveLength(4)
  })

  it('shows an empty list as empty, and no actions without edit rights', async () => {
    const empty = await list(null)
    expect(empty.get('[data-testid="cloudify-empty"]').text()).toContain('crm_cloudify_empty')
    empty.unmount()
    const w = await list(samples, false)
    expect(codes(w)).toHaveLength(4)
    expect(w.find('[data-testid="cloudify-assign"]').exists()).toBe(false)
  })
})

describe('Cloudify customers tab in CRM', () => {
  it.each([['admin', true], ['member', false]] as const)('opens for a %s and hands the QR to the shared dialog', async (role, canEdit) => {
    vi.mocked(api.get).mockImplementation(async url => ({ data: url.endsWith('/crm/cloudify-customers') ? samples : [] }))
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 401 })))
    const pinia = createPinia()
    useAuthStore(pinia).tenantPerms = role === 'admin' ? { role, permissions: {} } : { role, permissions: { crm: 'r' } }
    const windowItem = defineComponent({
      props: { value: String },
      setup: (props, { slots }) => () => props.value === 'cloudify_customers' ? h('div', slots.default?.()) : null,
    })
    wrapper = mount(CRM, {
      shallow: true,
      global: {
        plugins: [pinia], mocks: { $t: (key: string) => key },
        stubs: { ...stubs, VWindow: box(), VWindowItem: windowItem, CloudifyCustomers: false, ProvinceShape: true, IdentityAvatar: true },
      },
    })
    await flushPromises()
    expect(codes(wrapper)).toHaveLength(4)
    expect(wrapper.findAll('[data-testid="cloudify-assign"]')).toHaveLength(canEdit ? 4 : 0)
    await wrapper.get('[data-testid="cloudify-qr"]').trigger('click')
    expect(wrapper.get('.dialog').text()).toContain('verify 000000')
  })
})
