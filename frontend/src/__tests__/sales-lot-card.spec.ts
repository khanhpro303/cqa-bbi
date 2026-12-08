// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import SalesLotCard from '../components/ai-agents/SalesLotCard.vue'
import { useMissionPicker } from '../components/ai-agents/useMissionPicker'

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string, params?: Record<string, unknown>) => params ? `${key}:${JSON.stringify(params)}` : key }),
}))

const lot = {
  lot_mode: 'line', name: 'LS2 FF818 Storm III', unit: 'Cái', default_warehouses: true, stock_known: true,
  colors: [{ value: 'Đen nhám', variants: 2, picked: true }, { value: 'Xanh', variants: 1, picked: false }],
  sizes: [{ value: 'M', variants: 2, picked: false, available: 10 }, { value: 'L', variants: 1, picked: false, available: 9 }],
  warehouses: [
    { name: 'KHO-TONG', main: true, allowed: true, available: 19, physical: 22 },
    { name: 'Kho NG', main: false, allowed: false, available: 5, physical: 5 },
  ],
  variants: [
    { sku: 'FF818-DN-M', name: '', color: 'Đen nhám', size: 'M', price: 2000000, stock_known: true, usable: 10, copy_usable: 0, elsewhere: 5, quantity: 10 },
    { sku: 'FF818-DN-L', name: '', color: 'Đen nhám', size: 'L', price: 2100000, copy_sku: 'FF818-DN-L_DK', stock_known: true, usable: 9, copy_usable: 3, elsewhere: 0, quantity: 9 },
  ],
  usable: 19, elsewhere: 5, quantity: 19, list_price: 2000000, list_price_max: 2100000, purchase_price: 1550000, purchase_sku: 'FF818-DN-L',
  issues: [{ level: 'info', code: 'stock_elsewhere', message: 'Còn 5 cái khả dụng ở kho không được dùng (Kho NG 5).' }],
  ok: true, checked_at: '2026-12-07T04:00:00Z',
}

const props = {
  tenantId: 't1', mode: 'line' as const, sku: '', lineCode: 'SP818', quantity: 0, customer: 'S062', missionId: '',
  colors: ['Đen nhám'], sizes: [], warehouses: [], items: null,
}
const stubs = { global: { mocks: { $t: (key: string, p?: unknown) => p ? `${key}:${JSON.stringify(p)}` : key }, renderStubDefaultSlot: true } }

