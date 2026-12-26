// @vitest-environment happy-dom
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ref } from 'vue'
import ChatMessage from '../components/app-chat/ChatMessage.vue'
import { chartFormat, isPlot, legendOf, partsOf, plotHeight, tableOf, type ChartWords } from '../components/app-chat/chart'
import { plotOf } from '../components/app-chat/plot'
import type { Chart, ChartType, ChatMessage as Message } from '../components/app-chat/types'
import i18n from '../i18n'
import { useAppChatStore } from '../stores/appChat'

const mocks = vi.hoisted(() => ({ api: { get: vi.fn(), post: vi.fn(), patch: vi.fn(), delete: vi.fn() }, stream: vi.fn() }))
vi.mock('../api', () => ({ default: mocks.api }))
vi.mock('../utils/eventStream', () => ({ readEventStream: mocks.stream }))
vi.mock('vuetify', () => ({ useTheme: () => ({ current: ref({ dark: false, colors: { surface: '#FFFFFF' } }) }) }))
enableAutoUnmount(afterEach)

/** The types the assistant may ask for, as the server has them. */
const TYPES = [...readFileSync(resolve(__dirname, '../../../backend/appchat/chart.go'), 'utf8').match(/var ChartTypes = \[\]string\{([^}]+)\}/)![1]!.matchAll(/"(\w+)"/g)].map(m => m[1] as ChartType)

const words: ChartWords = { others: n => `Khác (${n} mục)`, up: 'Tăng', down: 'Giảm', total: 'Tổng', item: 'Mục', value: 'Giá trị', share: 'Tỷ trọng', ofFirst: 'So với bước đầu', size: 'Độ lớn' }
const at = { dark: false, surface: '#ffffff', locale: 'vi', words }
const chartOf = (type: ChartType, over: Partial<Chart> = {}): Chart => ({
  type, title: 'Doanh thu', labels: ['Bắc', 'Trung', 'Nam'],
  series: type === 'scatter' || type === 'bubble' ? [{ points: [{ x: 1, y: 2, size: 3, label: 'An' }] }] : [{ values: [5, 3, 2], ...(type === 'combo' ? { as: 'column' as const } : {}) }],
  ...over,
})
const answer = (over: Partial<Message>): Message => ({ id: 'r1', chat_id: 'k1', role: 'assistant', status: 'done', text: 'Đây ạ.', created_at: '2026-12-25T01:00:00Z', ...over })
const show = (message: Message) => mount(ChatMessage, {
  props: { message, actions: [], last: true, canAskAgain: true },
  global: { plugins: [i18n], stubs: { VIcon: true, ChartPlot: { props: ['chart', 'label'], template: '<canvas role="img" :aria-label="label" />' } } },
})

beforeEach(() => {
  setActivePinia(createPinia())
  i18n.global.locale.value = 'vi'
  Object.values(mocks.api).forEach(call => call.mockReset().mockResolvedValue({ data: {} }))
})

