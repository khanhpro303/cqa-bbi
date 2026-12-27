// @vitest-environment happy-dom
import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, nextTick, withDirectives } from 'vue'

const engine = vi.hoisted(() => ({ reveal: vi.fn(), destroy: vi.fn(), create: vi.fn() }))
vi.mock('ascii-reveal/core', () => ({ createAsciiReveal: engine.create }))

let frames: FrameRequestCallback[] = []
function runFrames(times = 1) {
  for (let i = 0; i < times; i++) for (const frame of frames.splice(0)) frame(0)
}
let calm = false
let box = { left: 0, top: 0, right: 200, bottom: 40, width: 200, height: 40 }

async function load() {
  vi.resetModules()
  return (await import('../utils/asciiReveal')).vAsciiReveal
}
type Directive = Awaited<ReturnType<typeof load>>
const cards = (directive: Directive) => defineComponent({
  props: { ready: { type: Boolean, default: true }, count: { type: Number, default: 1 }, note: { type: String, default: '' } },
  setup: props => () => withDirectives(h('div', [h('p', { 'data-ascii': 'surface' }, [h('span', props.note), h('b', { 'data-ascii-value': '' }, String(props.count))])]), [[directive, props.ready]]),
})
const reply = (directive: Directive, modifiers = {}) => defineComponent({
  props: { text: { type: String, default: '' } },
  setup: props => () => withDirectives(h('div', props.text), [[directive, props.text, '', modifiers]]),
})

beforeEach(() => {
  frames = []
  calm = false
  box = { left: 0, top: 0, right: 200, bottom: 40, width: 200, height: 40 }
  engine.reveal.mockReset().mockResolvedValue(undefined)
  engine.destroy.mockReset()
  engine.create.mockReset().mockImplementation(() => ({ reveal: engine.reveal, destroy: engine.destroy }))
  vi.stubGlobal('requestAnimationFrame', (run: FrameRequestCallback) => frames.push(run))
  vi.stubGlobal('cancelAnimationFrame', (id: number) => { frames.splice(id - 1, 1) })
  vi.stubGlobal('matchMedia', () => ({ matches: calm }))
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({} as never)
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(() => box as DOMRect)
  vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockReturnValue(200)
})
afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals() })