describe('SalesLotCard', () => {
  beforeEach(() => {
    mocks.get.mockReset()
    mocks.post.mockReset()
    vi.useFakeTimers()
  })

  it('checks a line lot against available stock and shows where it is', async () => {
    mocks.post.mockResolvedValue({ data: { lot } })
    const wrapper = shallowMount(SalesLotCard, { props, ...stubs })
    await vi.advanceTimersByTimeAsync(500)
    await flushPromises()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/t1/sales-missions/lot-check', expect.objectContaining({
      lot_mode: 'line', line_code: 'SP818', lot_colors: ['Đen nhám'], lot_sizes: [], lot_warehouses: [], lot_items: null, customer_code: 'S062',
    }))
    expect(wrapper.emitted('check')?.at(-1)?.[0]).toEqual(lot)
    expect(wrapper.find('[data-testid="sm-lot-quantity"]').text()).toContain('19')
    expect(wrapper.find('[data-testid="sm-lot-usable"]').text()).toContain('19')
    expect(wrapper.find('[data-testid="sm-lot-elsewhere"]').text()).toContain('5')
    expect(wrapper.find('[data-testid="sm-lot-purchase"]').text()).toContain('1.550.000')
    expect(wrapper.find('[data-testid="sm-lot-issue-stock_elsewhere"]').text()).toContain('Kho NG 5')
    expect(wrapper.find('[data-testid="sm-lot-wh-Kho NG"]').exists()).toBe(true)
  })

  it('updates size stock after color and warehouse changes and distinguishes zero from unknown', async () => {
    mocks.post.mockResolvedValueOnce({ data: { lot } })
    const wrapper = shallowMount(SalesLotCard, { props, ...stubs })
    await vi.advanceTimersByTimeAsync(500)
    const sizeCounts = () => wrapper.findAll('.size-count').map(count => count.text())
    expect(sizeCounts()).toEqual(['10', '9'])

    const filtered = {
      ...lot,
      sizes: [{ value: 'M', variants: 2, picked: true, available: 0 }, { value: 'L', variants: 1, picked: false }],
      variants: [lot.variants[0]],
    }
    mocks.post.mockResolvedValueOnce({ data: { lot: filtered } })
    await wrapper.setProps({ colors: ['Xanh'], sizes: ['M'], warehouses: ['Kho NG'] })
    expect(sizeCounts()).toEqual(['…', '…'])
    await vi.advanceTimersByTimeAsync(500)
    expect(mocks.post).toHaveBeenLastCalledWith('/tenants/t1/sales-missions/lot-check', expect.objectContaining({
      lot_colors: ['Xanh'], lot_sizes: ['M'], lot_warehouses: ['Kho NG'],
    }))
    expect(sizeCounts()).toEqual(['0', '?'])

    mocks.post.mockResolvedValueOnce({ data: { lot: {
      ...lot,
      sizes: [{ value: 'M', variants: 2, picked: true, available: 0 }, { value: 'L', variants: 1, picked: false, available: 8 }],
      variants: [],
      warehouses: [],
      issues: [{ level: 'error', code: 'no_variant', message: 'Màu trắng chỉ có size L.' }],
    } } })
    await wrapper.setProps({ colors: ['Trắng'], sizes: ['M'], warehouses: [] })
    await vi.advanceTimersByTimeAsync(500)
    expect(sizeCounts()).toEqual(['0', '8'])
    expect(wrapper.find('[data-testid="sm-lot-issue-no_variant"]').exists()).toBe(true)
  })

  it('lets the manager allow a warehouse, but never none, and edit quantities', async () => {
    mocks.post.mockResolvedValue({ data: { lot } })
    const wrapper = shallowMount(SalesLotCard, { props, ...stubs })
    await vi.advanceTimersByTimeAsync(500)
    await flushPromises()
    const vm = wrapper.vm as any
    vm.toggleWarehouse('Kho NG', true)
    expect(wrapper.emitted('update:warehouses')?.at(-1)?.[0]).toEqual(['KHO-TONG', 'Kho NG'])
    expect(wrapper.emitted('update:items')?.at(-1)?.[0]).toBeNull()
    vm.toggleWarehouse('KHO-TONG', false)
    await flushPromises()
    expect(wrapper.emitted('update:warehouses')).toHaveLength(1)
    expect(wrapper.find('[data-testid="sm-lot-wh-hint"]').text()).toBe('sm_lot_wh_keep_one')

    vm.setQuantity('FF818-DN-L', '4')
    expect(wrapper.emitted('update:items')?.at(-1)?.[0]).toEqual([{ sku: 'FF818-DN-M', quantity: 10 }, { sku: 'FF818-DN-L', quantity: 4 }])
    vm.pickColors(['Xanh'])
    expect(wrapper.emitted('update:colors')?.at(-1)?.[0]).toEqual(['Xanh'])
    expect(wrapper.emitted('update:items')?.at(-1)?.[0]).toBeNull()
  })

  it('asks for a line first and says when the check fails', async () => {
    const wrapper = shallowMount(SalesLotCard, { props: { ...props, lineCode: '' }, ...stubs })
    await vi.advanceTimersByTimeAsync(500)
    expect(mocks.post).not.toHaveBeenCalled()
    expect(wrapper.find('[data-testid="sm-lot-pick-first"]').exists()).toBe(true)

    mocks.post.mockRejectedValueOnce({ response: { data: { message: 'không tìm thấy dòng SP9' } } })
    await wrapper.setProps({ lineCode: 'SP9' })
    await vi.advanceTimersByTimeAsync(500)
    await flushPromises()
    expect(wrapper.find('[data-testid="sm-lot-failed"]').text()).toBe('không tìm thấy dòng SP9')
  })
})

