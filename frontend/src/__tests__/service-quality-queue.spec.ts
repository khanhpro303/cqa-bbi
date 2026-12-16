// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, nextTick } from 'vue'
import { createI18n } from 'vue-i18n'
import qualityVi from '../i18n/service-quality-vi'
import qualityEn from '../i18n/service-quality-en'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import ServiceQuality from '../views/ServiceQuality.vue'

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), canEditJobs: false, canViewMessages: false }))
vi.mock('../api', () => ({ default: { get: mocks.get, post: mocks.post } }))
vi.mock('vue-router', () => ({ useRoute: () => ({ params: { tenantId: 'tenant-one' } }) }))
vi.mock('../stores/channels', () => ({ useChannelStore: () => ({ channels: [], fetchChannels: async () => {} }) }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ canEdit: (resource: string) => resource === 'jobs' && mocks.canEditJobs, canView: (resource: string) => resource === 'messages' && mocks.canViewMessages }) }))

const Container = defineComponent({ setup: (_, { slots }) => () => h('div', slots.default?.()) })
const Button = defineComponent({ setup: (_, { slots, attrs }) => () => h('button', attrs, slots.default?.()) })
const Field = defineComponent({
  props: ['modelValue', 'label'],
  emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('input', {
    value: props.modelValue, 'aria-label': props.label,
    onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value),
  }),
})
const Table = defineComponent({
  props: ['items', 'page', 'itemsPerPage', 'headers'],
  emits: ['update:page'],
  setup: (props, { emit, slots }) => () => h('div', { class: 'queue-table', 'data-page': props.page }, [
    h('div', { class: 'queue-headers' }, (props.headers as { title: string }[]).map(header => header.title).join(' | ')),
    ...(props.items as { conversation_id: string; customer_name: string }[]).map(row => h('div', { class: 'queue-row', 'data-id': row.conversation_id }, [
      row.customer_name,
      slots['item.waiting']?.({ item: row }),
      slots['item.last_message_at']?.({ item: row }),
      slots['item.insight']?.({ item: row }),
      slots['item.quality_analysis']?.({ item: row }),
      slots['item.actions']?.({ item: row }),
    ])),
    h('button', { class: 'next-page', onClick: () => emit('update:page', Number(props.page) + 1) }, 'Trang tiếp'),
  ]),
})
const Hidden = defineComponent({ setup: () => () => null })
const ExpansionPanels = defineComponent({ name: 'VExpansionPanels', setup: (_, { slots, attrs }) => () => h('div', { ...attrs, class: 'expansion-panels' }, slots.default?.()) })
const stubs = Object.fromEntries([
  'VIcon', 'VAlert', 'VCard', 'VCardText', 'VCardTitle', 'VCardActions', 'VSpacer', 'VDivider',
  'VRow', 'VCol', 'VAvatar', 'VChip', 'VProgressLinear', 'VSkeletonLoader', 'VSnackbar',
  'VList', 'VListItem', 'VListItemTitle', 'VListItemSubtitle', 'VTable', 'VPagination',
].map(name => [name, Container]))
const wrappers: VueWrapper[] = []
const scrollIntoView = vi.fn()

