// @vitest-environment happy-dom
import { flushPromises, shallowMount } from '@vue/test-utils'
import { defineComponent } from 'vue'
import { describe, expect, it, vi, beforeEach } from 'vitest'
import CustomerDebtCustomerDialog from '../components/CustomerDebt/CustomerDebtCustomerDialog.vue'
import { customerDebtConfigProblem, defaultCustomerDebtConfig, type CustomerDebtCustomer } from '../utils/customer-debt'

vi.mock('../api', () => ({ default: { post: vi.fn(), get: vi.fn() } }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string) => key, locale: { value: 'vi' } }),
}))

import api from '../api'

const customer: CustomerDebtCustomer = {
  code: 'KH001 - Khách mẫu',
  name: 'Khách mẫu',
  totals: {
    total_outstanding: 3000, due_amount: 1000, overdue_amount: 1000, due_today_amount: 0, due_soon_amount: 2000,
    future_amount: 2000, unknown_due_amount: 0, credit_amount: 0, open_items: 2, overdue_items: 1,
    overdue_1_30: 1000, overdue_31_60: 0, overdue_61_90: 0, overdue_over_90: 0,
  },
}

const base = '/tenants/t1/jobs/j1/customer-debt'
const SelectStub = defineComponent({
  props: ['modelValue'],
  emits: ['update:modelValue'],
  template: '<select :value="modelValue" @change="$emit(\'update:modelValue\', $event.target.value)"><option value="">—</option><option value="crm-a">A</option></select>',
})
const ButtonStub = defineComponent({
  props: { disabled: Boolean },
  template: '<button :disabled="disabled"><slot /></button>',
})

function mountDialog(canSend = true) {
  return shallowMount(CustomerDebtCustomerDialog, {
    props: { customer, base, currency: 'VND', canSend },
    global: {
      mocks: { $t: (key: string) => key },
      renderStubDefaultSlot: true,
      stubs: { VBtn: ButtonStub, VSelect: SelectStub },
    },
  })
}

function previewResponse(recipients = [{ id: 'crm-a', label: 'CRM A' }]) {
  return {
    data: {
      customer,
      recipients,
      preview_token: 'proof-from-preview',
      message: 'Mẫu nhắc',
      filename: 'Cong-no.xlsx',
      from_date: '2026-01-01',
      as_of: '2026-12-08',
      currency: 'USD',
    },
  }
}

describe('customer debt reminder controls', () => {
  const post = vi.mocked(api.post)
  beforeEach(() => post.mockReset())

  it('sends only a confirmed preview to the selected verified group', async () => {
    post.mockResolvedValueOnce(previewResponse())
    post.mockResolvedValueOnce({ data: { status: 'sent' } })
    const wrapper = mountDialog()
    const button = (label: string) => wrapper.findAll('button').find(button => button.text() === label)
    expect(button('debt_confirm_send')).toBeUndefined()
    await button('debt_preview')!.trigger('click')
    await flushPromises()
    expect(post).toHaveBeenCalledWith(`${base}/reminder/preview`, { customer_code: customer.code }, expect.anything())
    expect(button('debt_confirm_send')!.attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain(new Intl.NumberFormat('vi', { style: 'currency', currency: 'USD', minimumFractionDigits: 0, maximumFractionDigits: 2 }).format(3000))
    await wrapper.get('select').setValue('crm-a')
    await button('debt_confirm_send')!.trigger('click')
    await flushPromises()
    expect(post).toHaveBeenCalledTimes(2)
    expect(post).toHaveBeenLastCalledWith(`${base}/reminder/send`, {
      preview_token: 'proof-from-preview',
      recipient_id: 'crm-a',
    }, expect.anything())
    expect(button('debt_confirm_send')).toBeUndefined()
    wrapper.unmount()
  })

  it('never offers send when the report found no verified recipient or access', async () => {
    post.mockResolvedValueOnce(previewResponse([]))
    const wrapper = mountDialog()
    await wrapper.findAll('button').find(button => button.text() === 'debt_preview')!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('debt_no_recipient')
    expect(wrapper.text()).not.toContain('debt_confirm_send')
    expect(post).toHaveBeenCalledTimes(1)
    wrapper.unmount()
    const readOnly = mountDialog(false)
    expect(readOnly.text()).not.toContain('debt_preview')
    expect(readOnly.text()).toContain('debt_download_excel')
    readOnly.unmount()
  })
})

describe('customer debt task settings', () => {
  it('validates Cloudify coverage and all reminder variants', () => {
    const config = defaultCustomerDebtConfig()
    expect(customerDebtConfigProblem(config)).toBe('debt_validation_start')
    config.start_date = '2020-01-01'
    config.overdue_reminder_template = 'Nợ quá hạn {{overdue_amount}}'
    config.upcoming_reminder_template = 'Sắp đến hạn {{due_soon_amount}}'
    config.reminder_template = 'Đến hạn {{customer_name}}, số dư có {{credit_amount}}'
    expect(customerDebtConfigProblem(config)).toBe('')
    config.upcoming_reminder_template = 'Còn {{days_until_due}} ngày, hạn {{next_due_date}}, nợ cuối kỳ {{closing_balance}}'
    expect(customerDebtConfigProblem(config)).toBe('')
    config.upcoming_days = 91
    expect(customerDebtConfigProblem(config)).toBe('debt_validation_upcoming_days')
    config.upcoming_days = 14
    config.upcoming_reminder_template = '{{wrong_variable}}'
    expect(customerDebtConfigProblem(config)).toBe('debt_validation_template_token')
  })
})