describe('SalesLotCard catalog and SKU pages', () => {
  beforeEach(() => {
    mocks.post.mockReset()
    vi.useFakeTimers()
  })

  // The user's line: 30 colours with photos, many SKUs. Colours are photo
  // cards; the SKU list is paged, searchable and can hide what is not sold.
  const many = {
    ...lot,
    colors: Array.from({ length: 30 }, (_, i) => ({ value: `Màu ${i + 1}`, variants: 6, picked: false, image: i === 3 ? '' : `https://cdn.example/${i}.jpg` })),
    variants: Array.from({ length: 23 }, (_, i) => ({
      sku: `SP${100 + i}`, name: '', color: `Màu ${(i % 3) + 1}`, size: i % 2 ? 'L' : 'M', price: 1700000, image: `https://cdn.example/${i % 3}.jpg`,
      stock_known: true, usable: i % 4 ? 0 : 3, copy_usable: 0, elsewhere: 0, quantity: i % 4 ? 0 : 3,
    })),
  }

  it('shows colours as photo cards and picks them by click', async () => {
    mocks.post.mockResolvedValue({ data: { lot: many } })
    const wrapper = shallowMount(SalesLotCard, { props: { ...props, colors: [] }, ...stubs })
    await vi.advanceTimersByTimeAsync(500)
    await flushPromises()
    const card = wrapper.find('[data-testid="sm-lot-color-Màu 1"]')
    expect(card.find('img').attributes('src')).toBe('https://cdn.example/0.jpg')
    expect(card.text()).toContain('sm_lot_skus')
    // No photo: a placeholder instead of a broken image.
    expect(wrapper.find('[data-testid="sm-lot-color-Màu 4"] img').exists()).toBe(false)
    // Folded after two rows, with a button for the rest.
    expect(wrapper.findAll('.swatch').length).toBeLessThan(30)
    expect(wrapper.find('[data-testid="sm-lot-colors-more"]').exists()).toBe(true)

    await card.trigger('click')
    expect(wrapper.emitted('update:colors')?.at(-1)?.[0]).toEqual(['Màu 1'])
    expect(wrapper.emitted('update:items')?.at(-1)?.[0]).toBeNull()
    await wrapper.setProps({ colors: ['Màu 1'] })
    await wrapper.find('[data-testid="sm-lot-color-Màu 1"]').trigger('click')
    expect(wrapper.emitted('update:colors')?.at(-1)?.[0]).toEqual([])
  })

  it('pages the SKUs, searches them and can show only the ones being sold', async () => {
    mocks.post.mockResolvedValue({ data: { lot: many } })
    const wrapper = shallowMount(SalesLotCard, { props: { ...props, colors: [] }, ...stubs })
    await vi.advanceTimersByTimeAsync(500)
    await flushPromises()
    const vm = wrapper.vm as any
    expect(wrapper.findAll('[data-testid^="sm-lot-row-"]')).toHaveLength(10)
    expect(wrapper.find('[data-testid="sm-lot-page-info"]').text()).toContain('"total":23')
    vm.page = 3
    await flushPromises()
    expect(wrapper.findAll('[data-testid^="sm-lot-row-"]').map(r => r.attributes('data-testid'))).toEqual(['sm-lot-row-SP120', 'sm-lot-row-SP121', 'sm-lot-row-SP122'])

    vm.onlySelling = true
    await flushPromises()
    expect(vm.page).toBe(1)
    expect(vm.filteredRows.map((v: any) => v.sku)).toEqual(['SP100', 'SP104', 'SP108', 'SP112', 'SP116', 'SP120'])
    vm.onlySelling = false
    vm.skuQuery = 'sp11'
    await flushPromises()
    expect(vm.filteredRows).toHaveLength(10)
    // Each row is one line: photo, SKU, colour · size, numbers, quantity.
    const row = wrapper.find('[data-testid="sm-lot-row-SP110"]')
    expect(row.find('.thumb img').attributes('src')).toBe('https://cdn.example/1.jpg')
    expect(row.text()).toContain('Màu 2 · M')
  })
})

describe('line picker', () => {
  it('lists product lines with their SKU count', async () => {
    mocks.get.mockReset()
    mocks.get.mockResolvedValueOnce({ data: { lines: [{ code: 'SP818', name: 'LS2 FF818 Storm III', variants: 37, price_min: 2000000, price_max: 2100000 }] } })
    const p = useMissionPicker('line', () => '/tenants/t1', (k: string) => k)
    expect(p.noDataText.value).toBe('sm_pick_hint_line')
    p.onMenu(true)
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/t1/sales-missions/options', { params: { pick: 'line', q: '' } })
    expect(p.items.value).toEqual([{ title: 'SP818 - LS2 FF818 Storm III (37 mã)', value: 'SP818', price: 2000000 }])
  })
})
