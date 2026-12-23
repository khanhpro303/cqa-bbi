// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import api from '../api'
import LinkZaloPersonDialog from '../components/crm/LinkZaloPersonDialog.vue'
import UnverifiedPeople from '../components/crm/UnverifiedPeople.vue'
import type { UnverifiedPerson } from '../components/crm/unverifiedPeople'

vi.mock('../api', () => ({ default: { get: vi.fn(), post: vi.fn() } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string, params?: object) => params ? `${key} ${JSON.stringify(params)}` : key }) }))

const box = defineComponent({ setup: (_, { slots }) => () => h('div', [slots.default?.(), slots.append?.()]) })
const button = defineComponent({ setup: (_, { slots }) => () => h('button', slots.default?.()) })
const field = defineComponent({
  props: ['modelValue'], emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('input', {
    value: props.modelValue, onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value),
  }),
})
const pagination = defineComponent({
  props: ['modelValue', 'length'], emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('nav', Array.from({ length: props.length }, (_, index) =>
    h('button', { onClick: () => emit('update:modelValue', index + 1) }, String(index + 1)))),
})
const picker = defineComponent({ props: ['modelValue', 'items'], emits: ['update:modelValue'], setup: () => () => h('div') })
const stubs = {
  VCard: box, VCardTitle: box, VCardText: box, VCardActions: box, VAlert: box, VDialog: box, VBtnToggle: box, VBtn: button,
  VTextField: field, VPagination: pagination, VAutocomplete: picker, VSelect: true, VIcon: true, VSpacer: true, VExpandTransition: box,
  VProgressLinear: true,
}

const person = (index: number, extra: Partial<UnverifiedPerson> = {}): UnverifiedPerson => ({
  id: `p${index}`, name: `Người ${index}`, avatar: `https://zalo.test/${index}.jpg`, zalo_user_id: `90${index}`,
  channel_id: 'pz', channel_type: 'personal_zalo_import', groups: [{ id: 'g1', name: 'Đại lý A', zalo_group_id: '100' }], ...extra,
})
const list = (people: UnverifiedPerson[], props = {}) => mount(UnverifiedPeople, {
  props: { people, loading: false, failed: false, canLink: true, canInvite: true, ...props }, global: { stubs },
})

beforeEach(() => vi.clearAllMocks())
afterEach(() => { document.body.innerHTML = '' })

it('stays folded, then always shows one page of at most six people in a fixed area', async () => {
  const wrapper = list(Array.from({ length: 14 }, (_, index) => person(index + 1)))
  expect(wrapper.find('.person').exists()).toBe(false)
  expect(wrapper.findAll('.stack img')).toHaveLength(5)
  expect(wrapper.get('.more').text()).toBe('+9')

  await wrapper.get('[data-testid="unverified-toggle"]').trigger('click')
  const area = wrapper.get('.area').attributes('style')
  expect(wrapper.findAll('.person')).toHaveLength(6)
  await wrapper.findAll('nav button')[2]!.trigger('click')
  expect(wrapper.findAll('.person .name').map(name => name.text())).toEqual(['Người 13', 'Người 14'])
  expect(wrapper.get('.area').attributes('style')).toBe(area)

  // A search typed without marks starts again at page one, and paging stays visible.
  await wrapper.get('[data-testid="unverified-search"]').setValue('nguoi 12')
  expect(wrapper.findAll('.person')).toHaveLength(1)
  expect(wrapper.findAll('nav button')).toHaveLength(1)
  expect(wrapper.get('.area').attributes('style')).toBe(area)

  await wrapper.setProps({ people: [person(12)] })
  expect(wrapper.findAll('.person')).toHaveLength(1)
})

it('offers a direct link for personal Zalo, an activation code for the OA, and nothing without the right', async () => {
  const people = [person(1), person(2, { name: '', avatar: '', channel_id: 'oa', channel_type: 'zalo_oa' })]
  const wrapper = list(people)
  await wrapper.get('[data-testid="unverified-toggle"]').trigger('click')
  const actions = wrapper.findAll('.action')
  expect(actions.map(action => action.text())).toEqual(['crm_unverified_link', 'crm_unverified_invite'])
  expect(wrapper.findAll('.person .name')[1]!.text()).toBe('crm_unverified_no_name')
  await actions[0]!.trigger('click')
  await actions[1]!.trigger('click')
  expect(wrapper.emitted('link')).toEqual([[people[0]]])
  expect(wrapper.emitted('invite')).toEqual([[people[1]]])
  await wrapper.setProps({ canLink: false, canInvite: false })
  expect(wrapper.find('.action').exists()).toBe(false)
})

it('puts likely profiles first, blocks linked ones, and links with the group as evidence', async () => {
  vi.mocked(api.get).mockImplementation(async url => ({ data: url.endsWith('/options')
    ? { staff: [{ id: 's1', name: 'Nhân viên' }], customers: [
        { id: 'c1', name: 'Shop khác', customer_code: 'S001' },
        { id: 'c2', name: 'Đã gắn', customer_code: 'S079' },
        { id: 'c3', name: 'Đại lý S079', customer_code: 'S079' },
        { id: 'c4', name: 'Anh Nguyễn Nam', customer_code: 'S004' },
      ] }
    : [{ kind: 'customer', target_id: 'c2', verified_at: '2026-12-01T00:00:00Z' }] }))
  const wrapper = mount(LinkZaloPersonDialog, {
    props: { modelValue: true, tenantId: 'tenant', person: person(1, { name: 'Nguyen Nam' }), groupCodes: ['S079'] }, global: { stubs },
  })
  await flushPromises()
  const target = wrapper.getComponent(picker)
  expect(target.props('items').map((item: { value: string }) => item.value)).toEqual(['c3', 'c4', 'c1', 'c2'])
  expect(target.props('items')[3].props.disabled).toBe(true)

  target.vm.$emit('update:modelValue', 'c4')
  await flushPromises()
  vi.mocked(api.post).mockRejectedValueOnce({ isAxiosError: true, response: { data: { error: 'personal_zalo_account_not_connected' } } })
  await wrapper.get('[data-testid="link-person-save"]').trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain('personal_zalo_account_not_connected')
  expect(wrapper.emitted('linked')).toBeUndefined()

  vi.mocked(api.post).mockResolvedValueOnce({ data: {} })
  await wrapper.get('[data-testid="link-person-save"]').trigger('click')
  await flushPromises()
  expect(api.post).toHaveBeenLastCalledWith('/tenants/tenant/channels/pz/personal-zalo/identity-links/approve-customer', {
    contact_id: '901', contact_group_id: '100', target_id: 'c4',
  })
  expect(wrapper.emitted('linked')).toEqual([['Nguyen Nam']])
  expect(wrapper.emitted('update:modelValue')).toEqual([[false]])
})