function report(statuses: string[], staleIndexes: number[] = [], qualityIndexes: number[] = [], qualityStaleIndexes: number[] = []) {
  return {
    policy: { timezone: 'Asia/Ho_Chi_Minh', work_start: '08:00', work_end: '22:00', all_day: false, target_minutes: 5, overdue_minutes: 15 },
    generated_at: '2026-09-15T03:00:00Z', from: '2026-09-09T00:00:00Z', to: '2026-09-16T00:00:00Z',
    pages: [{ id: 'page-one', name: 'Fanpage A', last_sync_at: null, last_sync_status: '', is_active: true }],
    summary: { answered: 1, on_time: 1, on_time_percent: 100, median_seconds: 60, p90_seconds: 60, first_median_seconds: 60, waiting: statuses.filter(s => s === 'waiting').length, overdue: statuses.filter(s => s === 'overdue').length, resolved: 0 },
    rows: statuses.map((status, index) => ({
      conversation_id: `c${index}`, customer_name: `Khách ${index}`, channel_id: 'page-one', channel_name: 'Fanpage A', last_message_at: null, status, turns: [],
      insight_stale: staleIndexes.includes(index), insight_job_id: staleIndexes.includes(index) ? `job-${index % 2}` : undefined,
      insight: index === 0 ? { intents: ['ask_price', 'Hỏi giá', 'check_stock'], lead_quality: { level: 'high', reason: 'Khách có nhu cầu rõ ràng' }, order_outcomes: [{ status: 'confirmed', order_ref: 'DH-01', value_vnd: 450000, confirmation_message_id: 'msg-1', confirmation_evidence: 'Đã tạo đơn', amount_message_id: 'msg-2', amount_evidence: 'Tổng 450.000đ', confidence: 0.95 }, { status: 'review', value_vnd: null, evidence_message_ids: ['old-id'] }] } : undefined,
      quality_analysis_stale: qualityStaleIndexes.includes(index),
      quality_analysis: qualityIndexes.includes(index) ? {
        job_run_id: 'qc-run', job_name: 'Chất lượng CSKH', evaluated_at: '2026-09-15T02:00:00Z', verdict: 'FAIL', score: 20,
        review: 'Cuộc chat chưa đạt yêu cầu chất lượng chăm sóc khách hàng.',
        violations: [{ severity: 'CAN_CAI_THIEN', rule_name: 'Chất lượng nội dung', evidence: 'Chúng tôi sẽ sớm trả lời.', explanation: 'Không trả lời trọng tâm.', suggestion: 'Cung cấp giá cụ thể.' }],
      } : undefined,
    })),
    invalid_timestamps: 0, conversations_scanned: statuses.length,
  }
}

let i18n: ReturnType<typeof createI18n>
async function render(statuses: string[], staleIndexes: number[] = [], qualityIndexes: number[] = [], showDialogs = false, qualityStaleIndexes: number[] = [], responses?: any[]) {
  i18n = createI18n({ legacy: false, locale: 'vi', messages: { vi: qualityVi, en: qualityEn } })
  if (responses) responses.forEach(response => {
    if (response instanceof Error || response?.response) mocks.get.mockRejectedValueOnce(response)
    else mocks.get.mockResolvedValueOnce({ data: response })
  })
  else mocks.get.mockResolvedValue({ data: report(statuses, staleIndexes, qualityIndexes, qualityStaleIndexes) })
  const wrapper = mount(ServiceQuality, {
    attachTo: document.body,
    global: { plugins: [i18n], stubs: {
      ...stubs, VBtn: Button, VSelect: Field, VTextField: Field, VTextarea: Field, VSwitch: Field, VDataTable: Table,
      VDialog: showDialogs ? Container : Hidden,
      VExpansionPanels: ExpansionPanels, VExpansionPanel: Container, VExpansionPanelTitle: Container, VExpansionPanelText: Container,
      MetaLabelsPanel: Hidden, InsightWordcloudPanel: Hidden,
    } },
  })
  wrappers.push(wrapper)
  await flushPromises()
  return wrapper
}
const queueButton = (wrapper: VueWrapper) => wrapper.findAll('button').find(button => button.text() === 'Xem hàng chờ')!
const rowIds = (wrapper: VueWrapper) => wrapper.findAll('.queue-row').map(row => row.attributes('data-id'))

