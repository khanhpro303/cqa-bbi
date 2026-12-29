// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import CostLogs from '../views/CostLogs.vue'
import CostExplorer from '../components/ai-cost/CostExplorer.vue'
import { opened } from '../components/ai-cost/slice'

const mocks = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../api', () => ({ default: { get: mocks.get } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key, locale: { value: 'vi' } }) }))

const calls = [
  { id: 'c1', created_at: '2026-12-29T08:00:00Z', provider: 'claude', model: 'm', input_tokens: 1, output_tokens: 2, cost_usd: 0.01, purpose: { key: 'bot_reply', label: 'Bot trả lời khách', area: 'reply' }, area_label: 'Bot trả lời' },
  { id: 'c2', created_at: '2026-12-29T07:00:00Z', provider: 'openai', model: 'n', input_tokens: 1, output_tokens: 2, cost_usd: 0.03, purpose: { key: 'agent_task', label: 'Việc giao cho agent', area: 'assistant' }, area_label: 'Trợ lý và agent' },
]
const Slot = { template: '<div><slot /></div>' }

async function open(path: string) {
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path: '/:tenantId/cost-logs', name: 'cost-logs', component: CostLogs }, { path: '/:tenantId/other', name: 'other', component: Slot },
  ] })
  await router.push(path)
  const wrapper = mount({ template: '<router-view />' }, { global: {
    plugins: [router], mocks: { $t: (key: string) => key },
    stubs: { ModuleHero: true, CostExplorer: true, ViewModeToggle: true, AIProviderIcon: true, AIModelIcon: true, VCard: Slot, VTable: { template: '<table><slot /></table>' }, VChip: Slot,
      VIcon: true, VBtn: { template: '<button><slot /></button>' }, VSelect: true, VTextField: true, VProgressLinear: true, VPagination: true },
  } })
  await flushPromises()
  return { wrapper, router, explorer: () => wrapper.getComponent(CostExplorer) }
}
const lastAsked = () => mocks.get.mock.calls.at(-1)![1].params

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'], now: new Date(2026, 11, 29, 9) })
  mocks.get.mockReset().mockResolvedValue({ data: { data: calls, total: 45, exchange_rate: 25000 } })
  return () => vi.useRealTimers()
})

describe('cost logs page', () => {
  it('says what each call was for', async () => {
    const { wrapper } = await open('/t/cost-logs')
    expect(wrapper.findAll('.is-purpose').map(cell => [cell.get('b').text(), cell.get('small').text()])).toEqual([
      ['Bot trả lời khách', 'Bot trả lời'], ['Việc giao cho agent', 'Trợ lý và agent'],
    ])
    expect(wrapper.get('tbody .is-vnd').text()).toBe('250đ')
    expect(wrapper.get('tfoot').text()).toContain('1.000đ')
    expect(lastAsked()).toEqual({ page: 1, per_page: 20, from: '2026-12-02', to: '2026-12-29' })
  })

  it('opens where a link points, and lists the calls behind the chart', async () => {
    const { explorer } = await open('/t/cost-logs?from=2026-12-01&to=2026-12-20&source=private&provider=claude&area=erp&agent=&day=2026-12-05&all=1')
    expect(explorer().props()).toMatchObject({
      range: { from: '2026-12-01', to: '2026-12-20' }, filters: { source: 'chatbot', segment: 'private', provider: 'claude' }, all: true, full: true,
      slice: { by: '', path: [{ by: 'area', key: 'erp' }, { by: 'agent', key: '' }], days: { from: '2026-12-05', to: '2026-12-05' } },
    })
    expect(lastAsked()).toEqual({ page: 1, per_page: 20, source: 'chatbot', segment: 'private', provider: 'claude', area: 'erp', agent: '', from: '2026-12-05', to: '2026-12-05' })
  })

  it('keeps what is opened in the address, and Back closes it', async () => {
    const { wrapper, router, explorer } = await open('/t/cost-logs?all=1')
    wrapper.getComponent({ name: 'VPagination' }).vm.$emit('update:modelValue', 3)
    await flushPromises()
    expect(lastAsked().page).toBe(3)
    explorer().vm.$emit('update:slice', opened(explorer().props('slice'), 'area', 'erp'))
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/t/cost-logs?area=erp')
    expect(lastAsked()).toMatchObject({ page: 1, area: 'erp' })
    // A look at one column is no step of its own.
    explorer().vm.$emit('update:slice', { ...explorer().props('slice'), days: { from: '2026-12-05', to: '2026-12-05' } })
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/t/cost-logs?area=erp&day=2026-12-05')
    router.back()
    await flushPromises()
    await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe('/t/cost-logs?all=1'))
    expect(explorer().props('slice').path).toEqual([])
    // And the full list stays full for that column.
    explorer().vm.$emit('update:slice', { ...explorer().props('slice'), days: { from: '2026-12-05', to: '2026-12-05' } })
    await flushPromises()
    expect(router.currentRoute.value.query).toEqual({ all: '1', day: '2026-12-05' })
  })

  it('asks nothing more on the way out', async () => {
    const { router } = await open('/t/cost-logs?area=erp')
    const before = mocks.get.mock.calls.length
    await router.push('/t/other')
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledTimes(before)
  })

  it('says when the calls did not load, and tries again', async () => {
    mocks.get.mockRejectedValueOnce(new Error('down'))
    const { wrapper } = await open('/t/cost-logs')
    expect(wrapper.text()).toContain('log_load_failed')
    await wrapper.get('.cqa-empty button').trigger('click')
    await flushPromises()
    expect(wrapper.findAll('tbody tr')).toHaveLength(2)
  })
})
