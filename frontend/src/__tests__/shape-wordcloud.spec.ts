// @vitest-environment happy-dom
import { createI18n } from 'vue-i18n'
import qualityInsightVi from '../i18n/quality-insight-vi'
import qualityInsightEn from '../i18n/quality-insight-en'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, nextTick } from 'vue'
import { mount, type VueWrapper } from '@vue/test-utils'
import type WordCloud from 'wordcloud'

const mocks = vi.hoisted(() => ({ render: vi.fn(), stop: vi.fn() }))
// Avoid running the library's canvas support probe in happy-dom.
vi.mock('wordcloud', () => ({ default: Object.assign(mocks.render, { isSupported: true, stop: mocks.stop }) }))
import ShapeWordcloud from '../components/ShapeWordcloud.vue'

const Select = defineComponent({
  props: ['modelValue', 'items'], emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('select', {
    value: props.modelValue,
    onChange: (event: Event) => emit('update:modelValue', (event.target as HTMLSelectElement).value),
  }, props.items.map((item: { title: string; value: string }) => h('option', { value: item.value }, item.title))),
})
let width = 320
let nextFrame = 0
let frames: Map<number, FrameRequestCallback>
let observers: Observer[]
const wrappers: VueWrapper[] = []
class Observer {
  observe = vi.fn()
  disconnect = vi.fn()
  callback: ResizeObserverCallback
  constructor(callback: ResizeObserverCallback) { this.callback = callback; observers.push(this) }
  resize() { this.callback([], this as unknown as ResizeObserver) }
}
const items = [
  { key: 'sku:first', label: 'Áo xanh', count: 9, conversationIds: ['a'] },
  { key: 'name:second', label: 'Áo xanh', count: 2, conversationIds: ['b'] },
]
beforeEach(() => {
  width = 320
  frames = new Map()
  observers = []
  mocks.render.mockReset()
  mocks.stop.mockReset()
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockImplementation(() => width)
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(280)
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({
    fillRect: vi.fn(), beginPath: vi.fn(), arc: vi.fn(), ellipse: vi.fn(), moveTo: vi.fn(),
    lineTo: vi.fn(), closePath: vi.fn(), fill: vi.fn(),
  } as unknown as CanvasRenderingContext2D)
  vi.stubGlobal('ResizeObserver', Observer)
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
    const id = ++nextFrame
    frames.set(id, callback)
    return id
  })
  vi.stubGlobal('cancelAnimationFrame', (id: number) => frames.delete(id))
})
afterEach(() => {
  wrappers.splice(0).forEach(wrapper => wrapper.unmount())
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})
async function runFrames() {
  await nextTick()
  const pending = [...frames.values()]
  frames.clear()
  pending.forEach(callback => callback(0))
  await nextTick()
}
async function render(i18n = createI18n({ legacy: false, locale: 'vi', messages: { vi: { qualityInsight: qualityInsightVi }, en: { qualityInsight: qualityInsightEn } } })) {
  const wrapper = mount(ShapeWordcloud, { props: { items, title: 'Sản phẩm' }, global: { plugins: [i18n], stubs: { VSelect: Select } } })
  wrappers.push(wrapper)
  await runFrames()
  return wrapper
}
function lastRender(): [HTMLElement, WordCloud.Options] {
  const [targets, options] = mocks.render.mock.calls.at(-1) as [[HTMLCanvasElement, HTMLElement], WordCloud.Options]
  return [Array.isArray(targets) ? targets[1] : targets, options]
}
function draw(host: HTMLElement, item: WordCloud.ListEntry, drawn = true) {
  const span = document.createElement('span')
  span.textContent = item[0]
  host.appendChild(span)
  host.dispatchEvent(new CustomEvent('wordclouddrawn', { detail: { item, drawn } }))
  return span
}

