// @vitest-environment happy-dom
import { readFileSync } from 'node:fs'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, nextTick } from 'vue'
import { createI18n } from 'vue-i18n'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import MetaLabelsPanel from '../components/MetaLabelsPanel.vue'
import QualityFigures from '../components/service-quality/QualityFigures.vue'
import QualityNav from '../components/service-quality/QualityNav.vue'
import ServiceQuality from '../views/ServiceQuality.vue'
import viMessages from '../i18n/vi'
import enMessages from '../i18n/en'

const mocks = vi.hoisted(() => ({ get: vi.fn(), edit: new Set<string>(), view: new Set<string>() }))
vi.mock('../api', () => ({ default: { get: mocks.get, post: vi.fn() } }))
vi.mock('vue-router', () => ({ useRoute: () => ({ params: { tenantId: 'tenant' } }) }))
vi.mock('../stores/channels', () => ({ useChannelStore: () => ({ channels: [], fetchChannels: async () => {} }) }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ canEdit: (key: string) => mocks.edit.has(key), canView: (key: string) => mocks.view.has(key) }) }))

const Container = defineComponent({ setup: (_, { slots }) => () => h('div', slots.default?.()) })
const Button = defineComponent({ setup: (_, { slots, attrs }) => () => h('button', attrs, slots.default?.()) })
const Table = defineComponent({
  props: ['items', 'headers'],
  setup: (props, { slots }) => () => h('div', { class: 'rows' }, props.items.map((item: { conversation_id: string }) =>
    h('div', { class: 'row' }, props.headers.map((header: { key: string }) => slots[`item.${header.key}`]?.({ item })))) ),
})
const Hidden = defineComponent({ setup: () => () => null })
const names = ['VCard', 'VCardText', 'VCardTitle', 'VCardActions', 'VAlert', 'VIcon', 'VChip', 'VBadge', 'VSkeletonLoader', 'VSpacer', 'VDivider']
const stubs = {
  ...Object.fromEntries(names.map(name => [name, Container])), VBtn: Button, VDataTable: Table, VDialog: Hidden, VSnackbar: Hidden,
  VProgressLinear: defineComponent({ setup: (_, { attrs }) => () => h('i', { ...attrs, 'data-busy': '' }) }), VMenu: Hidden, VTooltip: Hidden,
  VSelect: Hidden, VTextField: Hidden, VSwitch: Hidden, VTextarea: Hidden, ClassificationDrawer: Hidden, ServiceQualityCharts: Hidden, InsightWordcloudPanel: Hidden, ModuleHero: defineComponent({ setup: (_, { slots }) => () => h('header', slots.actions?.()) }),
}
const wrappers: VueWrapper[] = []
function show(component: Parameters<typeof mount>[0], options: Record<string, unknown> = {}, more: Record<string, unknown> = {}) {
  const i18n = createI18n({ legacy: false, locale: 'vi', messages: { vi: viMessages, en: enMessages } })
  const wrapper = mount(component as typeof ServiceQuality, { attachTo: document.body, ...options, global: { plugins: [i18n], stubs: { ...stubs, ...more } } })
  wrappers.push(wrapper as VueWrapper)
  return wrapper
}

const report = {
  policy: { timezone: 'Asia/Ho_Chi_Minh', work_start: '08:00', work_end: '22:00', all_day: false, target_minutes: 5, overdue_minutes: 15 },
  generated_at: '2026-09-15T03:00:00Z', from: '2026-09-09T00:00:00Z', to: '2026-09-16T00:00:00Z',
  pages: [{ id: 'a', name: 'Fanpage A', last_sync_at: null, last_sync_status: 'syncing', is_active: true }],
  summary: { answered: 1286, on_time: 1094, on_time_percent: 85.07, median_seconds: 142, p90_seconds: 611, first_median_seconds: 98, waiting: 3, overdue: 2, resolved: 23 },
  rows: [{ conversation_id: 'c1', customer_name: 'Khách A', channel_id: 'a', channel_name: 'Fanpage A', last_message_at: null, status: 'overdue', waiting: { seconds: 1500 }, turns: [], insight_stale: true, insight_job_id: 'job', insight: {}, quality_analysis_stale: false }],
  invalid_timestamps: 3, conversations_scanned: 412,
}

beforeEach(() => { mocks.get.mockReset(); mocks.edit.clear(); mocks.view.clear() })
afterEach(() => { wrappers.splice(0).forEach(wrapper => wrapper.unmount()); vi.restoreAllMocks(); vi.unstubAllGlobals() })

