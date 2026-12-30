// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h, ref } from 'vue'
import CostExplorer from '../components/ai-cost/CostExplorer.vue'
import CostTrendChart from '../components/ai-cost/CostTrendChart.vue'
import { WHOLE, type CostReport, type CostSlice } from '../components/ai-cost/slice'

const mocks = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../api', () => ({ default: { get: mocks.get } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: say, locale: { value: 'vi' } }) }))
vi.mock('vuetify', () => ({ useTheme: () => ({ global: { current: { value: { dark: false, colors: { surface: '#fff' } } } } }) }))
vi.mock('vue-chartjs', () => ({ Bar: { template: '<canvas />' } }))

const say = (key: string, words: Record<string, unknown> = {}) => [key, ...Object.values(words)].join(' ')
const sum = (total_cost: number, previous_cost = 0) => ({ total_cost, previous_cost, input_tokens: 0, output_tokens: 0, call_count: total_cost ? 7 : 0 })
const day = (date: string, values: number[], others = 0) => ({ date, end_date: date, values, others })
const AREAS = ['erp', 'crm', 'reply', 'report', 'sales']

/** 8 areas over 3 days: five with a name, three in the rest. */
const whole = (more: Partial<CostReport> = {}): CostReport => ({
  group_by: 'area', splits: { area: 8, task: 40, employee: 200, channel: 1 }, filters: [], from: '2026-12-01', to: '2026-12-03',
  total: sum(100, 80), rows: AREAS.map((key, index) => ({ key, label: key.toUpperCase(), hint: key, ...sum(30 - 5 * index) })),
  others: { count: 3, ...sum(0.5) }, exchange_rate: 26000,
  points: [day('2026-12-01', [10, 5, 5, 5, 5], 0.2), day('2026-12-02', [10, 10, 5, 5, 5], 0.3), day('2026-12-03', [10, 10, 10, 5, 0])], ...more,
})
const tasks = whole({ group_by: 'task', splits: { area: 1, task: 2, employee: 9 }, filters: [{ by: 'area', key: 'crm', label: 'CRM', hint: 'crm' }], total: sum(25, 50),
  rows: [{ key: 't1', label: 'Tóm tắt', hint: 'crm', ...sum(20) }, { key: 't2', label: 'Phân loại', hint: 'crm', ...sum(5) }], others: { count: 0, ...sum(0) },
  points: [day('2026-12-01', [10, 1]), day('2026-12-02', [5, 2]), day('2026-12-03', [5, 2])] })

const VMenu = defineComponent({ setup: (_, { slots }) => () => h('div', [slots.activator?.({ props: {} }), slots.default?.()]) })
const VListItem = defineComponent({ props: ['title', 'active'], setup: props => () => h('button', { class: 'split', 'data-active': props.active }, props.title) })

