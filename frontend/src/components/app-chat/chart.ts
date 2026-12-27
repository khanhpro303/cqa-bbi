/**
 * What a chart of an answer says around its drawing: colors, number format,
 * legend, table. The assistant gives data and a type, never looks. plot.ts
 * draws with chart.js and is loaded with the first chart; a funnel and a
 * heatmap are plain HTML (ChartFunnel, ChartHeatmap).
 */
import type { Chart, ChartType } from './types'

/** Names the page adds to the data. */
export interface ChartWords { others: (n: number) => string; up: string; down: string; total: string; item: string; value: string; share: string; ofFirst: string; size: string }

/** Eight colors in a fixed order, checked to stay apart for color-blind readers on both surfaces. */
const SERIES = {
  light: ['#257de0', '#f47230', '#00b894', '#f2a600', '#ee7fac', '#008a17', '#6a4ce2', '#ec4647'],
  dark: ['#338ced', '#e76624', '#00a888', '#d28e05', '#e24d8b', '#0aac23', '#9887ef', '#eb6263'],
}
/** The rest, a total: no series of its own. */
const NEUTRAL = { light: '#8b93a1', dark: '#7f8694' }
export const seriesColor = (index: number, dark: boolean) => SERIES[dark ? 'dark' : 'light'][index]!
export const neutral = (dark: boolean) => NEUTRAL[dark ? 'dark' : 'light']

/** Points of any two series can meet: a shape tells them apart besides the color. */
export const SHAPES = ['circle', 'triangle', 'rect', 'rectRot'] as const

const PARTS: ChartType[] = ['pie', 'doughnut', 'polar_area']
export const isParts = (chart: Chart) => PARTS.includes(chart.type)
export const isPoints = (chart: Chart) => chart.type === 'scatter' || chart.type === 'bubble'
/** Drawn by chart.js; the others are HTML. */
export const isPlot = (type: string) => Object.hasOwn(KINDS, type)

/** The type chart.js has for each. */
export const KINDS: Partial<Record<ChartType, 'bar' | 'line' | 'pie' | 'doughnut' | 'polarArea' | 'radar' | 'scatter' | 'bubble'>> = {
  column: 'bar', bar: 'bar', combo: 'bar', waterfall: 'bar', line: 'line', area: 'line', pie: 'pie', doughnut: 'doughnut', polar_area: 'polarArea',
  radar: 'radar', scatter: 'scatter', bubble: 'bubble',
}

/** The value of a gap, in words. */
export const NONE = '–'

/** Numbers in the reader's language, with the unit of the chart. */
export function chartFormat(chart: Pick<Chart, 'unit'> & Partial<Pick<Chart, 'series'>>, locale: string) {
  // Two decimals, or as many as keep different numbers of the chart apart.
  const all = [...new Set((chart.series ?? []).flatMap(s => s.points?.flatMap(p => [p.x, p.y]) ?? s.values ?? []))].filter(v => v !== null)
  const decimals = [2, 3, 4, 6].find(n => new Set(all.map(v => v.toFixed(n))).size === all.length) ?? 8
  const exact = new Intl.NumberFormat(locale, { maximumFractionDigits: decimals })
  /** A cost of 0.0031 is not 0. */
  const small = new Intl.NumberFormat(locale, { maximumSignificantDigits: Math.max(4, decimals) })
  const tiny = new Intl.NumberFormat(locale, { notation: 'scientific', maximumFractionDigits: 3 })
  const compact = new Intl.NumberFormat(locale, { notation: 'compact', maximumSignificantDigits: 3 })
  const share = new Intl.NumberFormat(locale, { style: 'percent', maximumFractionDigits: 1 })
  const unit = chart.unit === '%' ? '%' : chart.unit ? ` ${chart.unit}` : ''
  const plain = (value: number) => {
    const size = Math.abs(value)
    return (size >= 1 || !size ? exact : size < 1e-6 ? tiny : small).format(value)
  }
  const end = unit === '%' ? unit : ''
  return {
    plain,
    exact: (value: number) => plain(value) + unit,
    /** Where there is little room: short from ten thousand on. */
    short: (value: number) => (Math.abs(value) >= 10_000 ? compact.format(value) : plain(value)) + end,
    share: (part: number | null | undefined, whole: number | null | undefined) => (whole && typeof part === 'number' ? share.format(part / whole) : NONE),
    /** For an axis: as many digits as it takes to tell one line of the grid from the next. */
    tick: (value: number, _index: number, all: { value: number }[]) => {
      const largest = Math.max(...all.map(tick => Math.abs(tick.value)))
      const step = Math.abs((all[1]?.value ?? 0) - (all[0]?.value ?? 0)) || largest || 1
      const thousands = largest >= 10_000 && Math.abs(value) >= 1000 ? 1000 ** Math.floor(Math.log10(Math.abs(value)) / 3 + 1e-9) : 1
      if (largest && largest < 1e-6) return tiny.format(value) + end
      const digits = Math.min(12, Math.max(0, Math.ceil(-Math.log10(step / thousands) - 1e-9)))
      return new Intl.NumberFormat(locale, { ...(thousands > 1 ? { notation: 'compact' as const } : {}), maximumFractionDigits: digits }).format(value) + end
    },
  }
}
/** Adds without the noise of binary fractions: 0.1 + 0.2 - 0.3 is 0. */
export const add = (a: number, b: number) => Number((a + b).toFixed(10))

