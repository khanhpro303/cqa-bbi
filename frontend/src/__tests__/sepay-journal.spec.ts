// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useAuthStore } from '../stores/auth'
import SePayJournal from '../components/ops-report/SePayJournal.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), delete: vi.fn(), put: vi.fn() }))
vi.mock('../api', () => ({ default: api }))

const account = { gateway: 'VCB', account_number: '001234' }
const tx = { ...account, id: 'tx-1', sepay_id: 42, transaction_date: '2026-12-16T00:30:00Z',
  transfer_type: 'in', transfer_amount: 500000, content: 'Thanh toán đơn hàng' }
const data = { transactions: [tx], page: 1, page_size: 20, totals: { money_in: 500000, money_out: 0, transaction_count: 1 } }

async function render(owner: boolean, settings = false, journal: object = data) {
  vi.stubGlobal("localStorage", { getItem: () => null })
  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms.role = owner ? 'owner' : 'member'
  api.get.mockResolvedValue({ data: structuredClone(journal) }) // saving changes the row in place
  const wrapper = mount(SePayJournal, {
    props: { tenantId: 'demo', account: settings ? account : undefined },
    global: {
      plugins: [pinia],
      renderStubDefaultSlot: true,
      stubs: Object.fromEntries(['VBtn', 'VIcon', 'VCard', 'VTextField', 'VSelect', 'VProgressLinear',
        'VAlert', 'VDialog', 'VSnackbar', 'VSpacer', 'VPagination', 'VAutocomplete', 'VCheckbox'].map(name => [name, true])),
    },
  })
  await flushPromises()
  return wrapper
}

afterEach(() => { vi.resetAllMocks(); vi.unstubAllGlobals() })

