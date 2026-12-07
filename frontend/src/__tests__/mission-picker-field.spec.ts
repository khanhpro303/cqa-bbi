// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { flushPromises, shallowMount } from '@vue/test-utils'
import MissionPicker from '../components/ai-agents/MissionPicker.vue'
import SalesLotFields from '../components/ai-agents/SalesLotFields.vue'

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
const VAutocomplete = defineComponent({
  name: 'VAutocomplete',
  props: { modelValue: null, items: null, returnObject: Boolean, search: null, label: null },
  emits: ['update:modelValue', 'update:search', 'update:menu'],
  setup: (_, { attrs }) => () => h('div', attrs),
})
const global = { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true, stubs: { VAutocomplete } }

describe('MissionPicker', () => {
  beforeEach(() => {
    mocks.get.mockReset()
    vi.useFakeTimers()
  })

  // The box holds the picked item itself: a reloaded list or two rows with
  // one code cannot change what it shows ("S084 - Thuần", not "S084").
  it('keeps showing the picked item whatever list is loaded next', async () => {
    const wrapper = shallowMount(MissionPicker, { props: { kind: 'customer', tenantId: 't1', modelValue: '', label: 'Khách' }, global })
    const box = () => wrapper.findComponent({ name: 'VAutocomplete' })
    expect(box().props('returnObject')).toBe(true)
    const picked = { title: 'S084 - Thuần', value: 'S084' }
    box().vm.$emit('update:modelValue', picked)
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual(['S084'])
    expect(wrapper.emitted('pick')?.at(-1)).toEqual([picked])
    await wrapper.setProps({ modelValue: 'S084' })
    expect(box().props('modelValue')).toEqual(picked)

    // Leaving the field reloads the first customers, without S084.
    mocks.get.mockResolvedValueOnce({ data: { customers: [{ code: 'S001', name: 'An Phú' }] } })
    box().vm.$emit('update:search', '')
    await vi.advanceTimersByTimeAsync(300)
    await flushPromises()
    expect(box().props('modelValue')).toEqual(picked)

    // Typed text that matches nothing is not a pick; a reset clears the box.
    box().vm.$emit('update:modelValue', 'zz')
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([''])
    await wrapper.setProps({ modelValue: '' })
    expect(box().props('modelValue')).toBeNull()
  })

  it('labels a saved value with its seed', async () => {
    const wrapper = shallowMount(MissionPicker, {
      props: { kind: 'line', tenantId: 't1', modelValue: 'SP818', label: 'Dòng', seed: { title: 'SP818 - LS2 FF818 Storm III', value: 'SP818' } }, global,
    })
    expect(wrapper.findComponent({ name: 'VAutocomplete' }).props('modelValue')).toEqual({ title: 'SP818 - LS2 FF818 Storm III', value: 'SP818' })
  })
})

describe('SalesLotFields', () => {
  const lot = () => ({ lot_mode: 'line' as const, sku: '', quantity: 1, line_code: 'SP818', whole_lot: true, lot_colors: ['Trắng'], lot_sizes: ['L'], lot_warehouses: [], lot_items: [{ sku: 'A', quantity: 1 }] })

  it('is the same lot form on both screens: pickers, lot check and its errors', async () => {
    const model = lot()
    const wrapper = shallowMount(SalesLotFields, {
      props: { tenantId: 't1', customer: 'S062', lot: model, errors: { lot: 'Lô vượt tồn', line_code: 'chọn dòng' }, idPrefix: 'sc' }, global,
    })
    expect(wrapper.find('[data-testid="sc-lot-mode"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="sc-lot-error"]').text()).toBe('Lô vượt tồn')
    const line = wrapper.findComponent(MissionPicker)
    expect(line.props('kind')).toBe('line')
    expect(line.props('errorMessages')).toEqual(['chọn dòng'])
    const card = wrapper.findComponent({ name: 'SalesLotCard' })
    expect(card.props('customer')).toBe('S062')
    expect(card.props('colors')).toEqual(['Trắng'])

    // Another line starts with every colour, size and all the stock.
    line.vm.$emit('pick', { title: 'SP9', value: 'SP9' })
    expect(model.lot_colors).toEqual([])
    expect(model.lot_sizes).toEqual([])
    expect(model.lot_items).toBeNull()

    // Switching to one SKU shows the product and quantity, and drops the old check.
    model.lot_mode = 'sku' as any
    await wrapper.setProps({ lot: { ...model } })
    await flushPromises()
    expect(wrapper.emitted('check')?.at(-1)).toEqual([null])
    expect(wrapper.find('[data-testid="sc-field-quantity"]').exists()).toBe(true)
    expect(wrapper.findComponent(MissionPicker).props('kind')).toBe('product')
  })
})
