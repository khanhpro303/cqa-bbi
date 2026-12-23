// @vitest-environment happy-dom
import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import GuideSpotlight from '../components/guide/GuideSpotlight.vue'

/** A page 1300px tall whose lit element sits at `top`, on a phone. */
function page(top: number, name = 'here') {
  let scroll = 0
  const end = 1300 - 844
  vi.stubGlobal('innerWidth', 390)
  vi.stubGlobal('innerHeight', 844)
  Object.defineProperty(window, 'scrollY', { configurable: true, get: () => scroll })
  const to = vi.fn((next: number) => { scroll = Math.max(0, Math.min(next, end)) })
  window.scrollBy = ((options: ScrollToOptions) => to(scroll + options.top!)) as never
  window.scrollTo = ((options: ScrollToOptions) => to(options.top!)) as never
  const add = (guide: string, y: number) => {
    const node = document.createElement('div')
    node.dataset.guide = guide
    node.scrollIntoView = () => {}
    node.getBoundingClientRect = () => ({ left: 16, right: 374, width: 358, top: y - scroll, bottom: y - scroll + 80, height: 80 }) as DOMRect
    document.body.append(node)
    return node
  }
  add('page', 0)
  add(name, top)
  return { add, scrolled: () => scroll }
}
const show = (fallback?: string) => mount(GuideSpotlight, { props: { target: 'here', fallback, ready: true, phone: true }, slots: { default: '<p />' } })

beforeEach(() => { vi.useFakeTimers({ toFake: ['requestAnimationFrame', 'cancelAnimationFrame', 'performance'] }) })
afterEach(() => { vi.useRealTimers(); vi.unstubAllGlobals(); document.body.innerHTML = '' })

it('scrolls to an element near the end of the page and stays there', () => {
  const { scrolled } = page(1200)
  const wrapper = show()
  const seen = new Set<number>()
  vi.advanceTimersByTime(200)
  for (let i = 0; i < 40; i++) { vi.advanceTimersByTime(16); seen.add(scrolled()) }
  expect([...seen]).toEqual([1300 - 844])
  expect(wrapper.emitted('lit')).toHaveLength(1)
  wrapper.unmount()
})

it('lights the whole page while the element is missing, then the element once it is there', async () => {
  const { add } = page(200, 'other')
  const wrapper = show()
  vi.advanceTimersByTime(3000)
  expect(wrapper.emitted('lit')).toBeUndefined()
  vi.advanceTimersByTime(1500)
  expect(wrapper.emitted('lit')).toHaveLength(1)

  const late = add('here', 300)
  vi.advanceTimersByTime(300)
  late.click()
  expect(wrapper.emitted('touch')).toHaveLength(1)
  wrapper.unmount()
})

it('soon turns to the fallback when this person does not have the element', () => {
  const { add } = page(200, 'other')
  const board = add('board', 300)
  const wrapper = show('board')
  vi.advanceTimersByTime(1500)
  expect(wrapper.emitted('lit')).toHaveLength(1)
  board.click()
  expect(wrapper.emitted('touch')).toHaveLength(1)
  wrapper.unmount()
})
