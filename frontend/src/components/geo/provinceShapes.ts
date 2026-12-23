import type { FeatureCollection, Geometry, Position } from 'geojson'
import { shallowRef } from 'vue'
import { foldSearchText } from '../chat-memory/labels'
import { loadVietnamProvinces, type ProvinceProperties } from './vietnamMap'

// One small picture per province, cut from the shared map at run time: its
// outline, its islands and a color of its own. Nothing here names a province,
// so a new map file is all it takes when the borders change again.

export interface ProvinceShape {
  code: string
  name: string
  /** SVG path data in a 0 0 100 100 box. */
  land: string
  /** Islands too small to outline: zero-length strokes that round caps turn into dots. */
  islets: string
  /** Hue of the province's own color, in degrees. */
  hue: number
}

export type Point = [x: number, y: number]
export interface Box { x0: number; y0: number; x1: number; y1: number }

export const SHAPE_SIZE = 100
/** Stroke width of the islet dots, so a lone island still shows on a small tile. */
export const ISLET_SIZE = 2.6
const PADDING = 5
// An island further from the mainland than this share of its size would shrink
// the province to a speck (Hoàng Sa, Trường Sa, Côn Đảo). It is drawn closer,
// on its true side, the way printed maps use an inset. It is never left out.
const FAR = 0.5
const INSET = 0.42
const GAP = 0.08
const TOLERANCE = 0.45
// Turning the color wheel by the golden angle keeps neighbours, whose codes
// are close, far apart in color.
const GOLDEN_ANGLE = 137.508

export function boxOf(points: Point[]): Box {
  const box = { x0: Infinity, y0: Infinity, x1: -Infinity, y1: -Infinity }
  for (const [x, y] of points) {
    box.x0 = Math.min(box.x0, x)
    box.y0 = Math.min(box.y0, y)
    box.x1 = Math.max(box.x1, x)
    box.y1 = Math.max(box.y1, y)
  }
  return box
}

const widthOf = (box: Box) => box.x1 - box.x0
const heightOf = (box: Box) => box.y1 - box.y0
const centerOf = (box: Box): Point => [(box.x0 + box.x1) / 2, (box.y0 + box.y1) / 2]

function gapBetween(a: Box, b: Box) {
  return Math.hypot(Math.max(a.x0 - b.x1, b.x0 - a.x1, 0), Math.max(a.y0 - b.y1, b.y0 - a.y1, 0))
}

/** Douglas–Peucker: drops the points a picture this size cannot show. */
export function simplify(points: Point[], tolerance: number): Point[] {
  const keep = new Uint8Array(points.length)
  keep[0] = keep[points.length - 1] = 1
  const spans: [number, number][] = [[0, points.length - 1]]
  while (spans.length) {
    const [start, end] = spans.pop()!
    const [ax, ay] = points[start]!
    const dx = points[end]![0] - ax
    const dy = points[end]![1] - ay
    const length = dx * dx + dy * dy
    let furthest = tolerance
    let index = -1
    for (let i = start + 1; i < end; i++) {
      const px = points[i]![0] - ax
      const py = points[i]![1] - ay
      const t = length ? Math.max(0, Math.min(1, (px * dx + py * dy) / length)) : 0
      const distance = Math.hypot(px - t * dx, py - t * dy)
      if (distance > furthest) {
        furthest = distance
        index = i
      }
    }
    if (index > 0) {
      keep[index] = 1
      spans.push([start, index], [index, end])
    }
  }
  return points.filter((_, i) => keep[i])
}

export function outlinesOf(geometry: Geometry): Position[][] {
  if (geometry.type === 'Polygon') return geometry.coordinates.slice(0, 1)
  if (geometry.type === 'MultiPolygon') return geometry.coordinates.flatMap(polygon => polygon.slice(0, 1))
  return []
}

const coordinate = (value: number) => String(Math.round(value * 10) / 10)
const pair = ([x, y]: Point) => `${coordinate(x)} ${coordinate(y)}`