describe('Service Quality page', () => {
  async function page() {
    mocks.get.mockResolvedValue({ data: report })
    const wrapper = show(ServiceQuality, {}, { MetaLabelsPanel: Hidden })
    await flushPromises()
    return wrapper
  }

  it('opens with the share answered in time and keeps every number with what explains it', async () => {
    const wrapper = await page()
    const figures = wrapper.findAll('.figure').map(figure => [figure.get('.figure__label').text(), figure.get('.figure__value').text(), figure.get('.figure__hint').text()])
    expect(figures).toEqual([
      ['Đúng hạn ≤ 5 phút', '85,1%', '1094/1286 lượt'],
      ['Lượt đã phản hồi trong kỳ', '1.286', 'Mẫu số SLA'],
      ['Trung vị phản hồi', '2 phút 22 giây', 'Các lượt trong kỳ'],
      ['P90 phản hồi', '10 phút 11 giây', '90% lượt nhanh hơn mức này'],
      ['Lượt đầu quan sát được', '1 phút 38 giây', 'Trong lịch sử đã đồng bộ'],
      ['Đang chờ hiện tại', '3', 'Chưa tới ngưỡng quá hạn'],
      ['Quá hạn ≥ 15 phút', '2', 'Hàng chờ hiện tại'],
      ['Đã xử lý trong kỳ', '23', 'Không tính là phản hồi'],
    ])
    expect(wrapper.get('#quality-overview').text()).toContain('Bỏ qua 3 tin nhắn')
    expect(wrapper.get('#quality-charts').text()).toContain('412 hội thoại đã quét')
  })

  it('draws a refresh on the edge of its card, so that nothing under the pointer moves', async () => {
    const wrapper = await page()
    expect(wrapper.find('[data-busy]').exists()).toBe(false)
    mocks.get.mockReturnValue(new Promise(() => {}))
    await wrapper.findAll('button').find(button => button.text() === 'Làm mới')!.trigger('click')
    const lines = wrapper.findAll('[data-busy]')
    expect(lines).toHaveLength(1)
    expect(lines[0]!.classes()).toContain('sq-busy')
    expect(lines[0]!.element.parentElement!.id).toBe('quality-overview')
    expect(wrapper.findAll('.row')).toHaveLength(1)
  })

  it('offers each action only to who may take it', async () => {
    const titles = (wrapper: VueWrapper) => wrapper.findAll('#conversation-queue button').map(button => button.attributes('title'))
    const reader = await page()
    expect(titles(reader as VueWrapper)).toEqual(['Xem chi tiết'])
    expect(reader.get('header').text()).not.toMatch(/Tạo phân tích nội dung|Ngưỡng phản hồi/)
    expect(reader.text()).not.toContain('Cấu hình tác vụ AI')

    for (const key of ['jobs', 'settings', 'service_quality']) mocks.edit.add(key)
    mocks.view.add('messages')
    const owner = await page()
    expect(titles(owner as VueWrapper)).toEqual(['Phân tích lại ngay (1)', 'Xem chi tiết', 'Mở tin nhắn', 'Đánh dấu đã xử lý'])
    expect(owner.get('header').text()).toMatch(/Tạo phân tích nội dung.*Ngưỡng phản hồi/)
    expect(owner.text()).toContain('Cấu hình tác vụ AI')
  })
})

