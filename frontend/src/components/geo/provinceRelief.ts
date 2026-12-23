import type { FeatureCollection, Geometry } from 'geojson'
import { boxOf, colorProvinces, outlinesOf, simplify, type Box, type Point } from './provinceShapes'
import { archipelagos, type ProvinceProperties } from './vietnamMap'

// The geometry of ProvinceRelief.vue: every province as a block standing on the
// sea, seen by a camera that tilts and turns. Plain math on the shared map, so
// it needs no 3D library and no WebGL.
//
// Map units are degrees of latitude: x east, y south, z up.

export interface ReliefProvince {
  code: string
  name: string
  hue: number
  /** Outlines as x, y, x, y…, all turning the same way, so a wall knows its side. */
  rings: Float64Array[]
  /** Islands too small for a block. */
  islets: Point[]
  label: Point
}
export interface Relief {
  provinces: ReliefProvince[]
  names: { name: string; at: Point }[]
  /** The mainland and the islands beside it. */
  land: Box
  /** Everything, with the far archipelagos. */
  all: Box
}

const SHRINK = Math.cos(16 * Math.PI / 180)
// About half a pixel on a large screen.
const TOLERANCE = 0.016
const ISLET = 0.07
// An outline this far from its province's largest one lies out at sea.
const FAR = 1.5

const place = (lng: number, lat: number): Point => [lng * SHRINK, -lat]

function clockwise(points: Point[]) {
  let area = 0
  points.forEach(([x, y], i) => {
    const [nx, ny] = points[(i + 1) % points.length]!
    area += x * ny - nx * y
  })
  return area >= 0 ? points : [...points].reverse()
}

export function buildRelief(map: FeatureCollection<Geometry, ProvinceProperties>): Relief {
  const coast: Point[] = []
  const sea: Point[] = []
  const provinces = colorProvinces(map).map(({ code, name, hue, geometry, labelLng, labelLat }) => {
    const outlines = outlinesOf(geometry)
      .map(ring => ring.map(position => place(position[0]!, position[1]!)))
      .map(points => ({ points, box: boxOf(points) }))
      .sort((a, b) => (b.box.x1 - b.box.x0) * (b.box.y1 - b.box.y0) - (a.box.x1 - a.box.x0) * (a.box.y1 - a.box.y0))
    const rings: Float64Array[] = []
    const islets: Point[] = []
    for (const { points, box } of outlines) {
      const corners: Point[] = [[box.x0, box.y0], [box.x1, box.y1]]
      sea.push(...corners)
      if (box.x0 - outlines[0]!.box.x1 < FAR) coast.push(...corners)
      if (Math.max(box.x1 - box.x0, box.y1 - box.y0) > ISLET) {
        rings.push(Float64Array.from(clockwise(simplify(points, TOLERANCE).slice(0, -1)).flat()))
      } else {
        const dot: Point = [(box.x0 + box.x1) / 2, (box.y0 + box.y1) / 2]
        if (islets.every(other => Math.hypot(other[0] - dot[0], other[1] - dot[1]) > ISLET)) islets.push(dot)
      }
    }
    return { code, name, hue, rings, islets, label: place(labelLng, labelLat) }
  })
  return { provinces, names: archipelagos.map(({ name, lng, lat }) => ({ name, at: place(lng, lat) })), land: boxOf(coast), all: boxOf(sea) }
}

// ---------- Camera ----------

export interface View {
  /** Radians: 0 looks straight down. */
  pitch: number
  /** Radians: turns the map around its middle. */
  yaw: number
  scale: number
  /** Where the middle of the map stands on the screen, and which point that is. */
  screen: Point
  center: Point
  /** East of the land, the open sea is folded to this share of its width. */
  foldFrom: number
  fold: number
}

// Far enough for a gentle perspective: the south, nearer, is a little larger.
const DISTANCE = 48
// Narrow screens fold the open sea, so the land stays large and the islands
// stay on the map, in their order and at their latitude.
const MIN_FOLD = 0.3

/** The camera as a function that writes screen points into an array: it runs for thousands of points a frame. */
function lens({ pitch, yaw, scale, screen: [middleX, middleY], center: [centerX, centerY], foldFrom, fold }: View) {
  const [sinYaw, cosYaw, sinPitch, cosPitch] = [Math.sin(yaw), Math.cos(yaw), Math.sin(pitch), Math.cos(pitch)]
  return (x: number, y: number, z: number, out: Float64Array | Point, at: number) => {
    const east = (x > foldFrom ? foldFrom + (x - foldFrom) * fold : x) - centerX
    const south = y - centerY
    const near = east * sinYaw + south * cosYaw
    const size = scale * DISTANCE / (DISTANCE - near * sinPitch - z * cosPitch)
    out[at] = middleX + (east * cosYaw - south * sinYaw) * size
    out[at + 1] = middleY + (near * cosPitch - z * sinPitch) * size
  }
}

export function project(view: View, x: number, y: number, z: number): Point {
  const point: Point = [0, 0]
  lens(view)(x, y, z, point, 0)
  return point
}

