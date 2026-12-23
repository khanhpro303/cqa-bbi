// @vitest-environment happy-dom
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import type { FeatureCollection, Geometry } from 'geojson'
import { buildProvinceShapes, ISLET_SIZE, SHAPE_SIZE } from '../components/geo/provinceShapes'
import type { ProvinceProperties } from '../components/geo/vietnamMap'

const map = JSON.parse(readFileSync(resolve(process.cwd(), 'public/maps/vietnam-provinces.geojson'), 'utf8')) as FeatureCollection<Geometry, ProvinceProperties>
const points = (path: string) => (path.match(/-?[\d.]+ -?[\d.]+/g) || []).map(pair => pair.split(' ').map(Number) as [number, number])

beforeEach(() => vi.resetModules())
afterEach(() => vi.unstubAllGlobals())

it('draws every province of the shared map, whole and inside its box, in a color of its own', () => {
  const shapes = buildProvinceShapes(map)
  expect(shapes.map(shape => shape.code)).toEqual(map.features.map(feature => feature.properties.code).sort())
  expect(new Set(shapes.map(shape => shape.hue)).size).toBe(shapes.length)
  for (const shape of shapes) {
    const all = [...points(shape.land), ...points(shape.islets)]
    const xs = all.map(([x]) => x)
    const ys = all.map(([, y]) => y)
    expect(Math.min(...xs, ...ys), shape.name).toBeGreaterThanOrEqual(0)
    expect(Math.max(...xs, ...ys), shape.name).toBeLessThanOrEqual(SHAPE_SIZE)
    // The picture fills its box, however far the province's islands lie.
    expect(Math.max(Math.max(...xs) - Math.min(...xs), Math.max(...ys) - Math.min(...ys)), shape.name).toBeGreaterThan(80)
  }
})

it.each([['48', 'Hoàng Sa'], ['56', 'Trường Sa']])('keeps the far archipelago of province %s (%s) east of a readable mainland', code => {
  const shape = buildProvinceShapes(map).find(item => item.code === code)!
  const mainland = points(shape.land.split('Z')[0]!)
  const east = Math.max(...mainland.map(([x]) => x))
  const height = Math.max(...mainland.map(([, y]) => y)) - Math.min(...mainland.map(([, y]) => y))
  const islands = points(shape.islets).filter(([x]) => x > east + ISLET_SIZE)
  expect(islands.length).toBeGreaterThan(5)
  expect(height).toBeGreaterThan(30)
})

it('finds a province by code or by any spelling of its name, on one download, and shows a pin otherwise', async () => {
  const fetchMap = vi.fn(async () => ({ ok: true, json: async () => map }))
  vi.stubGlobal('fetch', fetchMap)
  const { default: ProvinceShape } = await import('../components/geo/ProvinceShape.vue')
  const stubs = { VIcon: { template: '<i><slot /></i>' } }
  const places: { code?: string; name?: string }[] = [{ code: '38' }, { name: 'THANH HÓA' }, { name: 'Thanh Hoá' }, { name: 'Atlantis' }, {}]
  const pictures = places
    .map(props => mount(ProvinceShape, { props, global: { stubs } }))
  await flushPromises()
  const drawn = pictures.slice(0, 3).map(picture => picture.get('path.land').attributes('d'))
  expect(drawn[0]).toMatch(/^M/)
  expect(drawn[1]).toBe(drawn[0])
  expect(drawn[2]).toBe(drawn[0])
  expect(pictures[3]!.text()).toBe('mdi-map-marker-outline')
  expect(pictures[4]!.text()).toBe('mdi-map-marker-question-outline')
  expect(fetchMap).toHaveBeenCalledOnce()
})

it('falls back to a pin when the map cannot load, and the next page tries again', async () => {
  const fetchMap = vi.fn(async () => ({ ok: false }))
  vi.stubGlobal('fetch', fetchMap)
  const { default: ProvinceShape } = await import('../components/geo/ProvinceShape.vue')
  const show = () => mount(ProvinceShape, { props: { code: '79' }, global: { stubs: { VIcon: { template: '<i><slot /></i>' } } } })
  const picture = show()
  await flushPromises()
  expect(picture.text()).toBe('mdi-map-marker-outline')
  show()
  await flushPromises()
  expect(fetchMap).toHaveBeenCalledTimes(2)
})