function drawProvince(geometry: Geometry) {
  const outlines = outlinesOf(geometry)
  if (!outlines.length) return { land: '', islets: '' }
  // Flat enough at this size: longitude shrinks with latitude, north is up.
  const latitudes = outlines.flatMap(ring => ring.map(position => position[1]!))
  const shrink = Math.cos((latitudes.reduce((sum, lat) => sum + lat, 0) / latitudes.length) * Math.PI / 180)
  const lands = outlines
    .map(ring => {
      const points = ring.map((position): Point => [position[0]! * shrink, -position[1]!])
      return { points, box: boxOf(points) }
    })
    .sort((a, b) => widthOf(b.box) * heightOf(b.box) - widthOf(a.box) * heightOf(a.box))
  const main = lands[0]!.box
  const size = Math.hypot(widthOf(main), heightOf(main))
  const near = lands.filter(land => gapBetween(main, land.box) <= FAR * size)
  const far = lands.filter(land => gapBetween(main, land.box) > FAR * size)

  if (far.length) {
    const home = boxOf(near.flatMap(land => land.points))
    const group = boxOf(far.flatMap(land => land.points))
    const scale = Math.min(1, INSET * size / Math.max(widthOf(group), heightOf(group), Number.EPSILON))
    const [hx, hy] = centerOf(home)
    const [gx, gy] = centerOf(group)
    const distance = Math.hypot(gx - hx, gy - hy)
    const ux = (gx - hx) / distance
    const uy = (gy - hy) / distance
    // Slide the inset out along its true direction until it clears the land.
    const reach = Math.min(
      ((widthOf(home) + widthOf(group) * scale) / 2 + GAP * size) / Math.abs(ux || Number.EPSILON),
      ((heightOf(home) + heightOf(group) * scale) / 2 + GAP * size) / Math.abs(uy || Number.EPSILON),
    )
    for (const land of far) {
      land.points = land.points.map(([x, y]): Point => [hx + ux * reach + (x - gx) * scale, hy + uy * reach + (y - gy) * scale])
    }
  }

  const drawn = [...near, ...far]
  const frame = boxOf(drawn.flatMap(land => land.points))
  const scale = (SHAPE_SIZE - 2 * PADDING) / Math.max(widthOf(frame), heightOf(frame))
  const [cx, cy] = centerOf(frame)
  let land = ''
  const dots: Point[] = []
  for (const { points } of drawn) {
    const placed = points.map(([x, y]): Point => [SHAPE_SIZE / 2 + (x - cx) * scale, SHAPE_SIZE / 2 + (y - cy) * scale])
    const box = boxOf(placed)
    if (Math.max(widthOf(box), heightOf(box)) > ISLET_SIZE) {
      land += `M${simplify(placed, TOLERANCE).slice(0, -1).map(pair).join('L')}Z`
    } else {
      const dot = centerOf(box)
      // A crowded archipelago stays a scatter of dots, not one blot.
      if (dots.every(other => Math.hypot(other[0] - dot[0], other[1] - dot[1]) > ISLET_SIZE * 1.15)) dots.push(dot)
    }
  }
  return { land, islets: dots.map(dot => `M${pair(dot)}h0`).join('') }
}

/** The provinces in code order, each with its color: the same one on every picture. */
export function colorProvinces(map: FeatureCollection<Geometry, ProvinceProperties>) {
  return [...map.features]
    .sort((a, b) => a.properties.code.localeCompare(b.properties.code))
    .map(({ properties, geometry }, index) => ({ ...properties, geometry, hue: Math.round((index * GOLDEN_ANGLE) % 360) }))
}

export function buildProvinceShapes(map: FeatureCollection<Geometry, ProvinceProperties>): ProvinceShape[] {
  return colorProvinces(map).map(({ code, name, hue, geometry }) => ({ code, name, hue, ...drawProvince(geometry) }))
}

// By code, and by name without marks: sources spell "Thanh Hóa" and "Thanh Hoá".
const shapes = shallowRef<ReadonlyMap<string, ProvinceShape>>(new Map())
let loading: Promise<void> | undefined

/** The shapes, once loaded: every picture on a page shares one download. */
export function useProvinceShapes() {
  loading ??= loadVietnamProvinces()
    .then(map => {
      shapes.value = new Map(buildProvinceShapes(map).flatMap(shape => [[shape.code, shape], [foldSearchText(shape.name), shape]]))
    })
    // Pictures only: without them the page shows a pin. The next page tries again.
    .catch(() => { loading = undefined })
  return shapes
}