describe('SePay journal', () => {
  it('shows the bank logo and signed amount but hides deletion for readers', async () => {
    const wrapper = await render(false)
    expect(api.get).toHaveBeenCalledWith('/tenants/demo/ops-reports/sepay/transactions', expect.anything())
    expect(wrapper.get('.entry img').attributes('alt')).toMatch(/Vietcombank/i)
    expect(wrapper.get('.amount').text()).toContain('+500.000')
    expect(wrapper.find('.remove').exists()).toBe(false)
    wrapper.unmount()
  })

  it.each([true, false])('confirms a single deletion and refreshes the list (settings=%s)', async settings => {
    const wrapper = await render(true, settings)
    if (settings) expect(api.get).toHaveBeenCalledWith('/tenants/demo/settings/sepay/transactions',
      { params: expect.objectContaining({ ...account, sub_account: '' }) })
    await wrapper.get('.remove').trigger('click')
    expect(api.delete).not.toHaveBeenCalled()
    const dialog = wrapper.get('v-dialog-stub')
    expect(dialog.text()).toContain('Mã SePay #42')
    api.get.mockResolvedValueOnce({ data: { ...data, transactions: [], totals: { transaction_count: 0, money_in: 0, money_out: 0 } } })
    await dialog.get('v-btn-stub[color="error"]').trigger('click')
    await flushPromises()
    expect(api.delete).toHaveBeenCalledWith('/tenants/demo/settings/sepay/transactions/tx-1')
    expect(wrapper.emitted('deleted')).toHaveLength(1)
    expect(wrapper.find('.entry').exists()).toBe(false)
    wrapper.unmount()
  })

  it('confirms a suggested customer and updates the row', async () => {
    const wrapper = await render(true)
    expect(wrapper.get('.set-customer').text()).toBe('Gắn khách')
    wrapper.unmount()

    const suggested = { ...tx, suggested_customer_code: 'S101 - Helmets4u', suggested_customer_name: 'Helmets4u' }
    const second = await render(true, false, { ...data, transactions: [suggested] })
    expect(second.get('.customer').text()).toContain('Gợi ý: S101 - Helmets4u')
    expect(second.find('.confirmed').exists()).toBe(false)
    await second.get('.set-customer').trigger('click')
    api.put.mockResolvedValueOnce({ data: { customer_code: 'S101 - Helmets4u', customer_name: 'Helmets4u',
      customer_source: 'manual', customer_confirmed_by: 'Nhung', customer_confirmed_at: '2026-12-23T03:00:00Z' } })
    await second.get('.save').trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/tenants/demo/ops-reports/sepay/transactions/tx-1/customer', { customer_code: 'S101 - Helmets4u' })
    expect(second.get('.confirmed').text()).toContain('S101 - Helmets4u')
    expect(second.get('.confirmed').attributes('title')).toMatch(/^Nhung chọn trong nhật ký lúc/)
    expect(second.find('.save').exists()).toBe(false)
    second.unmount()
  })

  it('records money that is no customer\'s, with what it is', async () => {
    const wrapper = await render(true)
    await wrapper.get('.set-customer').trigger('click')
    await wrapper.getComponent('.not-customer').setValue(true)
    expect(wrapper.find('v-autocomplete-stub').exists()).toBe(false)
    await wrapper.get('.save').trigger('click')
    expect(api.put).not.toHaveBeenCalled() // the reason is missing
    await wrapper.getComponent('.reason').setValue(' hoàn lại tiền công ty ')
    api.put.mockResolvedValueOnce({ data: { customer_code: '', customer_name: '', customer_source: 'staff_reply',
      customer_confirmed_by: 'Trang', customer_confirmed_at: '2026-12-26T02:16:00Z', not_customer_reason: 'hoàn lại tiền công ty' } })
    await wrapper.get('.save').trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/tenants/demo/ops-reports/sepay/transactions/tx-1/customer',
      { not_customer_reason: 'hoàn lại tiền công ty' })
    expect(wrapper.get('.confirmed').text()).toContain('Không phải tiền khách: hoàn lại tiền công ty')
    expect(wrapper.get('.confirmed').attributes('title')).toMatch(/^Trang trả lời trong nhóm Zalo lúc/)
    expect(wrapper.get('.set-customer').text()).toBe('Sửa')
    wrapper.unmount()
  })

  it('does not offer to confirm a suggestion when the non-customer mark is taken off', async () => {
    const wrapper = await render(true, false, { ...data, transactions: [{ ...tx, not_customer_reason: 'chuyển nội bộ',
      suggested_customer_code: 'S101 - Helmets4u', suggested_customer_name: 'Helmets4u' }] })
    expect(wrapper.get('.customer').text()).not.toContain('Gợi ý')
    await wrapper.get('.set-customer').trigger('click')
    expect(wrapper.get('.clear').text()).toBe('Bỏ ghi nhận')
    await wrapper.getComponent('.not-customer').setValue(false)
    await wrapper.get('.save').trigger('click')
    expect(api.put).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('shows readers the customer without letting them change it', async () => {
    const wrapper = await render(false, false, { ...data, transactions: [{ ...tx, customer_code: 'S052', customer_name: 'Đen Helmets', customer_source: 'staff_reply', customer_confirmed_by: 'Nhung' }] })
    expect(wrapper.get('.confirmed').text()).toContain('Đen Helmets (S052)')
    expect(wrapper.get('.confirmed').attributes('title')).toContain('trả lời trong nhóm Zalo')
    expect(wrapper.find('.set-customer').exists()).toBe(false)
    wrapper.unmount()
  })

  it('keeps the transaction when deletion fails', async () => {
    const wrapper = await render(true)
    api.delete.mockRejectedValueOnce(new Error())
    await wrapper.get('.remove').trigger('click')
    await wrapper.get('v-dialog-stub v-btn-stub[color="error"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Không xoá được')
    expect(wrapper.emitted('deleted')).toBeUndefined()
    expect(wrapper.find('.entry').exists()).toBe(true)
    wrapper.unmount()
  })
})
