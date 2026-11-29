// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, nextTick, reactive, ref } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia } from 'pinia'
import Dashboard from '../views/Dashboard.vue'
import {
  BASE_ACTIVITY_ROW_GAP,
  DEFAULT_ACTIVITY_LIMIT,
  computeActivityCapacity,
} from '../components/dashboard/activityLayout'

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
}))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string) => key, locale: { value: 'vi' } }),
}))
vi.mock('vuetify', () => ({
  useDisplay: () => ({ smAndDown: ref(false) }),
  useTheme: () => ({ global: { current: { value: { dark: false } } } }),
}))
vi.mock('vue-chartjs', () => ({
  Line: defineComponent({
    name: 'LineChartStub',
    props: ['data', 'options', 'ariaLabel'],
    setup: () => () => h('div', { class: 'line-chart-stub' }),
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
  VCard: defineComponent({
    setup: (_, { slots, attrs }) => () => h('div', { ...attrs, class: ['v-card-stub', attrs.class] }, slots.default?.()),
  }),
  VCardActions: Container,
  VCardText: Container,
  VCardTitle: Container,
  VCarousel: Container,
  VCarouselItem: Container,
  VChip: defineComponent({
    setup: (_, { slots, attrs }) => () =>
      h('span', { ...attrs, class: ['v-chip-stub', attrs.class] }, [
        h('div', { class: 'v-chip__content' }, slots.default?.()),
      ]),
  }),
  VChipGroup: Container,
  VCol: defineComponent({
    props: ['cols', 'sm', 'md', 'lg'],
    setup: (props, { slots, attrs }) => () =>
      h(
        'div',
        {
          ...attrs,
          class: ['v-col-stub', attrs.class],
          'data-md': props.md,
        },
        slots.default?.(),
      ),
  }),
  VDialog: Container,
  VIcon: defineComponent({ setup: (_, { attrs }) => () => h('span', attrs) }),
  VList: Container,
  VListItem: Container,
  VListItemTitle: Container,
  VProgressCircular: Container,
  VProgressLinear: Container,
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

function makeActivities(count: number) {
  const now = Date.now()
  const qcAlerts = []
  const classRecent = []
  for (let i = 0; i < count; i++) {
    const createdAt = new Date(now - i * 3600_000).toISOString()
    if (i % 2 === 0) {
      qcAlerts.push({
        id: `qc-${i}`,
        severity: i % 4 === 0 ? 'NGHIEM_TRONG' : 'CAN_CAI_THIEN',
        evidence: `Vi phạm số ${i} với nội dung mô tả dài để kiểm tra cắt gọn`,
        conversation_id: `conv-${i}`,
        created_at: createdAt,
      })
    } else {
      classRecent.push({
        id: `cls-${i}`,
        customer_name: `Khách hàng ${i}`,
        rule_name: i === 1 ? 'Quality mess - Chưa đủ dữ liệu' : `Nhu cầu - Hỏi giá/khuyến mãi ${i}`,
        conversation_id: `conv-${i}`,
        created_at: createdAt,
      })
    }
  }
  return { qcAlerts, classRecent }
}

function rect(x: number, y: number, width: number, height: number): DOMRect {
  return {
    x,
    y,
    top: y,
    left: x,
    width,
    height,
    right: x + width,
    bottom: y + height,
    toJSON: () => ({}),
  }
}

const wrappers: VueWrapper[] = []

function track<T extends VueWrapper>(wrapper: T): T {
  wrappers.push(wrapper)
  return wrapper
}

describe('computeActivityCapacity', () => {
  it('returns default limit and base gap when columns are stacked', () => {
    expect(computeActivityCapacity({
      isSideBySide: false,
      rightColumnHeight: 640,
      topChromeHeight: 56,
      bottomChromeHeight: 16,
      totalItems: 25,
    })).toEqual({
      limit: DEFAULT_ACTIVITY_LIMIT,
      rowGap: BASE_ACTIVITY_ROW_GAP,
    })
  })

  it('calculates exact row count to fill the available desktop height without overflowing', () => {
    // Available list height = 600 - 56 - 16 = 528px
    // 13 rows * 36 + 12 * 4 = 516px <= 528px (slack = 12px -> +1px gap across 12 gaps = 5px)
    const result = computeActivityCapacity({
      isSideBySide: true,
      rightColumnHeight: 600,
      topChromeHeight: 56,
      bottomChromeHeight: 16,
      rowHeight: 36,
      totalItems: 25,
    })
    expect(result.limit).toBe(13)
    expect(result.rowGap).toBe(5)
    expect(result.limit * 36 + (result.limit - 1) * result.rowGap).toBeLessThanOrEqual(528)
  })

  it('reduces row count when right column is shorter so left card stays aligned', () => {
    // Available = 360 - 56 - 16 = 288px -> 7 rows * 36 + 6 * 4 = 276px (slack 12px -> +2px gap = 6px)
    const result = computeActivityCapacity({
      isSideBySide: true,
      rightColumnHeight: 360,
      topChromeHeight: 56,
      bottomChromeHeight: 16,
      rowHeight: 36,
      totalItems: 25,
    })
    expect(result.limit).toBe(7)
    expect(result.rowGap).toBe(6)
    expect(result.limit * 36 + (result.limit - 1) * result.rowGap).toBeLessThanOrEqual(288)
  })

  it('keeps base gap when total items are fewer than available capacity', () => {
    const result = computeActivityCapacity({
      isSideBySide: true,
      rightColumnHeight: 600,
      topChromeHeight: 56,
      bottomChromeHeight: 16,
      rowHeight: 36,
      totalItems: 4,
    })
    expect(result.limit).toBe(13)
    expect(result.rowGap).toBe(BASE_ACTIVITY_ROW_GAP)
  })
})

describe('Dashboard Recent Activity layout and badges', () => {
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

  it('renders more than 10 items to fill desktop height and updates dynamically on resize', async () => {
    const resizeObserverState: { callback?: () => void } = {}
    class ResizeObserverMock {
      constructor(cb: () => void) {
        resizeObserverState.callback = cb
      }
      observe() {}
      disconnect() {}
      unobserve() {}
    }
    vi.stubGlobal('ResizeObserver', ResizeObserverMock)

    let sideBySide = true
    let rightHeight = 610 // 610 - 56 - 16 = 538px -> 13 rows (516px) + slack

    const { qcAlerts, classRecent } = makeActivities(24)
    mocks.get.mockImplementation((url: string) => {
      if (url.endsWith('/dashboard')) {
        return Promise.resolve({
          data: {
            total_conversations: 100,
            issues_today: 12,
            active_jobs: 2,
            active_channels: 3,
            cost_today: 1,
            cost_this_month: 2,
            cost_by_day: [{ date: '2026-11-29', input_tokens: 100, output_tokens: 50, total_cost: 1 }],
            exchange_rate: 26000,
            banner_offsets: '[50,50,50]',
            qc_alerts: qcAlerts,
            classification_recent: classRecent,
            messages_by_day: [],
            conversations_by_channel: [],
          },
        })
      }
      return Promise.resolve({ data: {} })
    })

    const wrapper = track(mount(Dashboard, {
      attachTo: document.body,
      global: {
        plugins: [createPinia()],
        mocks: { $t: (key: string) => key },
        stubs: {
          ...vuetifyStubs,
          BannerCarousel: true,
          AiCostCarousel: true,
        },
      },
    }))

    await flushPromises()

    const leftCol = wrapper.find('[data-md="7"]').element as HTMLElement
    const rightCol = wrapper.find('[data-md="5"]').element as HTMLElement
    const activityCard = leftCol.querySelector('.v-card-stub') as HTMLElement
    const listEl = wrapper.find('.activity-list').element as HTMLElement
    const rightContentEl = rightCol.firstElementChild as HTMLElement

    vi.spyOn(leftCol, 'getBoundingClientRect').mockImplementation(() =>
      sideBySide ? rect(0, 100, 700, 610) : rect(0, 100, 360, 480)
    )
    vi.spyOn(rightCol, 'getBoundingClientRect').mockImplementation(() =>
      sideBySide ? rect(724, 100, 500, 610) : rect(0, 604, 360, rightHeight)
    )
    vi.spyOn(rightContentEl, 'getBoundingClientRect').mockImplementation(() =>
      sideBySide ? rect(724, 100, 500, rightHeight) : rect(0, 604, 360, rightHeight)
    )
    vi.spyOn(activityCard, 'getBoundingClientRect').mockImplementation(() => rect(0, 100, 700, rightHeight))
    vi.spyOn(listEl, 'getBoundingClientRect').mockImplementation(() => rect(16, 156, 668, rightHeight - 72))
    vi.spyOn(window, 'getComputedStyle').mockImplementation(() => ({
      paddingBottom: '16px',
      borderBottomWidth: '0px',
    }) as CSSStyleDeclaration)

    // Trigger ResizeObserver with tall right column -> should render 13 items
    resizeObserverState.callback?.()
    await nextTick()
    expect(wrapper.findAll('.activity-row')).toHaveLength(13)

    // Shrink right column -> should shrink row count to 8 instead of overflowing
    rightHeight = 400 // 400 - 56 - 16 = 328px -> 8 * 36 + 7 * 4 = 316px
    resizeObserverState.callback?.()
    await nextTick()
    expect(wrapper.findAll('.activity-row')).toHaveLength(8)

    // Stack columns on mobile -> falls back to default 10 items
    sideBySide = false
    resizeObserverState.callback?.()
    await nextTick()
    expect(wrapper.findAll('.activity-row')).toHaveLength(DEFAULT_ACTIVITY_LIMIT)
  })

  it('renders classification badges with inner truncation span and without fixed 140px crop', async () => {
    const { qcAlerts, classRecent } = makeActivities(4)
    mocks.get.mockImplementation((url: string) => {
      if (url.endsWith('/dashboard')) {
        return Promise.resolve({
          data: {
            total_conversations: 10,
            issues_today: 2,
            active_jobs: 1,
            active_channels: 1,
            qc_alerts: qcAlerts,
            classification_recent: classRecent,
            cost_by_day: [],
            messages_by_day: [],
            conversations_by_channel: [],
          },
        })
      }
      return Promise.resolve({ data: {} })
    })

    const wrapper = track(mount(Dashboard, {
      global: {
        plugins: [createPinia()],
        mocks: { $t: (key: string) => key },
        stubs: {
          ...vuetifyStubs,
          BannerCarousel: true,
          AiCostCarousel: true,
        },
      },
    }))

    await flushPromises()

    const classChips = wrapper.findAll('.activity-class-chip')
    expect(classChips).toHaveLength(2)

    for (const chip of classChips) {
      expect(chip.attributes('style') || '').not.toContain('140px')
      expect(chip.classes()).not.toContain('text-truncate')
      const innerText = chip.find('.activity-class-chip__text')
      expect(innerText.exists()).toBe(true)
      expect(innerText.text().length).toBeGreaterThan(0)
    }

    const qcBadges = wrapper.findAll('.activity-badge')
    expect(qcBadges).toHaveLength(2)
    for (const badge of qcBadges) {
      expect(badge.classes()).toContain('flex-shrink-0')
    }

    const labels = wrapper.findAll('.activity-label')
    for (const label of labels) {
      expect(label.classes()).toContain('flex-shrink-0')
    }
  })
})