describe('the charts of an answer', () => {
  it('draws every type the assistant may ask for', () => {
    expect(TYPES.length).toBeGreaterThan(10)
    for (const type of TYPES) {
      const wrapper = show(answer({ charts: [chartOf(type)] }))
      const chart = wrapper.get('[data-testid=chat-chart]')
      expect(chart.find('[data-testid=chart-table]').exists(), type).toBe(true)
      if (type === 'funnel') expect(chart.findAll('.funnel li')).toHaveLength(3)
      else if (type === 'heatmap') expect(chart.findAll('.heat tbody td')).toHaveLength(3)
      else {
        const plot = plotOf(chartOf(type), at)
        expect(plot.data.datasets[0]!.data.length, type).toBeGreaterThan(0)
        expect(plotHeight(chartOf(type)), type).toBeGreaterThan(100)
      }
    }
  })

  it('shows the numbers of a type it does not know yet', () => {
    const chart = show(answer({ charts: [chartOf('sankey' as ChartType)] })).get('[data-testid=chat-chart]')
    expect(chart.findAll('tbody tr').map(row => row.text())).toEqual(['Bắc5', 'Trung3', 'Nam2'])
    expect(chart.find('button').exists()).toBe(false)
  })

  it('turns to the numbers and back', async () => {
    const chart = show(answer({ charts: [chartOf('column', { note: 'Tháng 12', unit: 'đơn' })] })).get('[data-testid=chat-chart]')
    expect(chart.text()).toContain('Tháng 12 · Đơn vị: đơn')
    await chart.get('[data-testid=chart-table]').trigger('click')
    expect(chart.findAll('th[scope=col]').map(th => th.text())).toEqual(['Mục', 'Giá trị (đơn)'])
    await chart.get('[data-testid=chart-table]').trigger('click')
    expect(chart.find('table').exists()).toBe(false)
  })

  it('takes text of a chart as text', () => {
    const wrapper = show(answer({ charts: [chartOf('funnel', { title: '<img src=x onerror=alert(1)>', labels: ['<b>a</b>', 'b', 'c'] })] }))
    expect(wrapper.find('figure img, figure b').exists()).toBe(false)
  })

  it('takes them from the live answer, also when the stream tells of them again', async () => {
    let emit!: (name: string, data: unknown) => void
    mocks.stream.mockImplementation((_path: string, _signal: AbortSignal, tell: typeof emit) => { emit = tell; return new Promise(() => {}) })
    mocks.api.post.mockResolvedValue({ data: { chat: { id: 'k1', title: '', created_at: '', updated_at: '' }, question: { ...answer({ id: 'q1', role: 'user' }) }, answer: answer({ status: 'running', text: '' }) } })
    const chat = useAppChatStore()
    chat.enter('t1', 'u1', true)
    await chat.send('Vẽ biểu đồ')
    for (let i = 0; i < 2; i++) {
      emit('chart', { index: 0, chart: chartOf('pie') })
      emit('chart', { index: 1, chart: chartOf('bar') })
    }
    expect(chat.messages[1]!.charts?.map(c => c.type)).toEqual(['pie', 'bar'])
  })
})

