// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useAuthStore } from '../stores/auth'
import SePayJournal from '../components/ops-report/SePayJournal.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), delete: vi.fn() }))
vi.mock('../api', () => ({ default: api }))

const account = { gateway: 'VCB', account_number: '001234' }
const tx = { ...account, id: 'tx-1', sepay_id: 42, transaction_date: '2026-12-16T00:30:00Z',
  transfer_type: 'in', transfer_amount: 500000, content: 'Thanh toán đơn hàng' }
const data = { transactions: [tx], page: 1, page_size: 20, totals: { money_in: 500000, money_out: 0, transaction_count: 1 } }

async function render(owner: boolean, settings = false) {
  vi.stubGlobal("localStorage", { getItem: () => null })
  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms.role = owner ? 'owner' : 'member'
  api.get.mockResolvedValue({ data })
  const wrapper = mount(SePayJournal, {
    props: { tenantId: 'demo', account: settings ? account : undefined },
    global: {
      plugins: [pinia],
      renderStubDefaultSlot: true,
      stubs: Object.fromEntries(['VBtn', 'VIcon', 'VCard', 'VTextField', 'VSelect', 'VProgressLinear',
        'VAlert', 'VDialog', 'VSnackbar', 'VSpacer', 'VPagination'].map(name => [name, true])),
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