/** The view that fits the whole map, blocks up to `peak` high, in a stage of this size. */
export function fitView(relief: Relief, width: number, height: number, pitch: number, peak: number, margin = 18): View {
  const { land, all } = relief
  const room: Point = [Math.max(1, width - 2 * margin), Math.max(1, height - 2 * margin)]
  const view: View = { pitch, yaw: 0, scale: 1, screen: [0, 0], center: [0, (all.y0 + all.y1) / 2], foldFrom: land.x1, fold: 1 }
  const extent = () => {
    view.center[0] = (all.x0 + land.x1 + (all.x1 - land.x1) * view.fold) / 2
    return boxOf([all.y0, all.y1].flatMap(y => [
      project(view, all.x0, y, 0), project(view, all.x1, y, 0), project(view, all.x0, y, peak / 2), project(view, land.x1, y, peak / 2),
    ]))
  }
  let box = extent()
  const wanted = room[0] / (room[1] / (box.y1 - box.y0))
  view.fold = Math.min(1, Math.max(MIN_FOLD, (wanted - (land.x1 - all.x0)) / (all.x1 - land.x1)))
  box = extent()
  const scale = Math.min(room[0] / (box.x1 - box.x0), room[1] / (box.y1 - box.y0))
  view.scale = scale
  view.screen = [width / 2 - (box.x0 + box.x1) / 2 * scale, height / 2 - (box.y0 + box.y1) / 2 * scale]
  return view
}

// ---------- Painting ----------

/** One outline on the screen: its foot on the sea and its top, as x, y, x, y… */
export interface Block { foot: Float64Array; top: Float64Array }

export function raise(view: View, ring: Float64Array, height: number): Block {
  const foot = new Float64Array(ring.length)
  const top = new Float64Array(ring.length)
  const cast = lens(view)
  for (let i = 0; i < ring.length; i += 2) {
    cast(ring[i]!, ring[i + 1]!, 0, foot, i)
    cast(ring[i]!, ring[i + 1]!, height, top, i)
  }
  return { foot, top }
}

const COLUMNS = 120

/**
 * The order that lets a block nearer to the camera cover the ones behind it.
 * Down every column of the screen the provinces follow one another; sorting by
 * those pairs is right for borders of any shape, where sorting by a middle
 * point is not. `feet` holds each province's outlines on the sea.
 */
export function paintOrder(feet: Float64Array[][]): number[] {
  const box = boxOf(feet.flat().flatMap(ring => Array.from({ length: ring.length / 2 }, (_, i): Point => [ring[i * 2]!, ring[i * 2 + 1]!])))
  const width = (box.x1 - box.x0) / COLUMNS
  const columns: { y: number; index: number }[][] = Array.from({ length: COLUMNS }, () => [])
  feet.forEach((rings, index) => rings.forEach(ring => {
    for (let i = 0; i < ring.length; i += 2) {
      const next = (i + 2) % ring.length
      const [ax, ay, bx, by] = [ring[i]!, ring[i + 1]!, ring[next]!, ring[next + 1]!]
      const [from, to] = [Math.min(ax, bx), Math.max(ax, bx)]
      // Column middles crossed by this edge.
      for (let c = Math.max(0, Math.ceil((from - box.x0) / width - 0.5)); c < COLUMNS; c++) {
        const x = box.x0 + (c + 0.5) * width
        if (x >= to) break
        columns[c]!.push({ y: ay + (by - ay) * (x - ax) / (bx - ax), index })
      }
    }
  }))
  // behind[b][a]: in how many columns a comes right behind b, minus the reverse.
  const behind = feet.map(() => new Map<number, number>())
  for (const column of columns) {
    column.sort((a, b) => a.y - b.y)
    column.forEach(({ index }, i) => {
      const previous = column[i - 1]?.index
      if (previous === undefined || previous === index) return
      behind[index]!.set(previous, (behind[index]!.get(previous) || 0) + 1)
      behind[previous]!.set(index, (behind[previous]!.get(index) || 0) - 1)
    })
  }
  const order: number[] = []
  const seen = new Set<number>()
  const visit = (index: number) => {
    if (seen.has(index)) return
    seen.add(index)
    behind[index]!.forEach((columnsBehind, other) => { if (columnsBehind > 0) visit(other) })
    order.push(index)
  }
  feet.forEach((_, index) => visit(index))
  return order
}

// ---------- Motion ----------

export interface Spring { value: number; target: number; speed: number }
export const spring = (value: number): Spring => ({ value, target: value, speed: 0 })

/** Moves one step with a slight bounce. False once it rests on its target. */
export function stepSpring(item: Spring, seconds: number, stiffness = 150, damping = 19): boolean {
  item.speed += ((item.target - item.value) * stiffness - item.speed * damping) * seconds
  item.value += item.speed * seconds
  if (Math.abs(item.target - item.value) > 0.001 || Math.abs(item.speed) > 0.005) return true
  item.value = item.target
  item.speed = 0
  return false
}
