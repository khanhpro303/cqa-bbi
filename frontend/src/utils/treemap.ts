import type { AggregateItem } from './service-quality'

/** Width in px of a text at the given font size. Bold is used for counts. */
export type MeasureText = (text: string, fontSize: number, bold: boolean) => number

export interface TileLine {
  text: string
  count?: number
}

export interface TileLabel {
  fontSize: number
  lines: TileLine[]
}

export interface TreemapTile extends TileLabel {
  item: AggregateItem
  x: number
  y: number
  width: number
  height: number
}

export const TILE_GAP = 3
export const TILE_PADDING = 5
export const TILE_LINE_HEIGHT = 1.2
export const MIN_TILE_FONT = 11
const maxTileFont = 20

/** Wraps between words, never inside one, with the count after the last word. */
function wrapLabel(item: AggregateItem, fontSize: number, width: number, maxLines: number, measure: MeasureText): TileLine[] | null {
  const lines: TileLine[] = []
  let current = ''
  for (const word of item.label.trim().split(/\s+/)) {
    const joined = current ? `${current} ${word}` : word
    if (measure(joined, fontSize, false) <= width) {
      current = joined
      continue
    }
    if (!current || measure(word, fontSize, false) > width) return null
    lines.push({ text: current })
    current = word
  }
  const countWidth = measure(String(item.count), fontSize, true)
  if (countWidth > width) return null
  if (measure(`${current} `, fontSize, false) + countWidth <= width) lines.push({ text: current, count: item.count })
  else {
    // Keep the count next to a word when there is one to spare: "kính / trong 1".
    const split = current.lastIndexOf(' ')
    const word = current.slice(split + 1)
    if (split > 0 && measure(`${word} `, fontSize, false) + countWidth <= width) lines.push({ text: current.slice(0, split) }, { text: word, count: item.count })
    else lines.push({ text: current }, { text: '', count: item.count })
  }
  return lines.length <= maxLines ? lines : null
}

/** Largest readable label that fits completely inside the tile, or null. */
export function fitTileLabel(item: AggregateItem, width: number, height: number, measure: MeasureText): TileLabel | null {
  const innerWidth = width - TILE_GAP - TILE_PADDING * 2
  const innerHeight = height - TILE_GAP - TILE_PADDING * 2
  // Bigger tiles carry bigger text, so size reads as importance twice.
  const largest = Math.max(MIN_TILE_FONT, Math.min(maxTileFont, Math.round(9 + Math.sqrt(width * height) / 16)))
  for (let fontSize = largest; fontSize >= MIN_TILE_FONT; fontSize--) {
    const maxLines = Math.floor(innerHeight / (fontSize * TILE_LINE_HEIGHT))
    if (maxLines < 1) continue
    const lines = wrapLabel(item, fontSize, innerWidth, maxLines, measure)
    if (lines) return { fontSize, lines }
  }
  return null
}

interface Candidate { cost: number; tiles: TreemapTile[] }

/** Splits near half the total; both directions are tried and the more readable one wins. */
function arrange(items: AggregateItem[], x: number, y: number, width: number, height: number, measure: MeasureText): Candidate | null {
  if (items.length === 1) {
    const item = items[0]!
    const label = fitTileLabel(item, width, height, measure)
    if (!label) return null
    const elongation = Math.abs(Math.log(width / height / 1.4))
    const cost = elongation + (label.lines.length - 1) * 0.3
    return { cost, tiles: [{ item, x, y, width, height, ...label }] }
  }
  const total = items.reduce((sum, item) => sum + item.count, 0)
  let index = 1
  let subtotal = items[0]!.count
  while (index < items.length - 1 && Math.abs(subtotal + items[index]!.count - total / 2) < Math.abs(subtotal - total / 2)) {
    subtotal += items[index]!.count
    index++
  }
  const ratio = subtotal / total
  const first = items.slice(0, index)
  const second = items.slice(index)
  let best: Candidate | null = null
  for (const [w, h] of [[width * ratio, height], [width, height * ratio]] as const) {
    const a = arrange(first, x, y, w, h, measure)
    if (!a) continue
    const b = w < width
      ? arrange(second, x + w, y, width - w, height, measure)
      : arrange(second, x, y + h, width, height - h, measure)
    if (b && (!best || a.cost + b.cost < best.cost)) best = { cost: a.cost + b.cost, tiles: [...a.tiles, ...b.tiles] }
  }
  return best
}

/**
 * Treemap whose tile areas are proportional to the counts and whose labels are
 * always complete. When some names cannot be read, two orders of leaving
 * products out are tried and the one showing more products wins: the least
 * asked first, or the longest name for its count first.
 */
export function layoutTreemap(items: AggregateItem[], width: number, height: number, measure: MeasureText): { tiles: TreemapTile[]; hidden: AggregateItem[] } {
  const positive = items.filter(item => item.count > 0)
  if (width <= 0 || height <= 0) return { tiles: [], hidden: positive }
  const nameWidth = new Map(positive.map(item => [item, measure(item.label, MIN_TILE_FONT, false)]))
  const longest = (a: AggregateItem, b: AggregateItem) => nameWidth.get(b)! - nameWidth.get(a)!
  const leaveOutOrders = [
    [...positive].sort((a, b) => a.count - b.count || longest(a, b)),
    [...positive].sort((a, b) => nameWidth.get(b)! / b.count - nameWidth.get(a)! / a.count),
  ]
  let tiles: TreemapTile[] = []
  for (const order of leaveOutOrders) {
    for (let left = 0; positive.length - left > tiles.length; left++) {
      const out = new Set(order.slice(0, left))
      // The outer gap falls outside the box so tiles align with its edges.
      const result = arrange(positive.filter(item => !out.has(item)), 0, 0, width + TILE_GAP, height + TILE_GAP, measure)
      if (result) tiles = result.tiles
    }
  }
  const shown = new Set(tiles.map(tile => tile.item))
  return { tiles, hidden: positive.filter(item => !shown.has(item)) }
}