export type Format = ReturnType<typeof chartFormat>

export interface Part { label: string; value: number; color: string }
/** The parts of a whole. More than there are colors: the small ones become one, "others"; the table names them all. */
export function partsOf(chart: Chart, dark: boolean, words: ChartWords): Part[] {
  const all = (chart.labels ?? []).flatMap((label, i) => { const value = chart.series[0]?.values?.[i] ?? null; return value === null ? [] : [{ label, value }] })
  const most = SERIES.light.length
  const kept = all.length <= most ? new Set(all) : new Set([...all].sort((a, b) => b.value - a.value).slice(0, most - 1))
  const rest = all.filter(part => !kept.has(part))
  const parts = all.filter(part => kept.has(part)).map((part, i) => ({ ...part, color: seriesColor(i, dark) }))
  return rest.length ? [...parts, { label: words.others(rest.length), value: rest.reduce((sum, part) => sum + part.value, 0), color: neutral(dark) }] : parts
}

export interface LegendItem { label: string; color: string; shape: 'box' | 'line' | (typeof SHAPES)[number]; value?: string }
/** What the colors mean; nothing when there is one series. */
export function legendOf(chart: Chart, dark: boolean, words: ChartWords, locale: string): LegendItem[] {
  if (isParts(chart)) {
    const parts = partsOf(chart, dark, words), whole = parts.reduce((sum, part) => sum + part.value, 0), format = chartFormat(chart, locale)
    return parts.map(({ label, value, color }) => ({ label, color, shape: 'box', value: `${format.exact(value)} · ${format.share(value, whole)}` }))
  }
  if (chart.type === 'waterfall') {
    return [[words.up, seriesColor(0, dark)], [words.down, seriesColor(1, dark)], [words.total, neutral(dark)]].map(([label, color]) => ({ label: label!, color: color!, shape: 'box' }))
  }
  if (chart.type === 'heatmap' || chart.series.length < 2) return []
  return chart.series.map((series, i) => ({
    label: series.name ?? '', color: seriesColor(i, dark),
    shape: isPoints(chart) ? SHAPES[i]! : chart.type === 'line' || series.as === 'line' ? 'line' : 'box',
  }))
}

/** The numbers as rows, the first one being the head. Every value of the chart is here. */
export function tableOf(chart: Chart, words: ChartWords, locale: string): string[][] {
  const format = chartFormat(chart, locale)
  const labels = chart.labels ?? []
  const value = (v: number | null | undefined) => (v === null || v === undefined ? NONE : format.plain(v))
  const unit = chart.unit ? ` (${chart.unit})` : ''
  if (isPoints(chart)) {
    const named = chart.series.length > 1
    const sized = chart.type === 'bubble'
    return [
      [words.item, ...(named ? [''] : []), chart.x_title || 'X', chart.y_title || 'Y', ...(sized ? [words.size] : [])],
      ...chart.series.flatMap(series => (series.points ?? []).map(point =>
        [point.label || NONE, ...(named ? [series.name ?? ''] : []), format.plain(point.x), format.plain(point.y), ...(sized ? [value(point.size)] : [])])),
    ]
  }
  const only = chart.series.length === 1 ? chart.series[0]!.values ?? [] : null
  const sum = (only ?? []).reduce<number>((total, v) => add(total, v ?? 0), 0)
  if (only && (isParts(chart) || chart.type === 'funnel')) {
    const whole = isParts(chart) ? sum : only[0] ?? 0
    return [[words.item, words.value + unit, isParts(chart) ? words.share : words.ofFirst], ...labels.map((label, i) => [label, value(only[i]), format.share(only[i], whole)])]
  }
  const rows = [[chart.x_title || words.item, ...chart.series.map(series => (series.name || chart.y_title || words.value) + unit)],
    ...labels.map((label, i) => [label, ...chart.series.map(series => value(series.values?.[i]))])]
  return chart.type === 'waterfall' ? [...rows, [words.total, value(sum)]] : rows
}

/** The height of the plot, known before chart.js is there: nothing jumps when it comes. */
export function plotHeight(chart: Chart): number {
  if (chart.type === 'bar') {
    const thick = chart.stack ? 1 : chart.series.length
    return Math.min(1200, Math.max(140, (chart.labels?.length ?? 0) * (14 + 14 * thick) + 40))
  }
  return isParts(chart) ? 220 : chart.type === 'radar' ? 300 : 260
}
