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
const autocomplete = defineComponent({
  props: ['modelValue', 'label', 'items', 'itemTitle', 'itemValue', 'disabled'],
  emits: ['update:modelValue'],
  setup: (props, { attrs, emit }) => () => h('select', {
    ...attrs,
    'aria-label': props.label,
    disabled: props.disabled,
    value: props.modelValue ?? '',
    onChange: (event: Event) => {
      const value = (event.target as HTMLSelectElement).value
      emit('update:modelValue', value ? Number(value) : null)
    },
  }, [
    h('option', { value: '' }, 'clear'),
    ...(props.items || []).map((item: Record<string, any>) => h(
      'option',
      { value: item[props.itemValue || 'value'] },
      item[props.itemTitle || 'title'],
    )),
  ]),
})
const global = {
  stubs: {
    VCard: container, VCardTitle: container, VCardSubtitle: container, VCardText: container,
    VCardActions: container, VChip: container, VAlert: container, VRow: container, VCol: container,
    VBtn: button, VDialog: container, VTextField: input, VAutocomplete: autocomplete, VSwitch: checkbox,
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
    expect(wrapper.text()).toContain('kiotviet_notice_unsaved')

    await wrapper.findAll('button').find(item => item.text() === 'kiotviet_save_verify')?.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/tenants/tenant/settings/kiotviet', payload)
    expect(secret.element.value).toBe('')
    expect(wrapper.text()).toContain('kiotviet_connected')
    expect(wrapper.text()).toContain('kiotviet_notice_saved')
    expect(wrapper.text()).not.toContain('kiotviet_notice_unsaved')
  } finally {
    wrapper.unmount()
  }
})

it.each([
  { change: 'nothing', field: '', value: '', notice: 'active' },
  { change: 'only the letter case of the retailer', field: 'kiotviet_retailer', value: 'Fixture', notice: 'active' },
  { change: 'the client secret', field: 'kiotviet_client_secret', value: 'new-secret', notice: 'replace' },
])('reports "$notice" when testing a saved connection after changing $change', async ({ field, value, notice }) => {
  vi.mocked(api.get).mockResolvedValue({ data: { connected: true, retailer: 'fixture', client_id: 'client' } })
  vi.mocked(api.post).mockResolvedValue({ data: { connected: true } })
  const wrapper = mount(KiotVietSettingsCard, { props: { tenantId: 'tenant' }, global })
  try {
    await flushPromises()
    if (field) await wrapper.get(`input[aria-label="${field}"]`).setValue(value)
    await wrapper.findAll('button').find(item => item.text() === 'test_connection')?.trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="kiotviet-notice"]').text()).toBe(`kiotviet_notice_${notice}`)

    await wrapper.get('input[aria-label="kiotviet_client_id"]').setValue('another-client')
    expect(wrapper.find('[data-testid="kiotviet-notice"]').exists()).toBe(false)
  } finally {
    wrapper.unmount()
  }
})

it('clears the assigned branch when the direct managed label is switched off', async () => {
  vi.mocked(api.get).mockResolvedValue({
    data: { revision: 'retailer-revision', assigned_branch_id: 17, branches: [{ id: 17, name: 'Hà Nội', code: 'HN' }] },
  })
  vi.mocked(api.put).mockResolvedValue({ data: { needs_management: false, kiotviet_branch_id: null } })
  const wrapper = mount(CustomerKiotVietDialog, {
    props: {
      modelValue: true, tenantId: 'tenant',
      customer: { id: 'crm', name: 'Customer', needs_management: true, kiotviet_branch_id: 17, kiotviet_branch_name: 'Hà Nội', kiotviet_branch_code: 'HN' },
    },
    global,
  })
  try {
    await flushPromises()
    await wrapper.get('input[type="checkbox"]').setValue(false)
    await wrapper.findAll('button').find(item => item.text() === 'save')?.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/tenants/tenant/crm/customers/crm/kiotviet', {
      needs_management: false, kiotviet_branch_id: 0,
    })
    expect(wrapper.emitted('saved')?.[0]?.[0]).toMatchObject({ needs_management: false, kiotviet_branch_id: null })
  } finally {
    wrapper.unmount()
  }
})

it('assigns a branch with its list revision for an inherited managed customer', async () => {
  vi.mocked(api.get).mockResolvedValue({
    data: { revision: 'retailer-revision', branches: [{ id: 22, name: 'Đà Nẵng', code: 'DN' }] },
  })
  vi.mocked(api.put).mockResolvedValue({
    data: { needs_management: false, managed_via_group: true, kiotviet_branch_id: 22, kiotviet_branch_name: 'Đà Nẵng', kiotviet_branch_code: 'DN' },
  })
  const wrapper = mount(CustomerKiotVietDialog, {
    props: {
      modelValue: true, tenantId: 'tenant',
      customer: { id: 'crm-inherited', name: 'Inherited', needs_management: false, managed_via_group: true },
    },
    global,
  })
  try {
    await flushPromises()
    expect(api.get).toHaveBeenCalledWith('/tenants/tenant/crm/kiotviet/branches', {
      params: { customer_id: 'crm-inherited' },
    })
    expect(wrapper.text()).toContain('kiotviet_managed_via_group_note')
    const branch = wrapper.get<HTMLSelectElement>('select[aria-label="kiotviet_branch"]')
    expect(branch.attributes('disabled')).toBeUndefined()
    await branch.setValue('22')
    await wrapper.findAll('button').find(item => item.text() === 'save')?.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/tenants/tenant/crm/customers/crm-inherited/kiotviet', {
      needs_management: false,
      kiotviet_branch_id: 22,
      kiotviet_branch_revision: 'retailer-revision',
    })
    expect(wrapper.emitted('saved')?.[0]?.[0]).toMatchObject({ managed_via_group: true })
  } finally {
    wrapper.unmount()
  }
})

it('omits the branch field when the list is unavailable so the existing assignment is preserved', async () => {
  vi.mocked(api.get).mockRejectedValue(new Error('offline'))
  vi.mocked(api.put).mockResolvedValue({
    data: { needs_management: true, kiotviet_branch_id: 17, kiotviet_branch_name: 'Hà Nội', kiotviet_branch_code: 'HN' },
  })
  const wrapper = mount(CustomerKiotVietDialog, {
    props: {
      modelValue: true, tenantId: 'tenant',
      customer: {
        id: 'crm-existing', name: 'Existing', needs_management: true,
        kiotviet_branch_id: 17, kiotviet_branch_name: 'Hà Nội', kiotviet_branch_code: 'HN',
      },
    },
    global,
  })
  try {
    await flushPromises()
    expect(wrapper.text()).toContain('kiotviet_branch_load_error')
    const saveButton = wrapper.findAll('button').find(item => item.text() === 'save')
    expect(saveButton?.attributes('disabled')).toBeUndefined()
    await saveButton?.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/tenants/tenant/crm/customers/crm-existing/kiotviet', {
      needs_management: true,
    })
  } finally {
    wrapper.unmount()
  }
})
