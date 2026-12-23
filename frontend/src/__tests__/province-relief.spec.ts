// @vitest-environment happy-dom
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import type { FeatureCollection, Geometry } from 'geojson'
import { ref } from 'vue'
import ProvinceRelief from '../components/geo/ProvinceRelief.vue'
import { buildRelief, fitView, paintOrder, project, raise, spring, stepSpring } from '../components/geo/provinceRelief'
import type { ProvinceProperties } from '../components/geo/vietnamMap'

vi.mock('vuetify', () => ({ useTheme: () => ({ current: ref({ dark: false }), global: { name: ref('light') } }) }))

const map = JSON.parse(readFileSync(resolve(process.cwd(), 'public/maps/vietnam-provinces.geojson'), 'utf8')) as FeatureCollection<Geometry, ProvinceProperties>
const relief = buildRelief(map)
const PITCH = 0.84

describe('relief geometry', () => {
  it('has every province and both far archipelagos', () => {
    expect(relief.provinces).toHaveLength(map.features.length)
    for (const { name, at } of relief.names) {
      const near = relief.provinces.flatMap(({ islets, rings }) => [...islets, ...rings.map(ring => [ring[0]!, ring[1]!] as [number, number])])
        .filter(([x, y]) => x > relief.land.x1 && Math.hypot(x - at[0], y - at[1]) < 2)
      expect(near.length, name).toBeGreaterThan(5)
    }
  })

  it.each([[830, 540], [480, 720], [356, 340], [320, 300]])('fits the whole country in a %i×%i stage, far islands included', (width, height) => {
    const view = fitView(relief, width, height, PITCH, 1.25)
    for (const { rings, islets, name } of relief.provinces) {
      const points = [...islets.map(([x, y]) => project(view, x, y, 0)), ...rings.flatMap(ring => {
        const { foot } = raise(view, ring, 0)
        return Array.from({ length: foot.length / 2 }, (_, i) => [foot[i * 2]!, foot[i * 2 + 1]!])
      })]
      for (const [x, y] of points) {
        expect(x, name).toBeGreaterThanOrEqual(0)
        expect(x, name).toBeLessThanOrEqual(width)
        expect(y, name).toBeGreaterThanOrEqual(0)
        expect(y, name).toBeLessThanOrEqual(height)
      }
    }
    // Folding the sea leaves the land most of a narrow stage.
    const [west] = project(view, relief.all.x0, relief.land.y1, 0)
    const [east] = project(view, relief.land.x1, relief.land.y1, 0)
    if (width < 500) expect((east - west) / width).toBeGreaterThan(0.55)
  })

  it('paints what stands behind first, whatever the shape of a border', () => {
    // A bar behind the small block, with a tail that pulls its middle far in front.
    const bar = Float64Array.from([0, 0, 10, 0, 10, 30, 9, 30, 9, 1, 0, 1])
    const block = Float64Array.from([1, 4, 5, 4, 5, 5, 1, 5])
    expect(paintOrder([[block], [bar]])).toEqual([1, 0])
    expect(paintOrder([[bar], [block]])).toEqual([0, 1])
  })

  it('comes to rest exactly on the target', () => {
    const item = spring(0)
    item.target = 1
    let steps = 0
    while (stepSpring(item, 1 / 60)) expect(++steps).toBeLessThan(240)
    expect(item).toEqual({ value: 1, target: 1, speed: 0 })
  })
})

