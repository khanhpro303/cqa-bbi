// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import CustomerDebtBar from '../components/CustomerDebt/CustomerDebtBar.vue'
import CustomerDebtJob from '../components/CustomerDebt/CustomerDebtJob.vue'
import en from '../i18n/en'
import viMessages from '../i18n/vi'
import type { Job } from '../stores/jobs'
import { customerDebtDaysBetween, customerDebtOf, customerDebtParts, type CustomerDebtSnapshot, type CustomerDebtTotals } from '../utils/customer-debt'

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), view: vi.fn(), edit: vi.fn() }))
vi.mock('../api', () => ({ default: { get: mocks.get, post: mocks.post } }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ canView: mocks.view, canEdit: mocks.edit }) }))

function totals(values: Partial<CustomerDebtTotals>): CustomerDebtTotals {
  return {
    total_outstanding: 0, due_amount: 0, overdue_amount: 0, due_today_amount: 0, due_soon_amount: 0, future_amount: 0,
    unknown_due_amount: 0, credit_amount: 0, open_items: 0, overdue_items: 0,
    overdue_1_30: 0, overdue_31_60: 0, overdue_61_90: 0, overdue_over_90: 0, ...values,
  }
}

const late = { code: 'KH1', name: 'Minh Phát', oldest_due_date: '2026-10-27', totals: totals({ total_outstanding: 700, due_amount: 700, overdue_amount: 700, overdue_31_60: 700, open_items: 2, overdue_items: 2 }) }
const later = { code: 'KH2', name: 'Kim Ngân', totals: totals({ total_outstanding: 300, future_amount: 300, due_soon_amount: 100, open_items: 1 }) }
const paidAhead = { code: 'KH3', name: 'Gia Khang', totals: totals({ credit_amount: 50 }) }
const snapshot: CustomerDebtSnapshot = {
  report: {
    as_of: '2026-12-26', start_date: '2026-01-01', branch: 'HCM', currency: 'VND', upcoming_days: 7,
    totals: totals({ total_outstanding: 1000, due_amount: 700, overdue_amount: 700, overdue_31_60: 700, future_amount: 300, due_soon_amount: 100, credit_amount: 50, open_items: 3, overdue_items: 2 }),
    customers: [late, later, paidAhead],
  },
  snapshot_at: '2026-12-26T00:02:00Z',
  latest_run: { id: 'r1', status: 'success', started_at: '2026-12-26T00:00:00Z', finished_at: '2026-12-26T00:02:00Z' },
  config: { start_date: '2026-01-01', branch: 'HCM', currency: 'VND', account: '', include_dependent_branches: true, reminder_template: '', overdue_reminder_template: '', upcoming_reminder_template: '' },
}
const job = { id: 'j1', name: 'Công nợ', job_type: 'customer_debt_report', is_active: true, schedule_type: 'cron', schedule_cron: '0 7 * * *' } as Job

const Box = defineComponent({ setup: (_, { slots }) => () => h('div', slots.default?.()) })
const Field = defineComponent({
  name: 'SearchField',
  props: ['modelValue'],
  emits: ['update:modelValue'],
  template: '<input :value="modelValue">',
})
const Table = defineComponent({
  props: ['items', 'headers'],
  emits: ['click:row'],
  setup: (props, { slots, emit }) => () => h('div', (props.items as { code: string }[]).map(item => h('div', { class: 'row', key: item.code, onClick: (event: Event) => emit('click:row', event, { item }) },
    (props.headers as { key: string }[]).map(header => slots[`item.${header.key}`]?.({ item }))))),
})
const Button = defineComponent({ template: '<button><slot /></button>' })
const Chip = defineComponent({ template: '<span class="chip"><slot /></span>' })

async function mountJob(changes: Partial<Job> = {}) {
  const wrapper = mount(CustomerDebtJob, {
    props: { job: { ...job, ...changes }, tenantId: 't1' },
    global: {
      plugins: [createI18n({ legacy: false, locale: 'vi', messages: { vi: viMessages, en } })],
      stubs: {
        VCard: Box, VAlert: Box, VChipGroup: Box, VIcon: true, VSkeletonLoader: true, VBtn: Button, VChip: Chip, VTextField: Field, VDataTable: Table,
        CustomerDebtCustomerDialog: { props: ['customer', 'canSend'], template: '<div data-testid="dialog">{{ customer.code }} {{ canSend }}</div>' },
      },
    },
  })
  await flushPromises()
  return wrapper
}
type Mounted = Awaited<ReturnType<typeof mountJob>>
const rows = (wrapper: Mounted) => wrapper.findAll('.debt-table .row').map(row => row.text())
const group = (wrapper: Mounted, name: string) => wrapper.findAll('.debt-group').find(item => item.text().includes(name))!
const chips = (wrapper: Mounted) => wrapper.findAll('.debt-list .chip').map(chip => chip.text())

