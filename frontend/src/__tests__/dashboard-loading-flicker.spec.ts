// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, nextTick, reactive, ref } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import Dashboard from '../views/Dashboard.vue'
import BannerCarousel from '../components/dashboard/BannerCarousel.vue'
import BannerPlaceholder from '../components/dashboard/BannerPlaceholder.vue'
import AiCostCard from '../components/dashboard/AiCostCard.vue'
import OnboardingWizard from '../components/OnboardingWizard.vue'
import DashboardChartSkeleton from '../components/dashboard/DashboardChartSkeleton.vue'
import { useAuthStore } from '../stores/auth'

const mocks = vi.hoisted(() => ({
  get: vi.fn(),
  put: vi.fn(),
  delete: vi.fn(),
  push: vi.fn(),
}))

const route = reactive({ path: '/tenant-a', params: { tenantId: 'tenant-a' } })

vi.mock('../api', () => ({
  default: {
    get: mocks.get,
    put: mocks.put,
    delete: mocks.delete,
  },
}))
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => ({ push: mocks.push }),
  RouterLink: { template: '<a><slot /></a>' },
}))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string) => key, locale: { value: 'vi' } }),
}))
vi.mock('vuetify', () => ({
  useDisplay: () => ({ smAndDown: ref(false) }),
  useTheme: () => ({ global: { current: { value: { dark: false, colors: { surface: '#fff' } } } } }),
}))
vi.mock('vue-chartjs', () => ({
  Bar: { template: '<div class="bar-chart-stub" />' },
  Line: defineComponent({
    name: 'LineChartStub',
    props: ['data', 'options', 'ariaLabel'],
    setup: (props) => () => h('div', { class: 'line-chart-stub', 'data-points': props.data?.labels?.length ?? 0 }),
  }),
}))

const Container = defineComponent({
  setup: (_, { slots, attrs }) => () => h('div', attrs, slots.default?.()),
})

const vuetifyStubs = {
  VAlert: Container,
  VBtn: defineComponent({
    props: ['icon', 'loading', 'disabled'],
    setup: (_, { slots, attrs }) => () => h('button', attrs, slots.default?.()),
  }),
  VCard: Container,
  VCardActions: Container,
  VCardText: Container,
  VCardTitle: Container,
  VCarousel: Container,
  VCarouselItem: Container,
  VChip: Container,
  VChipGroup: Container,
  VCol: Container,
  VDialog: Container,
  VIcon: defineComponent({ setup: (_, { attrs }) => () => h('span', attrs) }),
  VList: Container,
  VListItem: Container,
  VListItemTitle: Container,
  VProgressCircular: Container,
  VProgressLinear: defineComponent({ setup: (_, { attrs }) => () => h('div', { ...attrs, class: 'v-progress-linear-stub' }) }),
  VRow: Container,
  VSheet: Container,
  VSpacer: Container,
  VSwitch: Container,
  VTable: defineComponent({ setup: (_, { slots, attrs }) => () => h('table', attrs, slots.default?.()) }),
  VTextField: Container,
}

function createMemoryStorage(): Storage {
  const map = new Map<string, string>()
  return {
    get length() { return map.size },
    clear: () => map.clear(),
    getItem: (key) => map.get(key) ?? null,
    key: (index) => [...map.keys()][index] ?? null,
    removeItem: (key) => map.delete(key),
    setItem: (key, value) => map.set(key, String(value)),
  }
}

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

const wrappers: VueWrapper[] = []

function track<T extends VueWrapper>(wrapper: T): T {
  wrappers.push(wrapper)
  return wrapper
}

