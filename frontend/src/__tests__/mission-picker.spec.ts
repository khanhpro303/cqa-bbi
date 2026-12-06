import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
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
})
