// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import SePayCashflowCard from '../components/dashboard/SePayCashflowCard.vue'

const { get } = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../api', () => ({ default: { get } }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string) => key, locale: { value: 'vi' } }),
}))
vi.mock('vuetify', () => ({
  useTheme: () => ({ global: { current: { value: { dark: false } } } }),
}))

function transactionAmounts(money_in: number, money_out: number) {
  return { money_in, money_out, transaction_count: 1 }
}

function response(moneyIn: number) {
  return {
    data: {
      connected: true,
      totals: transactionAmounts(moneyIn, 200_000),
      daily: [{ date: '2026-12-12', end_date: '2026-12-14', ...transactionAmounts(moneyIn, 200_000) }],
      banks: [
        { gateway: 'MBBank', ...transactionAmounts(2_000_000, 100_000) },
        { gateway: 'MB Bank', ...transactionAmounts(300_000, 100_000) },
        { gateway: 'Vietcombank', ...transactionAmounts(900_000, 0) },
        { gateway: 'Unknown bank', ...transactionAmounts(50_000, 0) },
      ],
    },
  }
}

let wrapper: VueWrapper
const initialRange = { from: '2026-11-17', to: '2026-12-14' }
function mountCard() {
  wrapper = mount(SePayCashflowCard, {
    props: { tenantId: 'tenant-a', range: initialRange, canConfigure: true },
    global: { stubs: { SePayCashflowChart: true, VCard: true, VTable: true, VIcon: true, VBtn: true }, renderStubDefaultSlot: true },
  })
  return wrapper
}

afterEach(() => {
  wrapper?.unmount()
  get.mockReset()
})

describe('SePay cash flow on home', () => {
  it('combines bank aliases, uses the bank assets for recognized gateways, and falls back for unknown banks', async () => {
    get.mockResolvedValue(response(3_250_000))
    const card = mountCard()
    await flushPromises()

    const banks = card.findAll('.cashflow-banks li')
    expect(banks.map(bank => bank.get('.cashflow-bank-name').text())).toEqual(['MB Bank', 'Vietcombank', 'Unknown bank'])
    expect(banks[0].text()).toContain('2.300.000')
    expect(banks[0].get('img').attributes('src')).toMatch(/mbb[^/]*\.svg/)
    expect(banks[1].get('img').attributes('src')).toMatch(/vcb[^/]*\.png/)
    expect(banks[2].find('img').exists()).toBe(false)
    expect(card.find('tbody').exists()).toBe(false)
    const details = card.get('details')
    details.element.open = true
    await details.trigger('toggle')
    expect(card.get('tbody').text()).toContain('12/12/2026 – 14/12/2026')
  })

  it('uses the shared date bounds and discards responses for older filters', async () => {
    let resolveFirst!: (value: ReturnType<typeof response>) => void
    get.mockReturnValueOnce(new Promise(resolve => { resolveFirst = resolve }))
    get.mockResolvedValueOnce(response(20_000_000))
    const card = mountCard()
    const customRange = { from: '2025-10-02', to: '2026-12-07' }
    await card.setProps({ range: customRange })
    await flushPromises()

    expect(get.mock.calls.map(([url, request]) => [url, request.params])).toEqual([
      ['/tenants/tenant-a/dashboard/sepay', initialRange],
      ['/tenants/tenant-a/dashboard/sepay', customRange],
    ])
    expect(get.mock.calls[0][1].signal.aborted).toBe(true)
    resolveFirst(response(3_250_000))
    await flushPromises()
    expect(card.get('.cashflow-total--in').text()).toContain('20.000.000')
    expect(card.find('[role="group"]').exists()).toBe(false)
  })
})
