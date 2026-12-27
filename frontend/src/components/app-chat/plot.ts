/** Draws a chart of an answer with chart.js: scales, marks and tooltips. */
import type { ChartConfiguration, ChartDataset, ChartOptions, Plugin } from 'chart.js'
import '../../plugins/chart-font'
import { chartLook } from '../dashboard/chartLook'
import { add, chartFormat, isParts, isPoints, KINDS, legendOf, neutral, NONE, partsOf, seriesColor, SHAPES, type ChartWords, type Format } from './chart'
import type { Chart } from './types'

const cut = (text: string, length: number) => (text.length > length ? `${text.slice(0, length - 1).trimEnd()}…` : text)
/** Names on an axis, short but still telling each from the others. */
function shorten(names: string[], length: number): string[] {
  const kinds = new Set(names).size
  return [length, length + 8, length + 18].map(n => names.map(name => cut(name, n))).find(short => new Set(short).size === kinds) ?? names.map(name => cut(name, length + 18))
}
/** A tooltip does not break its lines. */
const lines = (text: string) => (text.match(/\S.{0,33}(?=\s|$)|\S{1,34}/g) ?? [text]).map(line => line.trim())

/** What chart.js draws. `surface` is the color behind it. */
export function plotOf(chart: Chart, at: { dark: boolean; surface: string; locale: string; words: ChartWords }): { type: ChartConfiguration['type']; data: ChartConfiguration['data']; options: ChartOptions; plugins: Plugin[] } {
  const { dark, surface, words } = at
  const format = chartFormat(chart, at.locale)
  const look = chartLook(dark)
  const kind = KINDS[chart.type]!
  const labels = chart.labels ?? []
  const values = chart.series.flatMap(series => series.values ?? []).filter(v => v !== null)
  const flat = chart.type === 'bar'
  const percent = chart.stack === 'percent'
  const tooltip = { ...look.tooltip, displayColors: legendOf(chart, dark, words, at.locale).length > 1, boxWidth: 10, boxHeight: 10, boxPadding: 4 }
  const font = { size: 11 }
  // Another page may have registered chart.js's own legend and title: the frame has them.
  const own = { legend: { display: false }, title: { display: false } }
  const base = { responsive: true, maintainAspectRatio: false, animation: false } as const

  if (isParts(chart)) {
    const parts = partsOf(chart, dark, words), whole = parts.reduce((sum, part) => sum + part.value, 0)
    return {
      type: kind,
      data: { labels: parts.map(part => part.label), datasets: [{ data: parts.map(part => part.value), backgroundColor: parts.map(part => part.color), borderColor: surface, borderWidth: 2, hoverOffset: 4 } as ChartDataset] },
      options: {
        ...base, layout: { padding: 4 }, ...(kind === 'doughnut' ? { cutout: '62%' } : {}),
        plugins: { ...own, tooltip: { ...tooltip, displayColors: true, callbacks: { title: () => '', label: item => { const part = parts[item.dataIndex]!; return lines(`${part.label}: ${format.exact(part.value)} (${format.share(part.value, whole)})`) } } } },
        ...(kind === 'polarArea' ? { scales: { r: { beginAtZero: true, grid: { color: look.y.grid.color }, ticks: { display: false, maxTicksLimit: 4 } } } } : {}),
      } as ChartOptions,
      plugins: [],
    }
  }

  if (isPoints(chart)) {
    const largest = Math.max(1e-9, ...chart.series.flatMap(s => (s.points ?? []).map(p => p.size ?? 0)))
    const axis = (title?: string) => ({
      ...look.y, beginAtZero: false, grace: '8%', title: { display: !!title, text: title, color: look.text, font },
      ticks: { ...look.y.ticks, precision: undefined, maxTicksLimit: 6, callback: (v: number | string, i: number, all: { value: number }[]) => format.tick(Number(v), i, all).replace(/%$/, '') },
    })
    return {
      type: kind,
      data: {
        datasets: chart.series.map((series, i) => ({
          label: series.name ?? '', pointStyle: SHAPES[i], backgroundColor: `${seriesColor(i, dark)}cc`, borderColor: surface, borderWidth: 1.5, radius: SHAPES[i] === 'circle' ? 5 : 6.5, hoverRadius: 8, hoverBorderWidth: 1.5,
          data: (series.points ?? []).map(p => ({ x: p.x, y: p.y, ...(kind === 'bubble' ? { r: 4 + 18 * Math.sqrt((p.size ?? 0) / largest) } : {}) })),
          ...(kind === 'bubble' ? { radius: undefined, hoverRadius: 2 } : {}),
        })) as ChartDataset[],
      },
      options: {
        ...base, interaction: { mode: 'nearest', intersect: false },
        plugins: { ...own, tooltip: { ...tooltip, usePointStyle: true, callbacks: {
          title: items => items.flatMap(item => lines(chart.series[item.datasetIndex]?.points?.[item.dataIndex]?.label ?? '')).filter(Boolean),
          label: item => {
            const series = chart.series[item.datasetIndex]!, point = series.points![item.dataIndex]!
            return [...(chart.series.length > 1 ? [series.name ?? ''] : []), `${chart.x_title || 'X'}: ${format.plain(point.x)}`, `${chart.y_title || 'Y'}: ${format.plain(point.y)}`,
              ...(kind === 'bubble' ? [`${words.size}: ${format.plain(point.size ?? 0)}`] : [])]
          },
        } } },
        scales: { x: axis(chart.x_title), y: axis(chart.y_title) },
      } as ChartOptions,
      plugins: [],
    }
  }

  if (kind === 'radar') {
    return {
      type: kind,
      data: { labels, datasets: chart.series.map((series, i) => ({ label: series.name ?? '', data: series.values, borderColor: seriesColor(i, dark), backgroundColor: `${seriesColor(i, dark)}1f`, pointBackgroundColor: seriesColor(i, dark), pointBorderWidth: 0, borderWidth: 2, pointRadius: 3, fill: true })) as ChartDataset[] },
      options: {
        ...base, interaction: { mode: 'index', intersect: false },
        plugins: { ...own, tooltip: { ...tooltip, callbacks: { label: item => (item.raw === null ? '' : lines(said(chart.series[item.datasetIndex]?.name, format.exact(Number(item.raw))))) } } },
        scales: { r: { beginAtZero: true, grid: { color: look.y.grid.color }, angleLines: { color: look.y.grid.color }, pointLabels: { color: look.text, font, callback: (label: string) => cut(label, 18) },
          ticks: { color: look.text, font, backdropColor: 'transparent', maxTicksLimit: 4, callback: (v, i, all) => format.tick(Number(v), i, all) } } },
      } as ChartOptions,
      plugins: [],
    }
  }

  // What is left stands on an axis of labels.
  const wholes = labels.map((_, i) => chart.series.reduce((sum, series) => sum + (series.values?.[i] ?? 0), 0))
  const line = (data: (number | null)[], color: string) => ({
    type: 'line' as const, data, borderColor: color, backgroundColor: color, pointBackgroundColor: color, pointBorderWidth: 0, borderWidth: 2, cubicInterpolationMode: 'monotone' as const, pointHoverRadius: 5,
    // A value between two gaps has no line to be seen by.
    pointRadius: data.map((_, i) => (data.length <= 12 || (data[i - 1] ?? null) === null && (data[i + 1] ?? null) === null ? 3 : 0)),
  })
  const bar = (data: unknown[], color: string | string[]) => ({
    type: 'bar' as const, data, backgroundColor: color, maxBarThickness: 24, categoryPercentage: 0.82, barPercentage: 0.92,
    ...(chart.stack ? { borderColor: surface, borderWidth: 1, borderSkipped: false as const } : { borderRadius: 4 }),
  })
  let datasets: ChartDataset[]
  let ticks = labels
  const steps: { from: number; to: number; change: number | null }[] = []
  if (chart.type === 'waterfall') {
    let sum = 0
    for (const v of chart.series[0]?.values ?? []) { steps.push({ from: sum, to: add(sum, v ?? 0), change: v }); sum = add(sum, v ?? 0) }
    steps.push({ from: 0, to: sum, change: sum })
    ticks = [...labels, words.total]
    datasets = [{ ...bar(steps.map(step => [step.from, step.to]), steps.map((step, i) => (i === labels.length ? neutral(dark) : seriesColor((step.change ?? 0) < 0 ? 1 : 0, dark)))), borderSkipped: false }] as ChartDataset[]
  } else {
    datasets = chart.series.map((series, i) => {
      const color = seriesColor(i, dark)
      const data = percent ? (series.values ?? []).map((v, j) => (v === null ? null : wholes[j] ? v / wholes[j]! * 100 : 0)) : series.values ?? []
      if (chart.type === 'line') return { ...line(data, color), label: series.name }
      if (chart.type === 'area') return { ...line(data, color), label: series.name, backgroundColor: `${color}${chart.stack ? '59' : '26'}`, fill: chart.stack && i ? '-1' : 'origin' }
      if (series.as === 'line') return { ...line(data, color), label: series.name, order: 0 }
      return { ...bar(data, color), label: series.name, order: 1 }
    }) as ChartDataset[]
  }

  const low = Math.min(...values), high = Math.max(...values)
  const names = shorten(ticks, flat ? 22 : 14)
  const places = {
    ...look.x, stacked: !!chart.stack, title: { display: !!chart.x_title, text: chart.x_title, color: look.text, font },
    ticks: { ...look.x.ticks, autoSkip: flat ? false : kind === 'line' || ticks.length > 12, maxTicksLimit: flat ? undefined : 12, maxRotation: 45,
      callback: (_: unknown, i: number) => names[i] ?? '' },
  }
  const amounts = {
    ...look.y, stacked: !!chart.stack, max: percent ? 100 : undefined,
    // Bars start at zero; a line that hardly moves would only be flat then.
    beginAtZero: chart.type !== 'line' || high - low > Math.max(Math.abs(low), Math.abs(high)) / 2,
    title: { display: !!chart.y_title && !percent, text: chart.y_title, color: look.text, font },
    ticks: { ...look.y.ticks, precision: undefined, callback: (v: number | string, i: number, all: { value: number }[]) => (percent ? `${v}%` : format.tick(Number(v), i, all)) },
  }
  const tips = (chart.type === 'column' || flat) && chart.series.length === 1 && labels.length <= 12 && !percent
  return {
    type: kind,
    data: { labels: ticks, datasets },
    options: {
      ...base, indexAxis: flat ? 'y' : 'x', interaction: { mode: 'index', axis: flat ? 'y' : 'x', intersect: false },
      layout: { padding: { top: tips && !flat ? 18 : 6, right: tips && flat ? Math.min(96, 12 + 7 * Math.max(...values.map(v => format.short(v).length))) : 6 } },
      plugins: { ...own, tooltip: { ...tooltip, callbacks: {
        title: ([item]) => lines(item ? ticks[item.dataIndex] ?? '' : ''),
        label: item => {
          const change = steps[item.dataIndex]?.change ?? null
          if (chart.type === 'waterfall') return change === null ? NONE : format.exact(change)
          const series = chart.series[item.datasetIndex], v = series?.values?.[item.dataIndex]
          if (v === null || v === undefined) return ''
          return lines(said(series!.name, format.exact(v)) + (percent ? ` (${format.share(v, wholes[item.dataIndex]!)})` : ''))
        },
      } } },
      scales: flat ? { x: amounts, y: places } : { x: places, y: amounts },
    } as ChartOptions,
    plugins: tips ? [endLabels(chart, format, look.text, flat)] : [],
  }
}