describe('what a chart says', () => {
  const ten = chartOf('pie', { labels: Array.from({ length: 10 }, (_, i) => `SP${i}`), series: [{ values: [1, 24, 19, 17, 14, 12, 10, 8, 6, 8] }] })

  it('gathers the small parts of a whole and names them all in the table', () => {
    const parts = partsOf(ten, false, words)
    expect(parts).toHaveLength(8)
    expect(parts.at(-1)).toMatchObject({ label: 'Khác (3 mục)', value: 15 })
    expect(new Set(parts.map(p => p.color)).size).toBe(8)
    expect(legendOf(ten, false, words, 'vi')[0]!.value).toBe('24 · 20,2%')
    expect(tableOf(ten, words, 'vi')).toHaveLength(11)
  })

  it('stands the changes of a waterfall on each other and ends with their sum', () => {
    const chart = chartOf('waterfall', { series: [{ values: [320, -240, 30] }] })
    expect(plotOf(chart, at).data.datasets[0]!.data).toEqual([[0, 320], [320, 80], [80, 110], [0, 110]])
    expect(tableOf(chart, words, 'vi').at(-1)).toEqual(['Tổng', '110'])
  })

  it('measures a percent stack against its own whole, and an empty one not at all', () => {
    const chart = chartOf('bar', { stack: 'percent', series: [{ name: 'Mới', values: [1, 0, 2] }, { name: 'Cũ', values: [3, 0, null] }] })
    expect(plotOf(chart, at).data.datasets.map(d => d.data)).toEqual([[25, 0, 100], [75, 0, null]])
  })

  it('writes no raw number on a bar that is drawn as a share', () => {
    expect(plotOf(chartOf('column'), at).plugins).toHaveLength(1)
    expect(plotOf(chartOf('column', { stack: 'percent', unit: '%' }), at).plugins).toHaveLength(0)
  })

  it('adds without the noise of binary fractions', () => {
    const chart = chartOf('waterfall', { series: [{ values: [0.1, 0.2, -0.3] }] })
    expect(plotOf(chart, at).data.datasets[0]!.data.at(-1)).toEqual([0, 0])
    expect(tableOf(chart, words, 'vi').at(-1)).toEqual(['Tổng', '0'])
  })

  it('has one legend, also after a page that registered the one of chart.js', () => {
    for (const type of TYPES.filter(isPlot)) expect(plotOf(chartOf(type), at).options.plugins?.legend?.display, type).toBe(false)
  })

  it('says the unit of points, whose axes leave it out', () => {
    expect(show(answer({ charts: [chartOf('scatter', { unit: '%' })] })).text()).toContain('Đơn vị: %')
  })

  it('keeps a gap a gap', () => {
    const chart = chartOf('line', { series: [{ values: [5, null, 0] }] })
    expect(plotOf(chart, at).data.datasets[0]!.data).toEqual([5, null, 0])
    expect(tableOf(chart, words, 'vi').map(row => row[1])).toEqual(['Giá trị', '5', '–', '0'])
  })

  it('tells series apart by more than a color where points can meet', () => {
    const chart = chartOf('scatter', { series: ['a', 'b', 'c', 'd'].map(name => ({ name, points: [{ x: 1, y: 1 }] })) })
    expect(new Set(legendOf(chart, false, words, 'vi').map(item => item.shape)).size).toBe(4)
    expect(legendOf(chartOf('column'), false, words, 'vi')).toEqual([])
  })

  it('keeps a missing number out of the drawing instead of calling it zero', () => {
    const pie = chartOf('pie', { series: [{ values: [10, null, 5] }] })
    expect(partsOf(pie, false, words).map(p => p.label)).toEqual(['Bắc', 'Nam'])
    expect(tableOf(pie, words, 'vi')[2]).toEqual(['Trung', '–', '–'])
    const steps = show(answer({ charts: [chartOf('funnel', { series: [{ values: [100, null, 20] }] })] })).findAll('.funnel li')
    expect(steps.map(step => step.get('.funnel__value').text())).toEqual(['100', '–', '20 · 20%'])
    expect(steps.map(step => step.find('.funnel__bar').exists())).toEqual([true, false, true])
  })

  it('tells small and close numbers apart', () => {
    const { exact, short, tick } = chartFormat({ unit: 'USD' }, 'vi')
    expect([0.0031, 0.0042, 0].map(exact)).toEqual(['0,0031 USD', '0,0042 USD', '0 USD'])
    expect(short(0.0018)).toBe('0,0018')
    expect(tableOf(chartOf('line', { series: [{ values: [1.001, 1.002, 5] }] }), words, 'vi').map(row => row[1])).toEqual(['Giá trị', '1,001', '1,002', '5'])
    expect(short(1e-100).length).toBeLessThan(12)
    const axis = (...values: number[]) => values.map((v, i) => tick(v, i, values.map(value => ({ value }))).replace(/\s/g, ' '))
    expect(axis(0, 0.002, 0.004)).toEqual(['0', '0,002', '0,004'])
    expect(axis(1.005e9, 1.01e9, 1.015e9)).toEqual(['1,005 T', '1,01 T', '1,015 T'])
    expect(axis(0, 5e8, 1e9, 1.5e9)).toEqual(['0', '500 Tr', '1 T', '1,5 T'])
    expect(axis(0, 50, 100)).toEqual(['0', '50', '100'])
  })

  it('keeps names on an axis apart when it shortens them', () => {
    const labels = ['Nhân viên Nguyễn An', 'Nhân viên Nguyễn Bình', 'Nhân viên Nguyễn Chi']
    const { scales } = plotOf(chartOf('column', { labels }), at).options as { scales: { x: { ticks: { callback: (_: unknown, i: number) => string } } } }
    expect(new Set(labels.map((_, i) => scales.x.ticks.callback(null, i))).size).toBe(3)
  })

  it('writes numbers the way the reader does', () => {
    expect(chartFormat({ unit: 'đ' }, 'vi').exact(1250000.5)).toBe('1.250.000,5 đ')
    expect(chartFormat({ unit: '%' }, 'en').short(12.5)).toBe('12.5%')
    expect(isPlot('toString')).toBe(false)
  })
})