describe('Dashboard initial loading skeletons and zero-flicker banner', () => {
  beforeEach(() => {
    vi.stubGlobal('localStorage', createMemoryStorage())
    route.path = '/tenant-a'
    route.params.tenantId = 'tenant-a'
    mocks.get.mockReset()
    mocks.put.mockReset()
    mocks.delete.mockReset()
    mocks.push.mockReset()
  })

  afterEach(() => {
    wrappers.splice(0).forEach(w => w.unmount())
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  it('shows subtle skeletons while dashboard loads instead of zero values or empty states, then preserves data during preset refresh', async () => {
    const dashboardResp = deferred<{ data: Record<string, unknown> }>()
    const refreshResp = deferred<{ data: Record<string, unknown> }>()
    let dashboardCalls = 0

    mocks.get.mockImplementation((url: string) => {
      if (url.endsWith('/dashboard')) {
        dashboardCalls += 1
        return dashboardCalls === 1 ? dashboardResp.promise : refreshResp.promise
      }
      if (url.endsWith('/demo/status')) {
        return Promise.resolve({ data: { has_data: true, is_demo: false } })
      }
      if (url.endsWith('/analytics/ai-cost')) {
        return Promise.resolve({ data: { rows: [] } })
      }
      return Promise.resolve({ data: {} })
    })

    const wrapper = track(mount(Dashboard, {
      global: {
        plugins: [createPinia()],
        mocks: { $t: (key: string) => key },
        stubs: {
          ...vuetifyStubs,
          AiCostCard: true,
        },
      },
    }))

    await nextTick()

    // While pending: skeletons shown, no zero/empty copy flashed, the empty banner band makes no claim yet
    expect(wrapper.findAll('.dash-skel').length).toBeGreaterThan(8)
    expect(wrapper.findComponent(DashboardChartSkeleton).exists()).toBe(true)
    expect(wrapper.text()).not.toContain('Chưa có hoạt động nào')
    expect(wrapper.text()).not.toContain('no_data')
    expect(wrapper.findComponent(BannerPlaceholder).exists()).toBe(false)

    // Resolve initial payload
    dashboardResp.resolve({
      data: {
        total_conversations: 42,
        issues_today: 3,
        active_jobs: 2,
        active_channels: 5,
        cost_period: 25,
        cost_today: 1,
        cost_this_month: 10,
        cost_by_day: [{ date: '2026-11-25', input_tokens: 100, output_tokens: 50, total_cost: 1 }],
        exchange_rate: 26000,
        banners: [{ id: 'a', offset: 15, tiny: 'data:a' }, { id: 'b', offset: 0, tiny: 'data:b' }],
        qc_alerts: [{ id: 'qc-1', severity: 'NGHIEM_TRONG', evidence: 'Chậm phản hồi', conversation_id: 'c1', created_at: new Date().toISOString() }],
        classification_recent: [],
        messages_by_day: [{ date: '2026-11-25', count: 120, chat_count: 15, reply_count: 60 }],
        conversations_by_channel: [
          { channel_type: 'facebook', count: 30 },
          { channel_type: 'zalo', count: 12 },
        ],
      },
    })
    await flushPromises()

    expect(wrapper.findComponent(DashboardChartSkeleton).exists()).toBe(false)
    expect(wrapper.find('.line-chart-stub').exists()).toBe(true)
    expect(wrapper.findAll('.banner-img')).toHaveLength(2)
    expect(wrapper.findAll('.banner-img')[0]!.attributes('style')).toContain('50% 15%')
    expect(wrapper.text()).toContain('42')
    expect(wrapper.text()).toContain('Chậm phản hồi')
    expect(JSON.parse(localStorage.getItem('cqa_banner_images:tenant-a')!)).toHaveLength(2)

    const costValue = (label: string) => wrapper.findAll('.figure__label, dt')
      .find(element => element.text() === label)?.element.nextElementSibling?.textContent
    expect(costValue('ai_cost')).toBe('650.000đ')
    expect(costValue('cost_today')).toBe('26.000đ')
    expect(costValue('cost_this_month')).toBe('260.000đ')
    expect(wrapper.get('tbody tr td:last-child').text()).toBe('26.000đ')

    // Switching presets keeps existing content visible with subtle refresh bar (no return to initial skeletons)
    ;(wrapper.vm as any).applyPreset('7days')
    await nextTick()
    expect(wrapper.find('.v-progress-linear-stub').exists()).toBe(true)
    expect(wrapper.findComponent(DashboardChartSkeleton).exists()).toBe(false)
    expect(wrapper.text()).toContain('42')

    refreshResp.resolve({
      data: {
        total_conversations: 10,
        issues_today: 1,
        active_jobs: 2,
        active_channels: 5,
        cost_period: 5,
        cost_today: 1,
        cost_this_month: 10,
        cost_by_day: [],
        exchange_rate: 26000,
        banners: [{ id: 'a', offset: 15, tiny: 'data:a' }, { id: 'b', offset: 0, tiny: 'data:b' }],
        qc_alerts: [],
        classification_recent: [],
        messages_by_day: [{ date: '2026-11-25', count: 30, chat_count: 5, reply_count: 10 }],
        conversations_by_channel: [],
      },
    })
    await flushPromises()
    expect(wrapper.text()).toContain('10')
    expect(costValue('ai_cost')).toBe('130.000đ')
    expect(costValue('cost_today')).toBe('26.000đ')
    expect(costValue('cost_this_month')).toBe('260.000đ')
  })

  it('shows the photos of the last visit at once, and the placeholder only once it knows there are none', async () => {
    localStorage.setItem('cqa_banner_images:tenant-a', JSON.stringify([{ id: 'a', offset: 18, tiny: 'data:a' }]))
    const dashboardResp = deferred<{ data: Record<string, unknown> }>()

    mocks.get.mockImplementation((url: string) => {
      if (url.endsWith('/dashboard')) return dashboardResp.promise
      return Promise.resolve({ data: {} })
    })

    const wrapper = track(mount(Dashboard, {
      global: {
        plugins: [createPinia()],
        mocks: { $t: (key: string) => key },
        stubs: {
          ...vuetifyStubs,
          AiCostCard: true,
        },
      },
    }))

    await nextTick()

    const banner = wrapper.findComponent(BannerCarousel)
    expect(banner.findAll('.banner-img')).toHaveLength(1)
    expect(banner.find('.banner-img').attributes('style')).toContain('50% 18%')

    dashboardResp.resolve({ data: { banners: [] } })
    await flushPromises()
    expect(banner.findAll('.banner-img')).toHaveLength(0)
    expect(banner.findComponent(BannerPlaceholder).text()).toContain('banner_none')
  })

  it('shares the applied Home range with the SePay chart for presets and custom dates', async () => {
    const pinia = createPinia()
    useAuthStore(pinia).tenantPerms = { role: 'member', permissions: { jobs: 'r', logs: 'r' } }
    mocks.get.mockImplementation((url: string) => Promise.resolve({
      data: url.endsWith('/dashboard/sepay')
        ? { connected: true, totals: { transaction_count: 0 }, daily: [], banks: [] }
        : {},
    }))
    const wrapper = track(mount(Dashboard, {
      global: {
        plugins: [pinia],
        mocks: { $t: (key: string) => key },
        stubs: { ...vuetifyStubs, AiCostCard: true },
      },
    }))
    await flushPromises()

    const vm = wrapper.vm as unknown as {
      applyPreset: (preset: string) => void
      applyCustomDates: () => void
      dateFrom: string
      dateTo: string
    }
    vm.applyPreset('year')
    await flushPromises()
    vm.dateFrom = '2026-10-12'
    vm.dateTo = '2026-11-30'
    vm.applyCustomDates()
    await flushPromises()

    const ranges = (endpoint: string) => mocks.get.mock.calls
      .filter(([url]) => url.endsWith(endpoint))
      .map(([, config]) => config.params)
    expect(ranges('/dashboard/sepay')).toEqual(ranges('/dashboard'))
    expect(ranges('/dashboard/sepay')).toHaveLength(3)
    expect(ranges('/dashboard/sepay')[2]).toEqual({ from: '2026-10-12', to: '2026-11-30' })
    const card = wrapper.get('[data-testid="sepay-cashflow"]')
    expect(card.classes()).toContain('dashboard-chart')
    expect(card.text()).not.toContain('7 ngày')
    // Messages and AI cost share a row; the cash flow has the next one to itself.
    const charts = wrapper.get('.home-charts')
    expect(charts.classes()).toContain('home-charts--pair')
    expect(wrapper.get('.dashboard-chart:not([data-testid])').element.parentElement).toBe(charts.element)
    expect(wrapper.findComponent(AiCostCard).element.parentElement).toBe(charts.element)
    expect(card.element.previousElementSibling).toBe(charts.element)

    vm.dateFrom = '2026-12-01'
    vm.applyCustomDates()
    await flushPromises()
    expect(wrapper.text()).toContain('dashboard_date_range_invalid')
    expect(ranges('/dashboard')).toHaveLength(3)
    expect(ranges('/dashboard/sepay')).toHaveLength(3)
  })

  it('renders chart skeleton inside AiCostCard while loading', async () => {
    const costResp = deferred<{ data: unknown }>()
    mocks.get.mockReturnValue(costResp.promise)

    const wrapper = track(mount(AiCostCard, {
      props: { tenantId: 'tenant-a', range: { from: '2026-11-25', to: '2026-11-26' } },
      global: {
        mocks: { $t: (key: string) => key },
        stubs: vuetifyStubs,
      },
    }))

    await nextTick()

    const skeleton = wrapper.findComponent(DashboardChartSkeleton)
    expect(skeleton.exists()).toBe(true)
    expect(skeleton.props('variant')).toBe('line')

    const sum = { total_cost: 2, previous_cost: 0, input_tokens: 0, output_tokens: 0, call_count: 1 }
    const nothing = { ...sum, total_cost: 0, call_count: 0 }
    const row = { key: 'reply', label: 'Bot trả lời', ...sum }
    costResp.resolve({ data: {
      group_by: 'area', splits: { area: 1 }, filters: [], total: sum, rows: [row], others: { count: 0, ...nothing }, exchange_rate: 26000,
      points: ['2026-11-25', '2026-11-26'].map(date => ({ date, end_date: date, values: [1], others: 0 })),
    } })
    await flushPromises()

    expect(wrapper.findComponent(DashboardChartSkeleton).exists()).toBe(false)
    expect(wrapper.find('.bar-chart-stub').exists()).toBe(true)
  })

  it('keeps OnboardingWizard visible without hiding during background route revalidation', async () => {
    localStorage.setItem('cqa_onboarding_status:tenant-a', JSON.stringify({
      dismissed: false,
      steps: [{ key: 'channel', done: false }],
    }))
    setActivePinia(createPinia())
    useAuthStore().tenantPerms = { role: 'owner', permissions: {} }
    const pendingRevalidate = deferred<{ data: unknown }>()
    mocks.get.mockReturnValue(pendingRevalidate.promise)

    const wrapper = track(mount(OnboardingWizard, {
      global: {
        mocks: { $t: (key: string) => key },
        stubs: vuetifyStubs,
      },
    }))

    await nextTick()
    expect(wrapper.text()).toContain('setup_channel')

    route.path = '/tenant-a/messages'
    await nextTick()
    // Should still remain visible while revalidating in background
    expect(wrapper.text()).toContain('setup_channel')

    pendingRevalidate.resolve({
      data: {
        dismissed: false,
        steps: [{ key: 'channel', done: true }],
      },
    })
    await flushPromises()
    expect(wrapper.text()).toContain('setup_channel')
  })

  it.each([
    ['owner', {}, ['setup_channel', 'setup_sync', 'setup_ai', 'setup_job', 'setup_run']],
    // Saving a key is for the owner alone.
    ['admin', {}, ['setup_channel', 'setup_sync', 'setup_job', 'setup_run']],
    ['member', { settings: 'rw', jobs: 'rw' }, ['setup_job', 'setup_run']],
    ['member', { settings: 'rw', channels: 'r', jobs: 'r' }, []],
  ])('gives %s with %o only the setup steps they can do', async (role, permissions, expected) => {
    setActivePinia(createPinia())
    useAuthStore().tenantPerms = { role, permissions }
    mocks.get.mockResolvedValue({ data: { dismissed: false, steps: ['channel', 'sync', 'ai', 'job', 'run'].map(key => ({ key, done: key === 'channel' })) } })
    const wrapper = track(mount(OnboardingWizard, { global: { stubs: vuetifyStubs } }))
    await flushPromises()
    expect(wrapper.text().match(/setup_(?:channel|sync|ai|job|run)/g) ?? []).toEqual(expected)
    expect(wrapper.text()).not.toContain('setup_done')
  })

  it.each([
    // Saving the key is still open, and it is not theirs to do.
    ['admin', 'ai', ''],
    ['owner', 'ai', 'setup_ai'],
    ['admin', '', 'setup_done'],
  ])('shows %s, with "%s" still open, "%s"', async (role, open, expected) => {
    setActivePinia(createPinia())
    useAuthStore().tenantPerms = { role, permissions: {} }
    mocks.get.mockResolvedValue({ data: { dismissed: false, steps: ['channel', 'sync', 'ai', 'job', 'run'].map(key => ({ key, done: key !== open })) } })
    const wrapper = track(mount(OnboardingWizard, { global: { stubs: vuetifyStubs } }))
    await flushPromises()
    if (expected) expect(wrapper.text()).toContain(expected)
    else expect(wrapper.text()).toBe('')
  })
})
