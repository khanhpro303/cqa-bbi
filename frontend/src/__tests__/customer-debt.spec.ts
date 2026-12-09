// @vitest-environment happy-dom
import { flushPromises, shallowMount } from '@vue/test-utils'
import { defineComponent, nextTick } from 'vue'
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

const DocumentTableStub = defineComponent({
  props: ['items'],
  template: '<div><div v-for="item in items" :key="item.document_number"><slot name="item.document_number" :item="item" /></div></div>',
})

function mountDialog(canSend = true) {
  return shallowMount(CustomerDebtCustomerDialog, {
    props: { customer, base, currency: 'VND', canSend },
    global: {
      mocks: { $t: (key: string) => key },
      renderStubDefaultSlot: true,
      stubs: {
        VBtn: ButtonStub,
        VSelect: SelectStub,
        VDataTable: DocumentTableStub,
        VAlert: true,
        VCard: true,
        VCardActions: true,
        VCardSubtitle: true,
        VCardText: true,
        VCardTitle: true,
        VDialog: true,
        VDivider: true,
        VIcon: true,
        VProgressLinear: true,
        VSpacer: true,
      },
    },
  })
}

const statement = {
  customer: { ...customer, documents: [{ document_number: 'BH001', balance: 1000, status: 'overdue' }] },
  from_date: '2026-01-01',
  as_of: '2026-12-08',
  currency: 'USD',
}

function previewResponse(recipients = [{ id: 'crm-a', label: 'CRM A' }]) {
  return {
    data: {
      ...statement,
      recipients,
      preview_token: 'proof-from-preview',
      message: 'Mẫu nhắc',
      filename: 'Cong-no.xlsx',
    },
  }
}

describe('customer debt details and reminders', () => {
  const post = vi.mocked(api.post)
  const get = vi.mocked(api.get)
  beforeEach(() => {
    post.mockReset()
    get.mockReset()
  })

  it('opens with documents and the reminder and sends only after group selection and confirmation', async () => {
    let resolvePreview!: (response: ReturnType<typeof previewResponse>) => void
    post.mockReturnValueOnce(new Promise(resolve => { resolvePreview = resolve }))
    post.mockResolvedValueOnce({ data: { status: 'sent' } })
    const wrapper = mountDialog()
    const button = (label: string) => wrapper.findAll('button').find(button => button.text() === label)
    expect(button('debt_confirm_send')).toBeUndefined()
    await nextTick()
    expect(wrapper.get('[role="status"]').text()).toBe('debt_loading_details')
    resolvePreview(previewResponse())
    await flushPromises()
    expect(post).toHaveBeenCalledExactlyOnceWith(`${base}/reminder/preview`, { customer_code: customer.code }, expect.anything())
    expect(get).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('BH001')
    expect(wrapper.text()).toContain('Mẫu nhắc')
    expect(button('debt_preview')).toBeUndefined()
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

  it('shows documents and omits send when the report found no verified recipient', async () => {
    post.mockResolvedValueOnce(previewResponse([]))
    const wrapper = mountDialog()
    await flushPromises()
    expect(wrapper.text()).toContain('BH001')
    expect(wrapper.text()).toContain('debt_no_recipient')
    expect(wrapper.text()).not.toContain('debt_confirm_send')
    expect(post).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('shows document details to readers without requesting the reminder', async () => {
    get.mockResolvedValueOnce({ data: statement })
    const wrapper = mountDialog(false)
    await flushPromises()
    expect(get).toHaveBeenCalledExactlyOnceWith(`${base}/details`, {
      params: { customer_code: customer.code },
      signal: expect.any(AbortSignal),
    })
    expect(post).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('BH001')
    expect(wrapper.text()).toContain('debt_download_excel')
    expect(wrapper.text()).not.toContain('debt_preview')
    expect(wrapper.text()).not.toContain('debt_confirm_send')
    wrapper.unmount()
  })

  it('still shows documents if reminder preparation fails and allows retrying', async () => {
    post.mockRejectedValueOnce({ response: { data: { message: 'Lỗi kiểm tra nhóm' } } })
    get.mockResolvedValueOnce({ data: statement })
    post.mockResolvedValueOnce(previewResponse())
    const wrapper = mountDialog()
    await flushPromises()
    expect(wrapper.text()).toContain('BH001')
    expect(wrapper.text()).toContain('Lỗi kiểm tra nhóm')
    expect(wrapper.text()).not.toContain('debt_confirm_send')
    await wrapper.findAll('button').find(button => button.text() === 'debt_reload_details')!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Mẫu nhắc')
    expect(wrapper.text()).not.toContain('Lỗi kiểm tra nhóm')
    wrapper.unmount()
  })

  it('shows a Cloudify failure without automatically repeating the same request', async () => {
    post.mockRejectedValueOnce({ response: { data: { error: 'debt_unavailable', message: 'Cloudify lỗi' } } })
    const wrapper = mountDialog()
    await flushPromises()
    expect(wrapper.text()).toContain('Cloudify lỗi')
    expect(wrapper.text()).toContain('debt_reload_details')
    expect(get).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('prompts to reload details when the reviewed statement is stale', async () => {
    post.mockResolvedValueOnce(previewResponse())
    post.mockRejectedValueOnce({ response: { data: { error: 'preview_changed', message: 'Hãy xem trước lại.' } } })
    const wrapper = mountDialog()
    await flushPromises()
    await wrapper.get('select').setValue('crm-a')
    await wrapper.findAll('button').find(button => button.text() === 'debt_confirm_send')!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('debt_preview_stale')
    expect(wrapper.text()).toContain('debt_reload_details')
    expect(wrapper.text()).toContain('BH001')
    expect(wrapper.text()).not.toContain('debt_confirm_send')
    wrapper.unmount()
  })

  it('keeps the document table when a successful response has no reminder', async () => {
    post.mockResolvedValueOnce({ data: statement })
    const wrapper = mountDialog()
    await flushPromises()
    expect(wrapper.text()).toContain('BH001')
    expect(wrapper.text()).toContain('debt_no_reminder')
    expect(wrapper.text()).not.toContain('debt_confirm_send')
    wrapper.unmount()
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
