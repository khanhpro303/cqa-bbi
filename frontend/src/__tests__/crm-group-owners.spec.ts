// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import api from '../api'
import CRMGroupOwnersDialog from '../components/crm/CRMGroupOwnersDialog.vue'

vi.mock('../api', () => ({ default: { get: vi.fn(), put: vi.fn() } }))

const container = defineComponent({ setup: (_, { slots }) => () => h('div', slots.default?.()) })
const button = defineComponent({
  setup: (_, { attrs, slots }) => () => h('button', attrs, slots.default?.()),
})
const autocomplete = defineComponent({
  props: ['modelValue', 'items'],
  emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('button', {
    'data-items': props.items.map((item: { title: string }) => item.title).join('|'),
    onClick: () => emit('update:modelValue', ['c2']),
  }, 'pick'),
})
const global = {
  stubs: {
    VCard: container, VCardTitle: container, VCardText: container, VCardActions: container, VAlert: container,
    VDialog: container, VBtn: button, VAutocomplete: autocomplete, VIcon: true, VSpacer: true,
  },
}

afterEach(() => vi.resetAllMocks())

it('loads verified customers, shows how owners are reached and saves the new owners', async () => {
  vi.mocked(api.get).mockImplementation(async (url: string) => {
    if (url.endsWith('/owners')) {
      return { data: {
        owners: [{ customer_id: 'c1', name: 'Anh Chủ', customer_code: 'S01', zalo_user_id: '', reach: [] }],
        max: 10, prefix: '[THÔNG BÁO TỰ ĐỘNG]', status: { watch_enabled: true, owner_notify_enabled: true, payment_qr: false },
      } }
    }
    return { data: [{ id: 'c1', name: 'Anh Chủ', customer_code: 'S01' }, { id: 'c2', name: 'Chị Chủ', customer_code: 'S02' }] }
  })
  vi.mocked(api.put).mockResolvedValue({ data: {
    owners: [{ customer_id: 'c2', name: 'Chị Chủ', customer_code: 'S02', zalo_user_id: 'z2', reach: ['Zalo OA'] }],
    max: 10, prefix: '[THÔNG BÁO TỰ ĐỘNG]', status: {},
  } })
  const wrapper = mount(CRMGroupOwnersDialog, {
    props: { modelValue: true, tenantId: 'tenant', group: { id: 'g1', name: 'Nhóm S01' } },
    global,
  })
  try {
    await flushPromises()
    expect(api.get).toHaveBeenCalledWith('/tenants/tenant/crm/customers', { params: { status: 'approved' } })
    const picker = wrapper.get('[data-testid="owners-select"]')
    expect(picker.attributes('data-items')).toBe('Anh Chủ · S01|Chị Chủ · S02')
    expect(wrapper.text()).toContain('CQA sẽ báo nhân viên')
    expect(wrapper.text()).toContain('không kèm QR')
    await picker.trigger('click')
    await wrapper.get('[data-testid="owners-save"]').trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/tenants/tenant/crm/groups/g1/owners', { customer_ids: ['c2'] })
    expect(wrapper.emitted('saved')?.[0]).toEqual(['g1', 1])
    expect(wrapper.text()).toContain('Zalo OA')
  } finally {
    wrapper.unmount()
  }
})