beforeEach(() => {
  mocks.get.mockReset().mockResolvedValue({ data: snapshot })
  mocks.post.mockReset().mockResolvedValue({ data: {} })
  mocks.view.mockReset().mockReturnValue(true)
  mocks.edit.mockReset().mockReturnValue(true)
})
afterEach(() => { document.body.innerHTML = '' })

describe('customer debt parts', () => {
  it('puts every open balance in exactly one part', () => {
    const all = snapshot.report!.totals
    const sum = customerDebtParts.reduce((total, part) => total + customerDebtOf(all, part.key), 0)
    expect(sum).toBe(all.total_outstanding)
    expect(customerDebtOf(totals({ future_amount: 0.3, due_soon_amount: 0.1 }), 'later_amount')).toBe(0.2)
    expect(customerDebtDaysBetween('2026-10-27', '2026-12-26')).toBe(60)
  })
})

describe('customer debt report page', () => {
  it('shows the figures, the breakdown and the readable schedule', async () => {
    const wrapper = await mountJob()
    const text = wrapper.text()
    expect(text).toContain('Hàng ngày lúc 07:00')
    expect(text).toContain('3 chứng từ của 2 khách')
    expect(text).toContain('70% tổng phải thu')
    expect(wrapper.findAllComponents(CustomerDebtBar)[0]!.findAll('.debt-part')).toHaveLength(3)
    expect(group(wrapper, 'Đến hạn sau 7 ngày tới').text()).toContain('20%')
    expect(group(wrapper, 'Quá hạn trên 90 ngày').attributes('disabled')).toBeDefined()
    expect(rows(wrapper)).toHaveLength(3)
    expect(rows(wrapper)[0]).toContain('60 ngày')
    wrapper.unmount()
  })

  it.each([
    ['0 8 * * 1-5', 'Thứ 2-6 lúc 08:00'],
    ['0 8 5 * *', 'Ngày 5 hàng tháng lúc 08:00'],
    ['0 */6 * * *', '0 */6 * * *'],
    ['0 8,14 * * *', '0 8,14 * * *'],
    ['30 8 * 1 *', '30 8 * 1 *'],
    ['0 8 * * 1-6', '0 8 * * 1-6'],
  ])('words the schedule %s only when the words are right', async (schedule_cron, expected) => {
    const wrapper = await mountJob({ schedule_cron })
    expect(wrapper.find('.info-grid').text()).toContain(expected)
    wrapper.unmount()
  })

  it('filters the customers by a group of the breakdown and gives them back', async () => {
    const wrapper = await mountJob()
    await group(wrapper, 'Quá hạn 31–60 ngày').trigger('click')
    expect(rows(wrapper)).toHaveLength(1)
    expect(rows(wrapper)[0]).toContain('KH1')
    expect(chips(wrapper)).toContain('Quá hạn 31–60 ngày(1)')
    expect(wrapper.findAll('.chip[aria-pressed="true"]').map(chip => chip.text())).toEqual(['Quá hạn 31–60 ngày(1)'])
    await group(wrapper, 'Quá hạn 31–60 ngày').trigger('click')
    expect(rows(wrapper)).toHaveLength(3)
    expect(chips(wrapper)).not.toContain('Quá hạn 31–60 ngày(1)')
    wrapper.unmount()
  })

  it('searches by name or code, and clearing the field gives the list back', async () => {
    const wrapper = await mountJob()
    const field = wrapper.findComponent(Field)
    field.vm.$emit('update:modelValue', 'kim')
    await flushPromises()
    expect(rows(wrapper)).toHaveLength(1)
    field.vm.$emit('update:modelValue', null)
    await flushPromises()
    expect(rows(wrapper)).toHaveLength(3)
    wrapper.unmount()
  })

  it('lets a reader open a customer but not run, configure or send', async () => {
    mocks.edit.mockReturnValue(false)
    const wrapper = await mountJob()
    expect(wrapper.find('.job-header').text()).toBe('Công nợTải lại')
    await wrapper.find('.debt-table .row').trigger('click')
    expect(wrapper.get('[data-testid="dialog"]').text()).toBe('KH1 false')
    wrapper.unmount()
  })

  it('asks for nothing without the right to view CRM', async () => {
    mocks.view.mockImplementation((resource: string) => resource !== 'crm')
    const wrapper = await mountJob()
    expect(mocks.get).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain(viMessages.debt_report_permission)
    expect(wrapper.find('.info-grid').exists()).toBe(false)
    wrapper.unmount()
  })

  it('keeps the last report in view when the newest run failed', async () => {
    mocks.get.mockResolvedValue({ data: { ...snapshot, latest_run: { ...snapshot.latest_run!, status: 'error', error_message: 'Cloudify lỗi 500' } } })
    const wrapper = await mountJob()
    expect(wrapper.text()).toContain('Cloudify lỗi 500')
    expect(rows(wrapper)).toHaveLength(3)
    wrapper.unmount()
  })
})
