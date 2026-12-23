// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import { createI18n } from 'vue-i18n'
import CustomerApprovals, { type PendingCustomer } from '../components/crm/CustomerApprovals.vue'
import vietnamese from '../i18n/vi'

const stubs = {
  ...Object.fromEntries(['VCard', 'VIcon', 'VProgressLinear', 'VSkeletonLoader', 'VPagination'].map(name => [name, true])),
  VTextField: defineComponent({
    props: { modelValue: String },
    emits: ['update:modelValue'],
    setup: (props, { emit }) => () => h('input', {
      value: props.modelValue, onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value),
    }),
  }),
  VBtn: defineComponent({ setup: (_, { slots }) => () => h('button', slots.default?.()) }),
}
const hoursAgo = (hours: number) => new Date(Date.now() - hours * 3_600_000).toISOString()
const person = (id: string, status: string, extra: Partial<PendingCustomer> = {}): PendingCustomer =>
  ({ id, status, name: id, created_at: hoursAgo(50), updated_at: hoursAgo(2), ...extra })
const people = [
  person('Đặng Thu Hà', 'pending_verify', { verify_token: '482913', phone_number: '0920000010' }),
  person('Bùi Anh Tuấn', 'pending_approval', { zalo_user_id: '555001', phone_number: '0910000010' }),
  person('Cao Thị Yến', 'pending_approval', { zalo_user_id: '555002', updated_at: hoursAgo(30) }),
  person('Khách cũ', 'approved'),
]

let wrapper: VueWrapper
afterEach(() => {
  wrapper?.unmount()
  vi.unstubAllGlobals()
})
function render(props: Partial<{ customers: PendingCustomer[]; loading: boolean; canEdit: boolean }> = {}) {
  wrapper = mount(CustomerApprovals, {
    props: { customers: people, loading: false, canEdit: true, ...props },
    global: {
      plugins: [createI18n({ legacy: false, locale: 'vi', messages: { vi: vietnamese } })],
      stubs, renderStubDefaultSlot: true,
    },
  })
}
const names = () => wrapper.findAll('[data-testid="approvals-person"] strong').map(item => item.text())
const tile = (name: string) => wrapper.get(`[data-testid="approvals-status-${name}"]`)

it('puts who needs an approval first and gives each kind its own next step', async () => {
  render()
  expect(names()).toEqual(['Bùi Anh Tuấn', 'Cao Thị Yến', 'Đặng Thu Hà'])
  expect(['all', 'pending_approval', 'pending_verify'].map(name => tile(name).get('.status-count').text())).toEqual(['3', '2', '1'])
  // Waiting for more than a day stands out.
  expect(wrapper.findAll('.is-late')).toHaveLength(1)

  await wrapper.get('[data-testid="approvals-approve"]').trigger('click')
  await wrapper.get('[data-testid="approvals-qr"]').trigger('click')
  await wrapper.get('[data-testid="approvals-delete"]').trigger('click')
  expect(wrapper.emitted('approve')).toEqual([[people[1]]])
  expect(wrapper.emitted('qr')).toEqual([[people[0]]])
  expect(wrapper.emitted('delete')).toEqual([['Bùi Anh Tuấn']])
})

it('filters by step and by name without accents, phone or code', async () => {
  render()
  await tile('pending_verify').trigger('click')
  expect(names()).toEqual(['Đặng Thu Hà'])
  await wrapper.get('[data-testid="approvals-search"]').setValue('cao thi')
  expect(names()).toEqual([])
  await wrapper.get('[data-testid="approvals-empty"] button').trigger('click')
  expect(names()).toHaveLength(3)
  for (const [words, name] of [['cao thi', 'Cao Thị Yến'], ['0910000010', 'Bùi Anh Tuấn'], ['482913', 'Đặng Thu Hà']]) {
    await wrapper.get('[data-testid="approvals-search"]').setValue(words)
    expect(names()).toEqual([name])
  }
})

it('leaves a reader without actions and copies the activation message', async () => {
  const writeText = vi.fn().mockResolvedValue(undefined)
  vi.stubGlobal('navigator', { clipboard: { writeText } })
  render({ canEdit: false })
  expect(wrapper.find('[data-testid="approvals-approve"]').exists()).toBe(false)
  expect(wrapper.find('[data-testid="approvals-delete"]').exists()).toBe(false)
  await wrapper.get('[aria-label="Sao chép cú pháp kích hoạt của Đặng Thu Hà"]').trigger('click')
  expect(writeText).toHaveBeenCalledWith('verify 482913')
})