describe('ProvinceRelief', () => {
  // Enough of a canvas to hit-test for real: a path is a list of outlines.
  class Path {
    rings: [number, number][][]
    constructor(from?: Path) { this.rings = from ? [...from.rings] : [] }
    moveTo(x: number, y: number) { this.rings.push([[x, y]]) }
    lineTo(x: number, y: number) { this.rings.at(-1)!.push([x, y]) }
    arc() {}
    closePath() {}
    addPath(path: Path) { this.rings.push(...path.rings) }
  }
  const inside = (ring: [number, number][], x: number, y: number) => ring.reduce((hit, [ax, ay], i) => {
    const [bx, by] = ring[(i + 1) % ring.length]!
    return (ay > y) !== (by > y) && x < (bx - ax) * (y - ay) / (by - ay) + ax ? !hit : hit
  }, false)
  const written: string[] = []
  const context = new Proxy({} as Record<string, unknown>, {
    get: (target, key: string) => key in target ? target[key] : {
      isPointInPath: (path: Path, x: number, y: number) => path.rings.some(ring => inside(ring, x, y)),
      measureText: () => ({ width: 10 }),
      fillText: (text: string) => { written.push(text) },
    }[key] ?? (() => {}),
  })

  let frames: FrameRequestCallback[] = []
  let clock = 0
  function play(limit = 600) {
    let count = 0
    while (frames.length && count < limit) {
      count++
      const due = frames
      frames = []
      due.forEach(frame => frame(clock += 16))
    }
    return count
  }

  let wrapper: VueWrapper | undefined
  beforeEach(() => {
    frames = []
    written.length = 0
    vi.stubGlobal('Path2D', Path)
    vi.stubGlobal('requestAnimationFrame', (frame: FrameRequestCallback) => frames.push(frame))
    vi.stubGlobal('cancelAnimationFrame', () => { frames = [] })
    vi.stubGlobal('ResizeObserver', class {
      run: () => void
      constructor(run: () => void) { this.run = run }
      observe() { this.run() }
      disconnect() {}
    })
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(context as never)
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(830)
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(540)
  })
  afterEach(() => {
    wrapper?.unmount()
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  async function show(ok = true) {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok, json: async () => map })))
    wrapper = mount(ProvinceRelief, {
      props: { values: { '79': 155, '01': 42 }, label: 'Bản đồ' },
      slots: { card: '<b>{{ params.code }}</b>', failed: 'Không tải được' }, global: { stubs: { VIcon: true } },
    })
    await flushPromises()
    return wrapper
  }
  /** The middle of a province's top, `height` above the sea. */
  const at = (code: string, height = 0.12) => {
    const [x, y] = project(fitView(relief, 830, 540, PITCH, 1.25), ...relief.provinces.find(item => item.code === code)!.label, height)
    return { clientX: x, clientY: y, button: 0, pointerId: 1, pointerType: 'mouse' }
  }

  it('says so when the map cannot load', async () => {
    const w = await show(false)
    expect(w.get('.failed').text()).toContain('Không tải được')
    expect(frames).toHaveLength(0)
  })

  it('stops drawing once everything has come to rest', async () => {
    await show()
    expect(play()).toBeLessThan(400)
    expect(frames).toHaveLength(0)
    expect(written).toEqual(expect.arrayContaining(['155', '42', 'Hoàng Sa', 'Trường Sa']))
  })

  it('points at any province, picks one with a value, and turns when dragged', async () => {
    const w = await show()
    play()
    const canvas = w.get('[data-testid="province-relief"]')
    Object.assign(canvas.element, { setPointerCapture: () => {} })
    await canvas.trigger('pointermove', at('01', 0.78))
    expect(w.emitted('update:active')!.at(-1)).toEqual(['01'])
    await canvas.trigger('pointerdown', at('01', 0.78))
    await canvas.trigger('pointerup', at('01', 0.78))
    expect(w.emitted('select')).toEqual([['01']])
    await canvas.trigger('pointerdown', at('14'))
    await canvas.trigger('pointerup', at('14'))
    expect(w.emitted('update:active')!.at(-1)).toEqual(['14'])
    expect(w.emitted('select')).toHaveLength(1)

    // A drag picks nothing, and the map swings back by itself.
    await canvas.trigger('pointerdown', at('01', 0.78))
    await canvas.trigger('pointermove', { ...at('01', 0.78), clientX: at('01', 0.78).clientX + 120 })
    play()
    await canvas.trigger('pointermove', { ...at('01', 0.78), clientX: at('01', 0.78).clientX + 121 })
    await canvas.trigger('pointerup', at('01', 0.78))
    expect(w.emitted('select')).toHaveLength(1)
    play()
    await canvas.trigger('pointermove', at('79', 1.25))
    expect(w.emitted('update:active')!.at(-1)).toEqual(['79'])
  })

  it('shows the card of the active province, but not of the picked one', async () => {
    const w = await show()
    await w.setProps({ active: '79' })
    expect(w.get('.card').text()).toBe('79')
    await w.setProps({ selected: '79' })
    expect(w.find('.card').exists()).toBe(false)
  })
})
