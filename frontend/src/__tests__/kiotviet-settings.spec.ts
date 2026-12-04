// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import api from '../api'
import CustomerKiotVietDialog from '../components/crm/CustomerKiotVietDialog.vue'
import KiotVietSettingsCard from '../components/settings/KiotVietSettingsCard.vue'

vi.mock('../api', () => ({ default: { get: vi.fn(), post: vi.fn(), put: vi.fn() } }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ tenantPerms: { role: 'owner' } }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key, locale: { value: 'vi' } }) }))

const container = defineComponent({
  setup: (_, { slots }) => () => h('div', slots.default?.()),
})
const button = defineComponent({
  setup: (_, { attrs, slots }) => () => h('button', attrs, slots.default?.()),
})
const input = defineComponent({
  props: ['modelValue', 'label'],
  emits: ['update:modelValue'],
  setup: (props, { attrs, emit }) => () => h('input', {
    ...attrs,
    'aria-label': props.label,
    value: props.modelValue,
    onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value),
  }),
})
const checkbox = defineComponent({
  props: ['modelValue'],
  emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('input', {
    type: 'checkbox',
    checked: props.modelValue,
    onChange: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).checked),
  }),
})
const global = {
  stubs: {
    VCard: container, VCardTitle: container, VCardSubtitle: container, VCardText: container,
    VCardActions: container, VChip: container, VAlert: container, VRow: container, VCol: container,
    VBtn: button, VDialog: container, VTextField: input, VSwitch: checkbox,
    VIcon: true, VSpacer: true, VSkeletonLoader: true,
  },
}
afterEach(() => vi.resetAllMocks())

it('tests credentials separately from saving and clears the secret after a successful save', async () => {
  vi.mocked(api.get).mockResolvedValue({ data: { connected: false } })
  vi.mocked(api.post).mockResolvedValue({ data: { connected: true } })
  vi.mocked(api.put).mockResolvedValue({ data: { connected: true, retailer: 'fixture', client_id: 'client' } })
  const wrapper = mount(KiotVietSettingsCard, { props: { tenantId: 'tenant' }, global })
  try {
    await flushPromises()
    await wrapper.get('input[aria-label="kiotviet_retailer"]').setValue('fixture')
    await wrapper.get('input[aria-label="kiotviet_client_id"]').setValue('client')
    const secret = wrapper.get<HTMLInputElement>('input[aria-label="kiotviet_client_secret"]')
    await secret.setValue('fixture-secret')
    const payload = { retailer: 'fixture', client_id: 'client', client_secret: 'fixture-secret' }
    await wrapper.findAll('button').find(item => item.text() === 'test_connection')?.trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/tenants/tenant/settings/kiotviet/test', payload)
    expect(api.put).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('kiotviet_test_ok')

    await wrapper.findAll('button').find(item => item.text() === 'kiotviet_save_verify')?.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/tenants/tenant/settings/kiotviet', payload)
    expect(secret.element.value).toBe('')
    expect(wrapper.text()).toContain('kiotviet_connected')
  } finally {
    wrapper.unmount()
  }
})

it('removes the linked code when the managed customer label is switched off', async () => {
  vi.mocked(api.put).mockResolvedValue({ data: { needs_management: false, kiotviet_customer_code: '' } })
  const wrapper = mount(CustomerKiotVietDialog, {
    props: {
      modelValue: true, tenantId: 'tenant',
      customer: { id: 'crm', name: 'Customer', needs_management: true, kiotviet_customer_code: 'KH001' },
    },
    global,
  })
  try {
    await wrapper.get('input[type="checkbox"]').setValue(false)
    await wrapper.findAll('button').find(item => item.text() === 'save')?.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/tenants/tenant/crm/customers/crm/kiotviet', {
      needs_management: false, kiotviet_customer_code: '',
    })
    expect(wrapper.emitted('saved')?.[0]).toEqual([
      { id: 'crm', name: 'Customer', needs_management: false, kiotviet_customer_code: '' },
    ])
  } finally {
    wrapper.unmount()
  }
})

it('keeps KiotViet code editable for an inherited managed customer without setting the direct label', async () => {
  vi.mocked(api.put).mockResolvedValue({
    data: { needs_management: false, managed_via_group: true, kiotviet_customer_code: 'KV002' },
  })
  const wrapper = mount(CustomerKiotVietDialog, {
    props: {
      modelValue: true, tenantId: 'tenant',
      customer: { id: 'crm-inherited', name: 'Inherited', needs_management: false, managed_via_group: true },
    },
    global,
  })
  try {
    expect(wrapper.text()).toContain('kiotviet_managed_via_group_note')
    const code = wrapper.get<HTMLInputElement>('input[aria-label="kiotviet_customer_code"]')
    expect(code.attributes('disabled')).toBeUndefined()
    await code.setValue('KV002')
    await wrapper.findAll('button').find(item => item.text() === 'save')?.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/tenants/tenant/crm/customers/crm-inherited/kiotviet', {
      needs_management: false, kiotviet_customer_code: 'KV002',
    })
    expect(wrapper.emitted('saved')?.[0]?.[0]).toMatchObject({ managed_via_group: true })
  } finally {
    wrapper.unmount()
  }
})