describe('Labels put on by hand', () => {
  const labels = {
    pages: [{ id: 'a', name: 'Fanpage A', is_active: true }], channel_id: '', enabled: true, sync: { status: 'success' }, rules: [], catalog: [],
    intake: { total: 40, captured: 40, with_labels: 8, failed: 0, error: '' },
    counts: { total: 3, unclassified: 0, qualified: 2, unqualified: 0, potential: 1, conflict: 0, unknown: 0 },
    rows: ['qualified', 'qualified', 'potential'].map((classification, i) => ({ conversation_id: String(i), customer_name: `Khách ${i}`, channel_id: 'a', channel_name: 'Fanpage A', classification, error: '', intake_labels: [], tracking_labels: [], intake_captured: true })),
  }

  it('shows one group at a press and says which one', async () => {
    mocks.get.mockResolvedValue({ data: labels })
    const wrapper = show(MetaLabelsPanel)
    await flushPromises()
    const groups = wrapper.findAll('.labels-group')
    expect(groups.map(group => group.text())).toEqual(['Phù hợp 2', 'Chưa phù hợp 0', 'Tiềm năng 1'])
    await groups[2]!.trigger('click')
    expect(wrapper.findAll('.row')).toHaveLength(1)
    expect(groups.map(group => group.attributes('aria-pressed'))).toEqual(['false', 'false', 'true'])
  })

  it('tells the page when something there needs a look', async () => {
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/label-source')) return { data: {} }
      throw { response: { data: { error: 'Lỗi tải nhãn' } } }
    })
    const wrapper = show(MetaLabelsPanel)
    await flushPromises()
    expect(wrapper.text()).toContain('Lỗi tải nhãn')
    expect(wrapper.emitted('attention')).toEqual([[false], [true]])
  })

  it('counts what Pancake reports as something to look at', async () => {
    mocks.get.mockImplementation(async (url: string) => url.endsWith('/label-source')
      ? { data: { default_source: 'pancake' } }
      : { data: { ...labels, channel_id: 'a', meta_enabled: true } })
    const wrapper = show(MetaLabelsPanel)
    await flushPromises()
    ;(wrapper.vm as unknown as { channelId: string }).channelId = 'a'
    await flushPromises()
    expect(wrapper.find('.labels-scope__notice.is-warning').exists()).toBe(true)
    expect(wrapper.emitted('attention')!.at(-1)).toEqual([true])
  })

  it('still says that every conversation kept its first labels while the counts are being made', async () => {
    mocks.get.mockResolvedValue({ data: { ...labels, sync: { status: 'syncing' }, counts: null, rows: [] } })
    const wrapper = show(MetaLabelsPanel)
    await flushPromises()
    expect(wrapper.text()).toContain('40/40 hội thoại')
    expect(wrapper.find('.figure').exists()).toBe(false)
  })
})

describe('Parts of the page', () => {
  it('leaves out the bar when a share is unknown', () => {
    const wrapper = show(QualityFigures, { props: { lead: true, items: [{ label: 'Đúng hạn', value: '—', icon: 'mdi-timer', color: 'success', share: null }] } })
    expect(wrapper.find('.figure__bar').exists()).toBe(false)
    expect(wrapper.text()).toContain('—')
  })

  it.each([[true, 'auto'], [false, 'smooth']])('goes to a part and follows reduced motion (%s)', async (matches, behavior) => {
    vi.stubGlobal('matchMedia', vi.fn().mockReturnValue({ matches }))
    const scroll = vi.spyOn(HTMLElement.prototype, 'scrollIntoView').mockImplementation(() => {})
    const part = Object.assign(document.createElement('section'), { id: 'part-b', tabIndex: -1 })
    document.body.append(part)
    const wrapper = show(QualityNav, { props: { sections: [{ value: 'part-a', icon: 'a', label: 'Phần A' }, { value: 'part-b', icon: 'b', label: 'Phần B' }] } })
    await wrapper.findAll('button')[1]!.trigger('click')
    await nextTick()
    expect(scroll).toHaveBeenCalledWith({ behavior, block: 'start' })
    expect(document.activeElement).toBe(part)
    // Pressing the part being read goes back to where it starts.
    await wrapper.findAll('button')[1]!.trigger('click')
    expect(scroll).toHaveBeenCalledTimes(2)
    part.remove()
  })

  it('marks the part being read, and says in words why another needs a look', () => {
    const wrapper = show(QualityNav, { props: { sections: [{ value: 'a', icon: 'a', label: 'Tổng quan' }, { value: 'b', icon: 'b', label: 'Nhãn hội thoại', alert: 'có cảnh báo cần xem' }] } })
    expect(wrapper.findAll('button').map(button => [button.attributes('aria-current'), button.attributes('aria-label')])).toEqual([
      ['location', undefined], [undefined, 'Nhãn hội thoại (có cảnh báo cần xem)'],
    ])
  })

  // The build moves a style sheet that two pages import into a file of its own,
  // loaded after those of the home page: its colors would change in the dark.
  it('does not take the style sheets of the home page', () => {
    for (const file of ['views/ServiceQuality.vue', 'components/MetaLabelsPanel.vue', 'components/ServiceQualityCharts.vue', 'components/service-quality/QualityFigures.vue']) {
      expect(readFileSync(`src/${file}`, 'utf8')).not.toMatch(/import .*dashboard-\w+\.css/)
    }
  })
})