beforeEach(() => {
  mocks.get.mockReset()
  mocks.post.mockReset()
  mocks.post.mockResolvedValue({ data: { message: 'stale_reanalysis_started' } })
  mocks.canEditJobs = false
  mocks.canViewMessages = false
  scrollIntoView.mockReset()
  vi.spyOn(HTMLElement.prototype, 'scrollIntoView').mockImplementation(scrollIntoView)
})
afterEach(() => {
  wrappers.splice(0).forEach(wrapper => wrapper.unmount())
  vi.useRealTimers()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('ServiceQuality queue banner navigation', () => {
  it('does not start a long scan from draft filters, or repeat one after failure', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    const wrapper = await render(['answered'])
    const initial = mocks.get.mock.calls[0]![1].params
    expect(Date.parse(initial.to) - Date.parse(initial.from)).toBe(6 * 86400000)
    await wrapper.get('input[aria-label="Toàn thời gian"]').setValue('all')
    await vi.advanceTimersByTimeAsync(60_000)
    expect(mocks.get).toHaveBeenCalledTimes(1)
    mocks.get.mockResolvedValueOnce({ data: { ...report(['answered']), answer_seconds: [60], next_cursor: 'next' } })
      .mockRejectedValueOnce(new Error('connection lost'))
    await wrapper.findAll('button').find(item => item.text() === 'Áp dụng')!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Không tải được báo cáo')
    expect(rowIds(wrapper)).toEqual([])
    await vi.advanceTimersByTimeAsync(120_000)
    expect(mocks.get).toHaveBeenCalledTimes(3)
  })

  it.each(['cursor', 'policy', 'samples'])('rejects inconsistent %s on later pages', async problem => {
    const first = { ...report(['answered']), next_cursor: 'next', answer_seconds: [60] }
    const second = { ...report(['answered']), next_cursor: problem === 'cursor' ? 'next' : '', answer_seconds: problem === 'samples' ? [] : [60] }
    if (problem === 'policy') second.policy.target_minutes++
    const wrapper = await render([], [], [], false, [], [first, second])
    expect(mocks.get).toHaveBeenCalledTimes(2)
    expect(rowIds(wrapper)).toEqual([])
    expect(wrapper.text()).toContain('Không tải được báo cáo')
  })

  it('loads every report batch before publishing exact merged KPIs', async () => {
    const first = report(['answered']) as any
    first.rows[0].turns = [{ started_at: '2026-09-10T00:00:00Z', seconds: 60, first: true, status: 'answered', customer_messages: 1 }]
    first.summary = { ...first.summary, answered: 1, on_time: 1, waiting: 0, overdue: 0, resolved: 0 }
    first.answer_seconds = [60]
    first.first_answer_seconds = [60]
    first.next_cursor = 'cursor-two'
    first.conversations_scanned = 1

    const second = report(['waiting', 'answered']) as any
    second.rows[0].conversation_id = 'c1'
    second.rows[0].waiting = { seconds: 900 }
    second.rows[1].conversation_id = 'c2'
    second.rows[1].turns = [{ started_at: '2026-09-11T00:00:00Z', seconds: 600, first: true, status: 'answered', customer_messages: 1 }]
    second.summary = { ...second.summary, answered: 1, on_time: 0, waiting: 1, overdue: 0, resolved: 0 }
    second.answer_seconds = [600]
    second.first_answer_seconds = [600]
    second.conversations_scanned = 2

    const wrapper = await render([], [], [], false, [], [first, second])

    expect(mocks.get).toHaveBeenCalledTimes(2)
    expect(mocks.get.mock.calls[0]![1].params).toMatchObject({ batch: 1 })
    expect(mocks.get.mock.calls[1]![1].params).toMatchObject({ batch: 1, cursor: 'cursor-two', as_of: first.generated_at })
    expect(rowIds(wrapper)).toEqual(['c1', 'c0', 'c2'])
    expect(wrapper.text()).toContain('50,0%')
    expect(wrapper.text()).toContain('10 phút')
    expect(wrapper.text()).toContain('3 hội thoại đã quét')
  })

  it.each([429, 503])('retries only the throttled current cursor once for status %s without restarting the report', async status => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const first = report(['answered']) as any
    first.answer_seconds = [60]
    first.next_cursor = 'cursor-two'
    const second = report(['waiting']) as any
    second.rows[0].conversation_id = 'c1'
    second.answer_seconds = []
    second.summary.answered = 0
    second.summary.on_time = 0
    second.next_cursor = ''
    const throttled = { response: { status, headers: { get: () => '60' } } }

    const wrapperPromise = render([], [], [], false, [], [first, throttled, second])
    await vi.advanceTimersByTimeAsync(0)
    expect(mocks.get).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(59_999)
    expect(mocks.get).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(1)
    const wrapper = await wrapperPromise

    expect(rowIds(wrapper)).toEqual(['c0', 'c1'])
    expect(mocks.get).toHaveBeenCalledTimes(3)
    expect(mocks.get.mock.calls[1]![1].params).toMatchObject({ cursor: 'cursor-two', as_of: first.generated_at })
    expect(mocks.get.mock.calls[2]![1].params).toEqual(mocks.get.mock.calls[1]![1].params)
  })

  it.each([409, 500])('does not retry report batch status %s', async status => {
    const wrapper = await render([], [], [], false, [], [{ response: { status } }])
    expect(mocks.get).toHaveBeenCalledTimes(1)
    expect(rowIds(wrapper)).toEqual([])
    expect(wrapper.text()).toContain('Không tải được báo cáo')
  })

  it('refreshes only applied dates and keeps page size bounded while editing filters', async () => {
    const wrapper = await render(['answered'])
    const initial = mocks.get.mock.calls[0]![1].params
    expect(wrapper.get('.queue-table').attributes('items-per-page-options')).toBe('20,50,100')
    const refresh = wrapper.findAll('button').find(item => item.text() === 'Làm mới')!
    await wrapper.get('input[aria-label="Từ ngày"]').setValue('')
    await refresh.trigger('click')
    await flushPromises()
    expect(mocks.get.mock.calls[1]?.[1].params).toEqual(initial)
    await wrapper.get('input[aria-label="Toàn thời gian"]').setValue('all')
    await refresh.trigger('click')
    await flushPromises()
    expect(mocks.get.mock.calls[2]?.[1].params).toEqual(initial)
  })

  it('requests all-time scope explicitly', async () => {
    const wrapper = await render(['answered'], [], [], false, [], [report(['answered']), report(['answered'])])

    await wrapper.get('input[aria-label="Toàn thời gian"]').setValue('all')
    const apply = wrapper.findAll('button').find(item => item.text() === 'Áp dụng')
    await apply!.trigger('click')
    await flushPromises()

    expect(mocks.get.mock.calls[1]![1].params).toMatchObject({ from: 'all', to: '', batch: 1 })
  })

  it('loads deferred turns only when conversation detail opens', async () => {
    const compact = report(['answered']) as any
    compact.rows[0].turns = []
    compact.rows[0].turns_deferred = true
    compact.rows[0].insight.order_outcomes = []
    const detailed = report(['answered']) as any
    detailed.rows[0].turns = [{ started_at: '2026-09-10T00:00:00Z', seconds: 75, first: true, status: 'answered', customer_messages: 2 }]
    detailed.rows[0].turns_deferred = false
    const wrapper = await render([], [], [], true, [], [compact, detailed])

    expect(mocks.get).toHaveBeenCalledTimes(1)
    await wrapper.get('[data-id="c0"] button[title="Xem chi tiết"]').trigger('click')
    await flushPromises()

    expect(mocks.get).toHaveBeenCalledTimes(2)
    expect(mocks.get.mock.calls[1]![1].params).toMatchObject({
      conversation_id: 'c0',
      as_of: compact.generated_at,
      channel_id: '',
    })
    expect(wrapper.text()).toContain('1 phút 15 giây')
    expect(wrapper.text()).toContain('2')
  })

  it('loads only missing order evidence IDs in batches of at most 50', async () => {
    mocks.canViewMessages = true
    const compact = report(['answered']) as any
    const missingIds = Array.from({ length: 55 }, (_, index) => `msg-${index}`)
    compact.rows[0].insight.order_outcomes = [
      { status: 'review', evidence_message_ids: missingIds },
      { status: 'confirmed', confirmation_message_id: 'inline-id', confirmation_evidence: 'Đã tạo đơn' },
    ]
    const wrapper = await render([], [], [], true, [], [compact, { messages: [] }, { messages: [] }])

    await wrapper.get('[data-id="c0"] button[title="Xem chi tiết"]').trigger('click')
    await flushPromises()

    expect(mocks.get).toHaveBeenCalledTimes(3)
    const evidenceCalls = mocks.get.mock.calls.slice(1)
    expect(evidenceCalls.map(call => call[0])).toEqual([
      '/tenants/tenant-one/conversations/c0/messages',
      '/tenants/tenant-one/conversations/c0/messages',
    ])
    expect(evidenceCalls[0]![1].params.message_ids.split(',')).toEqual(missingIds.slice(0, 50))
    expect(evidenceCalls[1]![1].params.message_ids.split(',')).toEqual(missingIds.slice(50))
    expect(evidenceCalls.every(call => call[1].signal instanceof AbortSignal)).toBe(true)
    expect(evidenceCalls.some(call => call[1].params.message_ids.includes('inline-id'))).toBe(false)
  })

  it('shows customer-service quality analysis status and details instead of classification tags', async () => {
    const wrapper = await render(['answered', 'waiting'], [], [0], true)

    expect(wrapper.get('.queue-headers').text()).toContain('AI nội dung | Phân tích CSKH')
    expect(wrapper.get('[data-id="c0"]').text()).toContain('Đã phân tích · 20/100')
    expect(wrapper.get('[data-id="c1"]').text()).toContain('Chưa phân tích')

    await wrapper.get('[data-id="c0"] button[title="Xem chi tiết"]').trigger('click')
    await nextTick()

    expect(wrapper.text().match(/Hỏi giá/g)).toHaveLength(1)
    expect(wrapper.text()).toContain('Hỏi tồn kho')
    expect(wrapper.text()).not.toMatch(/ask_price|check_stock/)
    expect(wrapper.text()).toContain('Đơn hàng được AI nhận diện')
    expect(wrapper.text()).toContain('Đã xác nhận')
    expect(wrapper.text()).toContain('450.000 ₫')
    expect(wrapper.text()).toContain('Đã tạo đơn')
    expect(wrapper.text()).not.toContain('msg-1')
    expect(wrapper.text()).toContain('Tổng 450.000đ')
    expect(wrapper.text()).toContain('Cần xem xét')
    expect(wrapper.text()).toContain('Chưa rõ tổng tiền')
    expect(wrapper.text()).not.toContain('old-id')
    expect(wrapper.text()).toContain('Chất lượng khách hàng')
    expect(wrapper.text()).toContain('Đánh giá chất lượng CSKH')
    expect(wrapper.text()).toContain('Không đạt')
    expect(wrapper.text()).toContain('1 vấn đề')
    expect(wrapper.text()).toContain('Chất lượng nội dung')
    expect(wrapper.text()).toContain('Chúng tôi sẽ sớm trả lời.')
    expect(wrapper.text()).toContain('Không trả lời trọng tâm.')
    expect(wrapper.text()).toContain('Cung cấp giá cụ thể.')
    expect(wrapper.get('.expansion-panels').attributes('variant')).toBe('accordion')
  })

  it('marks outdated customer-service quality analysis for reanalysis', async () => {
    const wrapper = await render(['answered', 'answered'], [], [0], false, [0])

    expect(wrapper.get('[data-id="c0"]').text()).toContain('Cần phân tích lại')
    expect(wrapper.get('[data-id="c1"]').text()).toContain('Chưa phân tích')
  })

  it('allows manual reanalysis of a single conversation from detail dialog', async () => {
    mocks.canEditJobs = true
    const wrapper = await render(['answered', 'waiting'], [], [0], true)

    await wrapper.get('[data-id="c0"] button[title="Xem chi tiết"]').trigger('click')
    await nextTick()

    const reanalyseBtn = wrapper.findAll('button').find((item) => item.text().includes('Phân tích lại'))
    expect(reanalyseBtn).toBeDefined()

    mocks.post.mockResolvedValueOnce({
      data: {
        conversation_id: 'c0',
        insight: {
          summary: 'Đã phân tích lại',
          lead_quality: { level: 'converted', reason: 'Đã chốt đơn' },
          order_outcomes: [{ status: 'confirmed', order_ref: 'DH-NEW', value_vnd: 500000 }],
        },
        insight_job_id: 'job-1',
        insight_at: '2026-09-15T04:00:00Z',
        insight_stale: false,
      },
    })

    await reanalyseBtn!.trigger('click')
    await flushPromises()

    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-one/service-quality/c0/reanalyse', {
      job_id: undefined,
    })
    expect(wrapper.text()).toContain('Đã phân tích lại')
    expect(wrapper.text()).toContain('DH-NEW')
  })

  it('reanalyses only rows carrying the stale badge and groups them by insight job', async () => {
    mocks.canEditJobs = true
    const wrapper = await render(['answered', 'waiting', 'overdue', 'resolved'], [0, 2, 3])
    const button = wrapper.findAll('button').find(item => item.attributes('icon') === 'mdi-creation')
    expect(button?.attributes('icon')).toBe('mdi-creation')
    expect(button?.attributes('size')).toBe('small')
    expect(button?.attributes('aria-label')).toBe('Phân tích lại ngay (3)')

    await button!.trigger('click')
    await flushPromises()

    expect(mocks.post).toHaveBeenCalledTimes(2)
    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-one/jobs/job-0/reanalyse-stale', { conversation_ids: ['c0', 'c2'] })
    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-one/jobs/job-1/reanalyse-stale', { conversation_ids: ['c3'] })
    expect(wrapper.text()).toContain('Đã bắt đầu phân tích lại 3 hội thoại')
  })

  it('updates the module language and duration when the locale changes without reloading', async () => {
    const wrapper = await render(['answered', 'overdue'])
    expect(wrapper.text()).toContain('Chất lượng CSKH Messenger')
    expect(wrapper.text()).toContain('1 phút')
    ;(i18n.global.locale as unknown as { value: string }).value = 'en'
    await nextTick()
    expect(wrapper.text()).toContain('Messenger Customer Service Quality')
    expect(wrapper.text()).toContain('1 min')
    expect(wrapper.text()).toContain('1 overdue conversation')
    expect(wrapper.find('input[aria-label="Status"]').exists()).toBe(true)
    expect(wrapper.findComponent(Table).props('headers')[0].title).toBe('Customer / Page')
    expect(wrapper.get('#conversation-queue h2').text()).toContain('Conversations')
    expect(mocks.get).toHaveBeenCalledTimes(1)
  })

  it('takes the user to the overdue section with matching rows and an accessible heading', async () => {
    const wrapper = await render(['answered', 'waiting', 'overdue', 'resolved', 'overdue'])
    const queueHeading = wrapper.get('#conversation-queue h2')
    expect(queueHeading.text()).toContain('Hội thoại')
    expect(queueHeading.classes()).toContain('queue-title')
    expect(queueHeading.classes()).toContain('text-subtitle-1')
    expect(wrapper.get('#conversation-queue [role="status"]').text()).toContain('5 hội thoại')
    await queueButton(wrapper).trigger('click')
    await flushPromises()
    const section = wrapper.get('#conversation-queue')
    expect(queueButton(wrapper).attributes('aria-controls')).toBe('conversation-queue')
    expect(rowIds(wrapper)).toEqual(['c2', 'c4'])
    expect(section.text()).toContain('Hàng chờ quá hạn')
    expect(section.text()).toContain('2 hội thoại')
    expect(section.attributes('tabindex')).toBe('-1')
    const headingId = section.attributes('aria-labelledby')
    expect(headingId).toBeTruthy()
    expect(wrapper.get(`#${headingId}`).text()).toContain('Hàng chờ quá hạn')
    expect(scrollIntoView).toHaveBeenCalledWith({ behavior: 'smooth', block: 'start' })
    expect(scrollIntoView.mock.instances[0]).toBe(section.element)
    expect(document.activeElement).toBe(section.element)
  })

  it('uses the waiting queue when no conversation is overdue', async () => {
    const wrapper = await render(['answered', 'waiting', 'resolved'])
    await queueButton(wrapper).trigger('click')
    await flushPromises()
    expect(rowIds(wrapper)).toEqual(['c1'])
    expect(wrapper.get('#conversation-queue').text()).toContain('Hàng chờ phản hồi')
    expect(wrapper.get('#conversation-queue').text()).toContain('1 hội thoại')
  })

  it('respects reduced motion while focusing the destination without a second scroll', async () => {
    const matchMedia = vi.fn().mockReturnValue({ matches: true })
    vi.stubGlobal('matchMedia', matchMedia)
    const wrapper = await render(['overdue'])
    const section = wrapper.get('#conversation-queue')
    const focus = vi.spyOn(section.element as HTMLElement, 'focus')
    await queueButton(wrapper).trigger('click')
    await flushPromises()
    expect(matchMedia).toHaveBeenCalledWith('(prefers-reduced-motion: reduce)')
    expect(scrollIntoView).toHaveBeenCalledWith({ behavior: 'auto', block: 'start' })
    expect(focus).toHaveBeenCalledWith({ preventScroll: true })
  })

  it('clears search and resets pagination on every click without changing channel or dates', async () => {
    const wrapper = await render([...Array(23).fill('overdue'), 'answered'])
    const channel = wrapper.get('input[aria-label="Fanpage"]')
    const from = wrapper.get('input[aria-label="Từ ngày"]')
    const to = wrapper.get('input[aria-label="Đến ngày"]')
    const search = wrapper.get('input[aria-label="Tìm khách hàng"]')
    await channel.setValue('page-one')
    await from.setValue('2026-09-01')
    await to.setValue('2026-09-12')
    await search.setValue('Không tồn tại')
    await wrapper.get('.next-page').trigger('click')
    expect(rowIds(wrapper)).toEqual([])
    expect(wrapper.get('.queue-table').attributes('data-page')).toBe('2')

    for (let click = 0; click < 2; click++) {
      await queueButton(wrapper).trigger('click')
      await flushPromises()
      expect((search.element as HTMLInputElement).value).toBe('')
      expect(wrapper.get('.queue-table').attributes('data-page')).toBe('1')
      expect(rowIds(wrapper)).toHaveLength(23)
      expect((channel.element as HTMLInputElement).value).toBe('page-one')
      expect((from.element as HTMLInputElement).value).toBe('2026-09-01')
      expect((to.element as HTMLInputElement).value).toBe('2026-09-12')
      if (click === 0) {
        await search.setValue('Không tồn tại')
        await wrapper.get('.next-page').trigger('click')
      }
    }
    expect(scrollIntoView).toHaveBeenCalledTimes(2)
    expect(mocks.get).toHaveBeenCalledTimes(1)
  })

  it('keeps insight badges, timestamps, durations, and action buttons on a single line', async () => {
    mocks.canEditJobs = true
    const data = report(['overdue', 'answered'], [], [0]) as any
    data.rows[0].insight = {
      lead_quality: { level: 'converted', reason: 'Đã chốt đơn' },
    }
    data.rows[0].waiting = { seconds: 3498 }
    data.rows[0].last_message_at = '2026-11-28T06:40:00Z'
    i18n = createI18n({ legacy: false, locale: 'vi', messages: { vi: qualityVi, en: qualityEn } })
    mocks.get.mockResolvedValue({ data })
    const wrapper = mount(ServiceQuality, {
      attachTo: document.body,
      global: { plugins: [i18n], stubs: {
        ...stubs, VBtn: Button, VSelect: Field, VTextField: Field, VTextarea: Field, VSwitch: Field, VDataTable: Table,
        VDialog: Hidden,
        VExpansionPanels: ExpansionPanels, VExpansionPanel: Container, VExpansionPanelTitle: Container, VExpansionPanelText: Container,
        MetaLabelsPanel: Hidden, InsightWordcloudPanel: Hidden,
      } },
    })
    wrappers.push(wrapper)
    await flushPromises()

    const row = wrapper.get('[data-id="c0"]')
    const insightCell = row.get('.conversation-insight-cell')
    expect(insightCell.classes()).not.toContain('flex-wrap')
    expect(insightCell.text()).toContain('Đã phân tích')
    expect(insightCell.text()).toContain('Đã chuyển đổi')

    const actionsCell = row.get('.conversation-actions-cell')
    expect(actionsCell.classes()).toContain('flex-nowrap')
    expect(actionsCell.classes()).not.toContain('flex-wrap')

    const noWrapSpans = row.findAll('.text-no-wrap').map(el => el.text())
    expect(noWrapSpans.some(text => text.includes('58 phút 18 giây'))).toBe(true)
  })
})