describe('ShapeWordcloud', () => {
  it('updates shape options and rendered accessibility labels when language switches', async () => {
    const i18n = createI18n({ legacy: false, locale: 'vi', messages: { vi: { qualityInsight: qualityInsightVi }, en: { qualityInsight: qualityInsightEn } } })
    const wrapper = await render(i18n)
    i18n.global.locale.value = 'en'
    await runFrames()
    expect(wrapper.findAll('option').map(option => option.text())).toEqual(['Circle', 'Diamond', 'Star'])
    const [host, options] = lastRender()
    const span = draw(host, options.list![0]!)
    expect(span.getAttribute('aria-label')).toBe('Áo xanh: 9 conversations, view classification sources')
  })

  it('retries an empty canvas mask once with library shape placement and keeps keyword clicks', async () => {
    const wrapper = await render()
    await wrapper.get('select').setValue('star')
    await runFrames()
    const calls = mocks.render.mock.calls.length
    const host = wrapper.get('.wordcloud').element as HTMLElement
    host.dispatchEvent(new CustomEvent('wordcloudstop'))
    await runFrames()
    expect(mocks.render).toHaveBeenCalledTimes(calls + 1)
    expect(mocks.render.mock.calls.at(-1)![0]).toBe(host)
    expect(lastRender()[1]).toMatchObject({ shape: 'star', clearCanvas: true })
    const span = draw(host, lastRender()[1].list![0]!)
    host.dispatchEvent(new CustomEvent('wordcloudstop'))
    await runFrames()
    span.click()
    expect(wrapper.emitted('select')).toEqual([['sku:first']])
    expect(mocks.render).toHaveBeenCalledTimes(calls + 1)
  })

  it('shows an error instead of endlessly retrying when both layouts are empty', async () => {
    const wrapper = await render()
    const host = wrapper.get('.wordcloud').element
    host.dispatchEvent(new CustomEvent('wordcloudstop'))
    await runFrames()
    const calls = mocks.render.mock.calls.length
    host.dispatchEvent(new CustomEvent('wordcloudstop'))
    await runFrames()
    expect(wrapper.text()).toContain('Không thể vẽ wordcloud')
    expect(mocks.render).toHaveBeenCalledTimes(calls)
  })

  it('centres the packed words in a wide panel and clears the zoom on compact redraws', async () => {
    width = 316
    const wrapper = await render()
    const [host, options] = lastRender()
    const word = draw(host, options.list![0]!)
    vi.spyOn(host, 'getBoundingClientRect').mockImplementation(() => new DOMRect(20, 10, width, 280))
    vi.spyOn(Range.prototype, 'getBoundingClientRect').mockReturnValue(new DOMRect(50, 50, 240, 180))
    host.dispatchEvent(new CustomEvent('wordcloudstop'))
    // Fit 240px into 300px, then move the group centre from (150, 130) to (158, 140).
    expect(host.style.transform).toBe('translate(-29.5px, -22.5px) scale(1.25)')
    word.click()
    expect(wrapper.emitted('select')).toEqual([['sku:first']])

    width = 220
    observers[0]!.resize()
    await runFrames()
    draw(host, lastRender()[1].list![0]!)
    host.dispatchEvent(new CustomEvent('wordcloudstop'))
    expect(host.style.transform).toBe('')
  })

  it('packs the selected shape and remeasures after resize', async () => {
    const wrapper = await render()
    expect((mocks.render.mock.calls.at(-1)![0] as HTMLCanvasElement[])[0]).toMatchObject({ width: 320, height: 280 })
    expect(lastRender()[1]).toMatchObject({ clearCanvas: false, shape: 'circle', shrinkToFit: true, drawOutOfBound: false })
    expect(lastRender()[1].ellipticity).toBeCloseTo(134 / 154)
    expect(observers[0]!.observe).toHaveBeenCalledWith(wrapper.get('.wordcloud').element)
    for (const shape of ['star', 'diamond']) {
      await wrapper.get('select').setValue(shape)
      await runFrames()
      expect(lastRender()[1].shape).toBe(shape)
    }
    const previousWeight = lastRender()[1].list![0]![1]
    const calls = mocks.render.mock.calls.length
    width = 160
    observers[0]!.resize()
    observers[0]!.resize()
    await runFrames()
    expect(mocks.render).toHaveBeenCalledTimes(calls + 1)
    expect(lastRender()[1].list![0]![1]).toBeLessThan(previousWeight)
  })

  it('scales fonts to the shape area so sparse clouds grow and crowded clouds shrink', async () => {
    const sparse = await render()
    const sparseTop = lastRender()[1].list![0]![1] as number
    expect(sparseTop).toBeGreaterThan(32)
    const crowded = Array.from({ length: 40 }, (_, index) => ({
      key: `k${index}`, label: `Keyword dài ${index}`, count: 40 - index, conversationIds: [String(index)],
    }))
    await sparse.setProps({ items: crowded })
    await runFrames()
    const sizes = lastRender()[1].list!.map(item => item[1] as number)
    expect(sizes[0]).toBeLessThan(sparseTop)
    expect(sizes[0]).toBeGreaterThan(sizes.at(-1)!)
    expect(Math.min(...sizes)).toBeGreaterThanOrEqual(11)
  })

  it('sizes words from canvas text metrics and stretches the shape to the host box', async () => {
    width = 200
    await render()
    const estimatedTop = lastRender()[1].list![0]![1] as number
    expect(lastRender()[1].ellipticity).toBeCloseTo(134 / 94)
    const mask = (mocks.render.mock.calls.at(-1)![0] as HTMLCanvasElement[])[0]!
    const ellipse = (mask.getContext('2d') as unknown as { ellipse: ReturnType<typeof vi.fn> }).ellipse
    expect(ellipse).toHaveBeenCalledWith(100, 140, 94, 134, 0, 0, 2 * Math.PI)
    const measureText = vi.fn((text: string) => ({ width: text.length * 40 }))
    vi.mocked(HTMLCanvasElement.prototype.getContext).mockReturnValue({
      fillRect: vi.fn(), beginPath: vi.fn(), arc: vi.fn(), ellipse: vi.fn(), moveTo: vi.fn(),
      lineTo: vi.fn(), closePath: vi.fn(), fill: vi.fn(), measureText,
    } as unknown as CanvasRenderingContext2D)
    await render()
    expect(measureText).toHaveBeenCalledWith('Áo xanh')
    expect(lastRender()[1].list![0]![1]).toBeGreaterThan(estimatedTop)
  })

  it('keeps frequent products prominent when a rare label exceeds the shape width', async () => {
    width = 200
    const wrapper = await render()
    const products = [
      { key: 'e24', label: 'E-24', count: 144, conversationIds: [] },
      { key: 'of618', label: 'OF618', count: 121, conversationIds: [] },
      { key: 'ff901', label: 'FF901', count: 20, conversationIds: [] },
      { key: 'long', label: 'Tên sản phẩm rất dài vượt quá chiều rộng của khung wordcloud', count: 1, conversationIds: [] },
    ]
    await wrapper.setProps({ items: products })
    for (const shape of ['circle', 'diamond', 'star']) {
      await wrapper.get('select').setValue(shape)
      await runFrames()
      const sizes = lastRender()[1].list!.map(item => item[1] as number)
      expect(sizes[0]).toBeGreaterThanOrEqual(18)
      expect(sizes[0]).toBeGreaterThan(sizes[1]!)
      expect(sizes[1]).toBeGreaterThan(sizes[2]!)
      expect(sizes[2]).toBeGreaterThan(sizes[3]!)
    }
    expect(products.map(item => item.count)).toEqual([144, 121, 20, 1])
  })

  it.each([200, 250, 320])('keeps dominant counts prominent through every shape at %ipx', async (hostWidth) => {
    width = hostWidth
    const wrapper = await render()
    const products = [
      { key: 'e24', label: 'E-24', count: 144, conversationIds: [] },
      { key: 'of618', label: 'OF618', count: 121, conversationIds: [] },
      { key: 'ff901', label: 'FF901', count: 20, conversationIds: [] },
      ...Array.from({ length: 37 }, (_, index) => ({
        key: `rare${index}`, label: `Sản phẩm khác ${index}`, count: 1, conversationIds: [],
      })),
    ]
    await wrapper.setProps({ items: products })
    for (const shape of ['circle', 'diamond', 'star', 'diamond', 'circle']) {
      await wrapper.get('select').setValue(shape)
      await runFrames()
      const options = lastRender()[1]
      expect(options.shape).toBe(shape)
      expect(options.rotateRatio).toBe(0)
      const sizes = options.list!.map(item => item[1] as number)
      expect(sizes[0]).toBeGreaterThanOrEqual(36)
      expect(sizes[0]).toBeGreaterThan(sizes[1]!)
      expect(sizes[1]).toBeGreaterThan(2 * sizes[2]!)
      expect(sizes[2]).toBeGreaterThan(sizes[3]!)
      const word = draw(lastRender()[0], options.list![0]!)
      expect(word.title).toBe('E-24: 144 hội thoại')
      word.click()
    }
    expect(wrapper.emitted('select')).toEqual(Array.from({ length: 5 }, () => ['e24']))
    expect(products.slice(0, 3).map(item => item.count)).toEqual([144, 121, 20])
  })

  it('preserves distinct source keys and true counts when duplicate labels shrink', async () => {
    const wrapper = await render()
    const [host, options] = lastRender()
    const list = options.list!
    expect(list.map(item => item[2])).toEqual(['sku:first', 'name:second'])
    list[0]![1] = 1
    const first = draw(host, list[0]!)
    const second = draw(host, list[1]!)
    expect(first.getAttribute('aria-label')).toBe('Áo xanh: 9 hội thoại, xem nguồn phân loại')
    expect(first.title).toBe('Áo xanh: 9 hội thoại')
    expect(second.getAttribute('aria-label')).toContain('2 hội thoại')
    expect(first.getAttribute('role')).toBe('button')
    expect(first.tabIndex).toBe(0)
    first.click()
    second.click()
    expect(wrapper.emitted('select')).toEqual([['sku:first'], ['name:second']])
    expect(items.map(item => item.count)).toEqual([9, 2])
  })

  it('selects with Enter and Space and ignores undrawn words and other keys', async () => {
    const wrapper = await render()
    const [host, options] = lastRender()
    const span = draw(host, options.list![0]!)
    for (const key of ['Enter', ' ']) {
      const event = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true })
      span.dispatchEvent(event)
      expect(event.defaultPrevented).toBe(true)
    }
    span.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }))
    draw(host, options.list![1]!, false).click()
    expect(wrapper.emitted('select')).toEqual([['sku:first'], ['sku:first']])
  })

  it('cleans only the unmounted host without globally stopping other segments', async () => {
    const first = await render()
    const second = await render()
    const firstStart = vi.fn()
    const secondStart = vi.fn()
    first.get('.wordcloud').element.addEventListener('wordcloudstart', firstStart)
    second.get('.wordcloud').element.addEventListener('wordcloudstart', secondStart)
    observers[0]!.resize()
    first.unmount()
    wrappers.splice(wrappers.indexOf(first), 1)
    expect(firstStart).toHaveBeenCalledOnce()
    expect(secondStart).not.toHaveBeenCalled()
    expect(observers[0]!.disconnect).toHaveBeenCalledOnce()
    expect(observers[1]!.disconnect).not.toHaveBeenCalled()
    const calls = mocks.render.mock.calls.length
    observers[0]!.resize()
    await runFrames()
    expect(mocks.render).toHaveBeenCalledTimes(calls)
    observers[1]!.resize()
    await runFrames()
    expect(mocks.render).toHaveBeenCalledTimes(calls + 1)
    expect(mocks.stop).not.toHaveBeenCalled()
  })
})
