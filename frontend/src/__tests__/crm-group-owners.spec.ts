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
    onClick: () => emit('update:modelValue', ['guest-2']),
  }, 'pick'),
})
const global = {
  stubs: {
    VCard: container, VCardTitle: container, VCardText: container, VCardActions: container, VAlert: container,
    VDialog: container, VBtn: button, VAutocomplete: autocomplete, VIcon: true, VSpacer: true,
  },
}

afterEach(() => vi.resetAllMocks())

it('loads owner candidates, previews the configured template and saves a private-only guest', async () => {
  vi.mocked(api.get).mockResolvedValue({ data: {
    owners: [{ customer_id: 'c1', name: 'Anh Chủ', customer_code: 'S01', zalo_user_id: '', reach: [], private_only: false }],
    candidates: [
      { id: 'c1', name: 'Anh Chủ', customer_code: 'S01', private_only: false },
      { id: 'guest-2', name: 'Chị Chủ Nhóm', private_only: true },
    ],
    max: 10,
    preview: {
      created: 'TIN RIÊNG THEO CẤU HÌNH\nĐơn DH-MAU-001 có tổng 250.000',
      updated: 'MẪU ĐƠN ĐƯỢC SỬA TỪ AI ENGINES',
    },
    status: { watch_enabled: true, owner_notify_enabled: true, payment_qr: false },
  } })
  vi.mocked(api.put).mockResolvedValue({ data: {
    owners: [{ customer_id: 'guest-2', name: 'Chị Chủ Nhóm', customer_code: '', zalo_user_id: '', reach: ['Zalo cá nhân: CSKH'], private_only: true }],
    candidates: [{ id: 'guest-2', name: 'Chị Chủ Nhóm', private_only: true }],
    max: 10,
    preview: { created: 'TIN RIÊNG THEO CẤU HÌNH', updated: '' },
    status: {},
  } })
  const wrapper = mount(CRMGroupOwnersDialog, {
    props: { modelValue: true, tenantId: 'tenant', group: { id: 'g1', name: 'Nhóm S01' } },
    global,
  })
  try {
    await flushPromises()
    expect(api.get).toHaveBeenCalledTimes(1)
    expect(api.get).toHaveBeenCalledWith('/tenants/tenant/crm/groups/g1/owners')
    const picker = wrapper.get('[data-testid="owners-select"]')
    expect(picker.attributes('data-items')).toBe('Anh Chủ · S01 · Đã xác thực|Chị Chủ Nhóm · Chỉ nhận tin riêng')
    expect(wrapper.text()).toContain('CQA sẽ báo nhân viên')
    expect(wrapper.text()).toContain('không kèm QR')
    expect(wrapper.get('[data-testid="owner-preview"]').text()).toContain('TIN RIÊNG THEO CẤU HÌNH')
    expect(wrapper.text()).toContain('MẪU ĐƠN ĐƯỢC SỬA TỪ AI ENGINES')
    await picker.trigger('click')
    await wrapper.get('[data-testid="owners-save"]').trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/tenants/tenant/crm/groups/g1/owners', { customer_ids: [], guest_ids: ['guest-2'] })
    expect(wrapper.emitted('saved')?.[0]).toEqual(['g1', 1])
    expect(wrapper.text()).toContain('Zalo cá nhân: CSKH')
    expect(wrapper.text()).toContain('(chỉ nhận tin riêng)')
  } finally {
    wrapper.unmount()
  }
})

it('does not apply a late response from the previously selected group', async () => {
  let resolveFirst!: (value: any) => void
  const first = new Promise(resolve => { resolveFirst = resolve })
  vi.mocked(api.get).mockImplementation(async (url: string) => {
    if (url.includes('/g1/')) return first as any
    return { data: {
      owners: [], candidates: [{ id: 'c2', name: 'Nhóm mới', private_only: false }], max: 10,
      preview: { created: 'MẪU NHÓM MỚI', updated: '' }, status: {},
    } }
  })
  const wrapper = mount(CRMGroupOwnersDialog, {
    props: { modelValue: true, tenantId: 'tenant', group: { id: 'g1', name: 'Nhóm cũ' } },
    global,
  })
  try {
    await wrapper.setProps({ group: { id: 'g2', name: 'Nhóm mới' } })
    await flushPromises()
    expect(wrapper.text()).toContain('MẪU NHÓM MỚI')
    resolveFirst({ data: {
      owners: [], candidates: [{ id: 'old', name: 'Nhóm cũ', private_only: false }], max: 10,
      preview: { created: 'MẪU NHÓM CŨ', updated: '' }, status: {},
    } })
    await flushPromises()
    expect(wrapper.text()).not.toContain('MẪU NHÓM CŨ')
    expect(wrapper.get('[data-testid="owners-select"]').attributes('data-items')).toContain('Nhóm mới')
  } finally {
    wrapper.unmount()
  }
})
