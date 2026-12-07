import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { ref } from 'vue'
import { useMissionPicker } from '../components/ai-agents/useMissionPicker'

const mocks = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
const t = (key: string) => key

describe('useMissionPicker', () => {
  beforeEach(() => {
    mocks.get.mockReset()
    vi.useFakeTimers()
  })

  it('lists the first customers when the list opens, then searches as the user types', async () => {
    mocks.get.mockResolvedValueOnce({ data: { customers: [{ code: 'S062', name: 'Minh Anh' }, { code: 'S105', name: '' }] } })
    const p = useMissionPicker('customer', () => '/tenants/t1', t)
    expect(p.noDataText.value).toBe('sm_pick_hint_customer')
    p.onMenu(true)
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/t1/sales-missions/options', { params: { pick: 'customer', q: '' } })
    expect(p.items.value).toEqual([{ title: 'S062 - Minh Anh', value: 'S062' }, { title: 'S105', value: 'S105' }])

    mocks.get.mockResolvedValueOnce({ data: { customers: [] } })
    p.search.value = 'zz'
    await vi.advanceTimersByTimeAsync(300)
    await flushPromises()
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/t1/sales-missions/options', { params: { pick: 'customer', q: 'zz' } })
    expect(p.noDataText.value).toBe('sm_pick_no_match')
  })

  it('says when the ERP cache is empty or the request fails', async () => {
    mocks.get.mockResolvedValueOnce({ data: { products: [], cache_empty: true } })
    const p = useMissionPicker('product', () => '/tenants/t1', t)
    p.onMenu(true)
    await flushPromises()
    expect(p.noDataText.value).toBe('sm_pick_cache_empty_product')

    mocks.get.mockRejectedValueOnce(new Error('500'))
    p.search.value = 'FF'
    await vi.advanceTimersByTimeAsync(300)
    await flushPromises()
    expect(p.noDataText.value).toBe('sm_pick_error')
  })

  it('keeps one choice per code, the one with the name', async () => {
    mocks.get.mockResolvedValueOnce({ data: { customers: [{ code: 'S084', name: '' }, { code: 'S084', name: 'Thuần' }, { code: 'S0840', name: 'Shop Lan' }] } })
    const p = useMissionPicker('customer', () => '/tenants/t1', t)
    p.search.value = 'S084'
    await vi.advanceTimersByTimeAsync(300)
    await flushPromises()
    expect(p.items.value).toEqual([{ title: 'S084 - Thuần', value: 'S084' }, { title: 'S0840 - Shop Lan', value: 'S0840' }])
    expect(p.find('S084')).toEqual({ title: 'S084 - Thuần', value: 'S084' })
  })

  // The user's report: picking "S084 - Thuần" and leaving the field showed
  // just "S084". Leaving empties the search, which reloads the first
  // customers; the chosen one must stay in the list so its name still shows.
  it('keeps the chosen item when leaving the field reloads the first choices', async () => {
    const value = ref<string | null>(null)
    const p = useMissionPicker('customer', () => '/tenants/t1', t, () => value.value)
    mocks.get.mockResolvedValueOnce({ data: { customers: [{ code: 'S084', name: 'Thuần ' }] } })
    p.search.value = 'S084'
    await vi.advanceTimersByTimeAsync(300)
    await flushPromises()
    // Vuetify puts the picked title in the search box: no lookup for it.
    value.value = 'S084'
    p.search.value = 'S084 - Thuần'
    await vi.advanceTimersByTimeAsync(300)
    expect(mocks.get).toHaveBeenCalledTimes(1)

    mocks.get.mockResolvedValueOnce({ data: { customers: [{ code: 'S001', name: 'An Phú' }] } })
    p.search.value = ''
    await vi.advanceTimersByTimeAsync(300)
    await flushPromises()
    expect(p.items.value).toEqual([{ title: 'S084 - Thuần', value: 'S084' }, { title: 'S001 - An Phú', value: 'S001' }])

    // Typing another search shows only its results.
    mocks.get.mockResolvedValueOnce({ data: { customers: [{ code: 'S062', name: 'Minh Anh' }] } })
    p.search.value = 'S06'
    await vi.advanceTimersByTimeAsync(300)
    await flushPromises()
    expect(p.items.value.map(i => i.value)).toEqual(['S062'])

    // A cleared field does not bring the old item back.
    value.value = null
    p.search.value = ''
    await vi.advanceTimersByTimeAsync(300)
    await flushPromises()
    expect(p.items.value.some(i => i.value === 'S084')).toBe(false)
  })
})