describe('v-ascii-reveal', () => {
  it('plays an answer once, and again only when its text changes', async () => {
    const wrapper = mount(reply(await load()), { props: { text: 'Còn hàng' }, attachTo: document.body })
    runFrames()
    expect(engine.reveal).toHaveBeenCalledTimes(1)
    await wrapper.setProps({ text: 'Còn hàng' })
    runFrames()
    expect(engine.reveal).toHaveBeenCalledTimes(1)
    await wrapper.setProps({ text: 'Hết hàng' })
    runFrames()
    expect(engine.reveal).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toBe('Hết hàng')
  })

  it('waits for the numbers, then decodes only the number that changes', async () => {
    const wrapper = mount(cards(await load()), { props: { ready: false }, attachTo: document.body })
    runFrames()
    expect(engine.reveal).not.toHaveBeenCalled()
    await wrapper.setProps({ ready: true })
    runFrames()
    expect(engine.reveal.mock.lastCall![0].within).toBe(wrapper.element)
    await wrapper.setProps({ note: 'cuộc chat' })
    await nextTick()
    runFrames()
    expect(engine.reveal).toHaveBeenCalledTimes(1)
    await wrapper.setProps({ count: 2 })
    await vi.waitFor(() => expect(frames.length).toBe(1))
    runFrames()
    expect(engine.reveal).toHaveBeenCalledTimes(2)
    expect(engine.reveal.mock.lastCall![0].within).toBe(wrapper.get('b').element)
  })

  it('does nothing for people who ask for less motion, or without a canvas', async () => {
    calm = true
    mount(reply(await load()), { props: { text: 'a' }, attachTo: document.body })
    calm = false
    vi.mocked(HTMLCanvasElement.prototype.getContext).mockReturnValue(null)
    mount(reply(await load()), { props: { text: 'a' }, attachTo: document.body })
    expect(frames).toHaveLength(0)
    expect(engine.create).not.toHaveBeenCalled()
  })

  it('waits until a dialog stands still, and never longer than that', async () => {
    box = { ...box, width: 100 }
    const wrapper = mount(reply(await load()), { props: { text: 'a' }, attachTo: document.body })
    runFrames(5)
    expect(engine.reveal).not.toHaveBeenCalled()
    expect(wrapper.attributes()).toHaveProperty('data-ascii-wait')
    box = { ...box, width: 200 }
    runFrames()
    expect(engine.reveal).toHaveBeenCalledTimes(1)
    expect(wrapper.attributes()).not.toHaveProperty('data-ascii-wait')

    box = { ...box, width: 100 }
    const clock = vi.spyOn(performance, 'now').mockReturnValue(1000)
    const stuck = mount(reply(await load()), { props: { text: 'a' }, attachTo: document.body })
    runFrames(5)
    expect(stuck.attributes()).toHaveProperty('data-ascii-wait')
    clock.mockReturnValue(1800)
    runFrames()
    expect(stuck.attributes()).not.toHaveProperty('data-ascii-wait')
  })

  it('does not take the rounded width of a short word for a dialog that opens', async () => {
    box = { ...box, width: 17.4 }
    vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockReturnValue(17)
    mount(reply(await load()), { props: { text: 'Dạ' }, attachTo: document.body })
    runFrames()
    expect(engine.reveal).toHaveBeenCalledTimes(1)
  })

  it('plays what is further down when it is scrolled to, except in a chat', async () => {
    let arrive: (entries: unknown[]) => void = () => {}
    const observe = vi.fn()
    vi.stubGlobal('IntersectionObserver', class {
      constructor(run: typeof arrive) { arrive = run }
      observe = observe
      unobserve() {}
      disconnect() {}
    })
    box = { ...box, top: 5000, bottom: 5040 }
    mount(reply(await load(), { chat: true }), { props: { text: 'a' }, attachTo: document.body })
    runFrames()
    expect(observe).not.toHaveBeenCalled()

    const wrapper = mount(cards(await load()), { attachTo: document.body })
    runFrames()
    expect(engine.reveal).not.toHaveBeenCalled()
    const card = wrapper.get('p').element
    expect(observe).toHaveBeenCalledWith(card)
    box = { ...box, top: 0, bottom: 40 }
    arrive([{ isIntersecting: true, target: card }])
    runFrames()
    expect(engine.reveal).toHaveBeenCalledTimes(1)
    expect(engine.reveal.mock.lastCall![0].within).toBe(card)
  })

  it('starts afresh when the text changes while it plays', async () => {
    engine.reveal.mockReturnValue(new Promise(() => {}))
    const wrapper = mount(reply(await load()), { props: { text: 'a' }, attachTo: document.body })
    runFrames()
    await wrapper.setProps({ text: 'b' })
    runFrames()
    expect(engine.destroy).toHaveBeenCalledTimes(1)
    expect(engine.create).toHaveBeenCalledTimes(2)
  })

  it('gives the text back when drawing fails, and when the element goes', async () => {
    engine.reveal.mockImplementation(({ within }: { within: Element }) => {
      within.setAttribute('data-ar-t', '')
      return Promise.reject(new Error('no canvas'))
    })
    const wrapper = mount(reply(await load()), { props: { text: 'a' }, attachTo: document.body })
    runFrames()
    await vi.waitFor(() => expect(engine.destroy).toHaveBeenCalledTimes(1))
    expect(wrapper.attributes()).not.toHaveProperty('data-ar-t')

    engine.reveal.mockReturnValue(new Promise(() => {}))
    const gone = mount(reply(await load()), { props: { text: 'a' }, attachTo: document.body })
    runFrames()
    gone.unmount()
    expect(engine.destroy).toHaveBeenCalledTimes(2)
  })
})

describe('BotWaiting', () => {
  it('keeps every dot between dark and bright, in every figure and between them', async () => {
    const { FIGURES, STAY, light } = await import('../components/botWaiting')
    for (let time = 0; time < STAY * (FIGURES.length + 1); time += 0.05) {
      for (let y = 0; y < 4; y++) for (let x = 0; x < 11; x++) {
        const lit = light(time, x, y, 11, 4)
        expect(lit >= 0 && lit <= 1.0001).toBe(true)
      }
    }
  })

  it('shows its words and stays quiet for screen readers', async () => {
    vi.mocked(HTMLCanvasElement.prototype.getContext).mockReturnValue(null)
    const { default: BotWaiting } = await import('../components/BotWaiting.vue')
    const wrapper = mount(BotWaiting, { slots: { default: 'Đang trả lời' } })
    expect(wrapper.text()).toBe('Đang trả lời')
    expect(wrapper.get('canvas').attributes('aria-hidden')).toBe('true')
  })
})