async function open(props: Record<string, unknown> = {}, first: CostSlice = WHOLE) {
  const slice = ref(first)
  const all = ref(false)
  const wrapper = mount(defineComponent({
    setup: () => () => h(CostExplorer, { tenantId: 't', range: { from: '2026-12-01', to: '2026-12-03' }, restTo: '/costs', ...props,
      slice: slice.value, 'onUpdate:slice': (next: CostSlice) => { slice.value = next }, all: all.value, 'onUpdate:all': (next: boolean) => { all.value = next } }),
  }), { global: {
    mocks: { $t: say },
    stubs: { VIcon: true, VBtn: { template: '<button><slot /></button>' }, VMenu, VList: { template: '<div><slot /></div>' }, VListItem,
      VTextField: { props: ['modelValue'], emits: ['update:modelValue'], template: '<input :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)">' },
      RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' } },
  } })
  await flushPromises()
  const names = () => wrapper.findAll('.cost-part__name').map(name => name.text())
  return { wrapper, slice, all, names, chart: () => wrapper.getComponent(CostTrendChart) }
}
const asked = () => mocks.get.mock.calls.map(([, config]) => JSON.parse(JSON.stringify(config.params)))

beforeEach(() => { mocks.get.mockReset().mockImplementation(async (_: string, { params }) => ({ data: params.area === 'crm' ? tasks : whole() })) })

describe('AI cost explorer', () => {
  it('draws five parts and the rest however many there are, and says the change', async () => {
    const { wrapper, names, chart } = await open()
    expect(mocks.get.mock.calls[0]![0]).toBe('/tenants/t/analytics/ai-cost')
    expect(asked()).toEqual([{ from: '2026-12-01', to: '2026-12-03' }])
    expect(chart().props('layers').map(layer => layer.label)).toEqual(['ERP', 'CRM', 'REPLY', 'REPORT', 'SALES', 'aic_rest'])
    expect(new Set(chart().props('layers').map(layer => layer.color)).size).toBe(6)
    expect(names()).toEqual(['ERP', 'CRM', 'REPLY', 'REPORT', 'SALES', 'aic_others 3'])
    expect(wrapper.get('.cost-total').text()).toContain('2.600.000đ')
    expect(wrapper.get('.cost-total').text()).toContain('aic_up 25%')
    expect(wrapper.get('h2').text()).toBe('aic_title_day')
    expect(wrapper.findAll('.cost-part__share').map(share => share.text())).toEqual(['30%', '25%', '20%', '15%', '10%', '<1%'])
    // On a card the rest is a link to the page that has room for it.
    expect(wrapper.get('a.cost-part').attributes('href')).toBe('/costs')
  })

  it('opens a part in place, lets the server cut it next, and goes back to the same list', async () => {
    const { wrapper, slice, names } = await open({}, { ...WHOLE, by: 'area' })
    let arrive = () => {}
    mocks.get.mockReturnValueOnce(new Promise(resolve => { arrive = () => resolve({ data: tasks }) }))
    await wrapper.findAll('button.cost-part')[1]!.trigger('click')
    // The numbers on screen are the old ones: another click on them opens nothing.
    expect(names()).toHaveLength(6)
    await wrapper.findAll('button.cost-part')[0]!.trigger('click')
    expect(slice.value.path).toEqual([{ by: 'area', key: 'crm' }])
    expect(wrapper.get('.cost-chip').text()).toContain('CRM')
    arrive()
    await flushPromises()
    expect(asked()[1]).toEqual({ from: '2026-12-01', to: '2026-12-03', area: 'crm' })
    expect(names()).toEqual(['Tóm tắt', 'Phân loại'])
    // Only what tells something apart, and not what is already chosen.
    expect(wrapper.findAll('.split').map(split => split.text())).toEqual(['aic_task', 'aic_employee'])
    await wrapper.get('.cost-chip').trigger('click')
    expect(slice.value).toEqual({ by: 'area', path: [], days: null })
    await flushPromises()
    expect(names()[0]).toBe('ERP')
  })

  it('shows one column without asking for the chart again', async () => {
    const one = whole({ total: sum(35, 35), rows: [{ key: 'other', label: 'KHÁC', ...sum(35) }], others: { count: 0, ...sum(0) }, points: [] })
    const { wrapper, slice, names, chart } = await open()
    mocks.get.mockResolvedValueOnce({ data: one })
    chart().vm.$emit('pick', 1)
    await flushPromises()
    expect(slice.value.days).toEqual({ from: '2026-12-02', to: '2026-12-02' })
    expect(asked()).toHaveLength(2)
    expect(asked()[1]).toEqual({ from: '2026-12-02', to: '2026-12-02', group_by: 'area', trend: 0 })
    expect(chart().props('picked')).toBe(1)
    expect(chart().props('points')).toHaveLength(3)
    expect(names()).toEqual(['KHÁC'])
    expect(wrapper.get('.cost-total').text()).toContain('aic_same')
    await wrapper.get('.cost-chip').trigger('click')
    await flushPromises()
    expect(slice.value.days).toBeNull()
    expect(names()).toHaveLength(6)
    expect(asked()).toHaveLength(2)
  })

  it('lists every part on the cost page, and finds one by name', async () => {
    const { wrapper, slice, all, names } = await open({ full: true, filters: { source: 'chatbot' } })
    const people = Array.from({ length: 30 }, (_, index) => ({ key: `u${index}`, label: `Nhân viên ${index}`, ...sum(30 - index) }))
    mocks.get.mockResolvedValueOnce({ data: whole({ rows: people, others: { count: 0, ...sum(0) } }) })
    await wrapper.findAll('button.cost-part').at(-1)!.trigger('click')
    await flushPromises()
    expect(asked()[1]).toEqual({ source: 'chatbot', from: '2026-12-01', to: '2026-12-03', limit: 500 })
    expect(names()).toHaveLength(30)
    await wrapper.get('input').setValue('VIÊN 29')
    expect(names()).toEqual(['Nhân viên 29'])
    // A column with few people in it: what still filters them stays in view.
    mocks.get.mockResolvedValueOnce({ data: whole({ rows: people.slice(0, 3), others: { count: 0, ...sum(0) }, points: [] }) })
    slice.value = { ...slice.value, days: { from: '2026-12-02', to: '2026-12-02' } }
    await flushPromises()
    expect(names()).toEqual([])
    expect((wrapper.get('input').element as HTMLInputElement).value).toBe('VIÊN 29')
    slice.value = WHOLE
    await flushPromises()
    await wrapper.get('input').setValue('không ai')
    expect(wrapper.text()).toContain('aic_find_none')
    await wrapper.findAll('.cost-clear').at(-1)!.trigger('click')
    expect(all.value).toBe(false)
  })

  it('keeps the numbers while it loads, and says when loading fails', async () => {
    const { wrapper, slice, names, chart } = await open()
    mocks.get.mockRejectedValueOnce(new Error('down'))
    slice.value = { ...WHOLE, by: 'task' }
    await wrapper.vm.$nextTick()
    expect(names()).toHaveLength(6)
    expect([wrapper.get('.cost-view'), wrapper.get('.cost-total')].map(part => part.classes('is-stale'))).toEqual([true, true])
    // Its columns are those of the range before.
    chart().vm.$emit('pick', 1)
    expect(slice.value.days).toBeNull()
    await flushPromises()
    expect(wrapper.text()).toContain('dashboard_chart_load_error')
    await wrapper.get('.dashboard-chart__state button').trigger('click')
    await flushPromises()
    expect(names()).toHaveLength(6)
  })

  it('draws no chart for one day and no list where nothing was spent', async () => {
    mocks.get.mockResolvedValueOnce({ data: whole({ points: [day('2026-12-01', [30, 25, 20, 15, 10], 0.5)] }) })
    const today = await open()
    expect(today.wrapper.findComponent(CostTrendChart).exists()).toBe(false)
    expect(today.names()).toHaveLength(6)
    mocks.get.mockResolvedValueOnce({ data: whole({ total: sum(0), rows: [], others: { count: 0, ...sum(0) }, splits: {}, points: [day('2026-12-01', []), day('2026-12-02', [])] }) })
    const none = await open()
    expect(none.wrapper.text()).toContain('aic_empty')
    expect(none.wrapper.find('ul').exists()).toBe(false)
  })
})

it('picks a column from the keyboard', async () => {
  const wrapper = mount(CostTrendChart, { props: { label: 'x', span: 'day', points: whole().points, layers: [], rate: 1, picked: -1 }, global: { mocks: { $t: say } } })
  await wrapper.trigger('keydown', { key: 'ArrowLeft' })
  await wrapper.setProps({ picked: 2 })
  await wrapper.trigger('keydown', { key: 'ArrowRight' })
  await wrapper.trigger('keydown', { key: 'ArrowLeft' })
  await wrapper.trigger('keydown', { key: 'Escape' })
  expect(wrapper.emitted('pick')).toEqual([[2], [1], [-1]])
})
