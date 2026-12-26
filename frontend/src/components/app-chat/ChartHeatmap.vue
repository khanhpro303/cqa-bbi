<!-- A grid of numbers, darker where there is more. It is a table, so every value is read out. -->
<template>
  <div class="heat" tabindex="0" data-scrolls>
    <table :class="{ 'is-dense': dense }">
      <thead><tr><td /><th v-for="(label, i) in chart.labels" :key="i" scope="col">{{ label }}</th></tr></thead>
      <tbody>
        <tr v-for="(row, i) in rows" :key="i">
          <th scope="row">{{ row.name }}</th>
          <td v-for="(cell, j) in row.cells" :key="j" :style="cell.style" :title="cell.title"><span>{{ cell.text }}</span></td>
        </tr>
      </tbody>
    </table>
  </div>
  <p class="heat__scale" aria-hidden="true"><span>{{ scale.low }}</span><i :style="{ background: scale.ramp }" /><span>{{ scale.high }}</span></p>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { chartFormat, NONE } from './chart'
import type { Chart } from './types'

const props = defineProps<{ chart: Chart; dark: boolean; locale: string }>()

/** One hue, from almost the surface to its strongest. Below zero has the other pole, with a neutral middle. */
const RAMP = ['#cce3fd', '#b6d5f8', '#9dc8f7', '#84b9f3', '#6aabf1', '#519ced', '#338ced', '#257de0', '#2370cd', '#1b64be', '#1757ac', '#0f4a96', '#0e3d7e']
const MORE = '#1b64be', LESS = '#c93536'

/** More columns than numbers fit in: they are read by pointing, or in the table of the chart. */
const dense = computed(() => (props.chart.labels?.length ?? 0) > 8)
const range = computed(() => {
  const values = props.chart.series.flatMap(series => series.values ?? []).filter(v => v !== null)
  return { low: Math.min(...values), high: Math.max(...values) }
})
const ramp = computed(() => (props.dark ? [...RAMP].reverse() : RAMP))
const middle = computed(() => (props.dark ? '#383838' : '#efefef'))

function paint(value: number): { background: string; color: string } {
  const { low, high } = range.value
  if (low < 0) {
    const strength = Math.abs(value) / Math.max(-low, high)
    return { background: `color-mix(in oklab, ${value < 0 ? LESS : MORE} ${Math.round(strength * 100)}%, ${middle.value})`, color: strength > 0.75 || props.dark ? '#fff' : '#191919' }
  }
  const step = high > low ? Math.round((value - low) / (high - low) * (RAMP.length - 1)) : Math.floor(RAMP.length / 2)
  const background = ramp.value[step]!
  return { background, color: RAMP.indexOf(background) > 6 ? '#fff' : '#191919' }
}
const rows = computed(() => {
  const format = chartFormat(props.chart, props.locale)
  return props.chart.series.map(series => ({
    name: series.name ?? '',
    cells: (props.chart.labels ?? []).map((label, i) => {
      const value = series.values?.[i] ?? null
      return value === null ? { text: NONE, title: '', style: undefined }
        : { text: format.short(value), title: `${[series.name, label].filter(Boolean).join(', ')}: ${format.exact(value)}`, style: paint(value) }
    }),
  }))
})
const scale = computed(() => {
  const { low, high } = range.value, format = chartFormat(props.chart, props.locale)
  const stops = low < 0 ? [paint(low).background, ...(high > 0 ? [`${middle.value} ${-low / (high - low) * 100}%`] : []), paint(high).background] : ramp.value
  return { low: format.exact(low), high: format.exact(high), ramp: `linear-gradient(90deg, ${stops.join(', ')})` }
})
</script>

<style scoped>
.heat { overflow-x: auto; }
.heat:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
table { width: 100%; border-collapse: separate; border-spacing: 2px; font-size: 0.75rem; font-variant-numeric: tabular-nums; }
th { padding: 2px 4px; color: var(--cqa-muted); font-weight: 500; white-space: nowrap; }
tbody th { position: sticky; inset-inline-start: 0; max-width: 120px; overflow: hidden; background: rgb(var(--v-theme-surface)); text-align: start; text-overflow: ellipsis; }
tbody td { height: 28px; min-width: 34px; padding: 2px 4px; border-radius: 4px; text-align: center; }
.is-dense thead th { font-size: 0.6875rem; }
.is-dense tbody td { min-width: 20px; height: 24px; padding: 0; }
.is-dense tbody td span { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
.is-dense tbody td { position: relative; }
.heat__scale { display: flex; align-items: center; gap: 8px; margin: 8px 0 0; color: var(--cqa-muted); font-size: 0.75rem; }
.heat__scale i { flex: 0 1 140px; height: 8px; border-radius: 4px; }
</style>
