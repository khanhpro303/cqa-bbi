<!-- The steps of a funnel, each as wide as its number. -->
<template>
  <ol class="funnel">
    <li v-for="step in steps" :key="step.i">
      <span class="funnel__name">{{ step.label }}</span>
      <span class="funnel__track"><span v-if="step.width" class="funnel__bar" :style="{ width: `${step.width}%`, background: color }" /></span>
      <span class="funnel__value"><strong>{{ step.value }}</strong><small v-if="step.i && step.share !== NONE"> · {{ step.share }}</small></span>
    </li>
  </ol>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { chartFormat, NONE, seriesColor } from './chart'
import type { Chart } from './types'

const props = defineProps<{ chart: Chart; dark: boolean; locale: string }>()
const color = computed(() => seriesColor(0, props.dark))
const steps = computed(() => {
  const values = (props.chart.labels ?? []).map((_, i) => props.chart.series[0]?.values?.[i] ?? null)
  const format = chartFormat(props.chart, props.locale), widest = Math.max(...values.map(value => value ?? 0))
  return values.map((value, i) => ({ i, label: props.chart.labels![i], value: value === null ? NONE : format.exact(value), share: format.share(value, values[0]), width: (value ?? 0) / widest * 100 }))
})
</script>

<style scoped>
.funnel { display: grid; gap: 10px; margin: 0; padding: 0; list-style: none; font-size: 0.8125rem; }
.funnel li { display: grid; grid-template-columns: 1fr auto; gap: 3px 10px; }
.funnel__name { min-width: 0; overflow-wrap: anywhere; }
.funnel__value { font-variant-numeric: tabular-nums; text-align: end; white-space: nowrap; }
.funnel__value strong { font-weight: 650; }
.funnel__value small { color: var(--cqa-muted); font-size: 0.75rem; }
.funnel__track { grid-column: 1 / -1; grid-row: 2; display: flex; justify-content: center; border-radius: 4px; background: var(--cqa-tint); }
.funnel__bar { height: 18px; min-width: 2px; border-radius: 4px; }
</style>