const said = (name: string | undefined, value: string) => (name ? `${name}: ${value}` : value)

/** The value at the end of each bar of a single series. */
function endLabels(chart: Chart, format: Format, color: string, flat: boolean): Plugin {
  return {
    id: 'cqaEndLabels',
    afterDatasetsDraw(plot) {
      const { ctx } = plot
      const values = chart.series[0]?.values ?? []
      ctx.save()
      ctx.fillStyle = color
      ctx.font = `600 11px ${getComputedStyle(ctx.canvas).fontFamily}`
      ctx.textBaseline = 'middle'
      ctx.textAlign = flat ? 'left' : 'center'
      const bars = plot.getDatasetMeta(0).data
      // Columns closer than their numbers are read on the axis and by pointing.
      const widest = Math.max(...values.map(v => (v === null ? 0 : ctx.measureText(format.short(v)).width)))
      if (flat || widest + 4 <= plot.chartArea.width / bars.length) bars.forEach((bar, i) => {
        const v = values[i]
        if (v === null || v === undefined) return
        // At the outer end; a negative bar grows the other way.
        if (flat) ctx.fillText(format.short(v), v < 0 ? (bar as unknown as { base: number }).base + 6 : bar.x + 6, bar.y)
        else ctx.fillText(format.short(v), bar.x, bar.y + (v < 0 ? 10 : -9))
      })
      ctx.restore()
    },
  }
}
