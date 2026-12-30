<!-- The spend over time: one column a day, week or month, stacked from the
     largest parts and the rest. A column can be picked, by mouse or keyboard. -->
<template>
  <div class="cost-trend" role="group" tabindex="0" :aria-label="`${label}. ${$t('aic_chart_keys')}`" @keydown="onKey">
    <Bar :data="data" :options="options" aria-hidden="true" />
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useTheme } from 'vuetify'
import { Bar } from 'vue-chartjs'
import { BarElement, CategoryScale, Chart as ChartJS, LinearScale, Tooltip, type ChartData, type ChartOptions } from 'chart.js'
import '../../plugins/chart-font'
import { formatCashflowPeriod, formatDashboardDate, type DaySpan } from '../dashboard/chartDate'
import { chartLook } from '../dashboard/chartLook'
import { vnd, type CostPoint } from './slice'

ChartJS.register(BarElement, CategoryScale, LinearScale, Tooltip)

const props = defineProps<{
  label: string
  span: DaySpan
  points: CostPoint[]
  /** From the bottom of the stack up. `value` reads the part's spend out of a point. */
  layers: { key: string; label: string; color: string; value: (point: CostPoint) => number }[]
  rate: number
  /** The picked column, -1 for none. */
  picked: number
  /** The layer to bring forward, while its row in the list is pointed at. */
  lit?: string
}>()
const emit = defineEmits<{ pick: [index: number] }>()

const { t, locale } = useI18n()
const theme = useTheme()
const totals = computed(() => props.points.map(point => props.layers.reduce((sum, layer) => sum + layer.value(point), 0)))

const data = computed<ChartData<'bar'>>(() => {
  const tallest = Math.max(...totals.value)
  const surface = String(theme.global.current.value.colors.surface)
  return {
    labels: props.points.map(({ date }) => props.span === 'month' ? date.slice(5, 7) + '/' + date.slice(0, 4) : formatDashboardDate(date)),
    datasets: props.layers.map(layer => ({
      label: layer.label,
      data: props.points.map(point => layer.value(point) * props.rate),
      backgroundColor: props.points.map((_, index) =>
        (props.picked >= 0 && index !== props.picked) || (props.lit !== undefined && props.lit !== layer.key) ? `${layer.color}38` : layer.color),
      borderColor: surface,
      // A gap between two parts, except where it would swallow the part.
      borderWidth: props.points.map(point => ({ top: layer.value(point) > tallest / 30 ? 1.5 : 0 })),
    })),
  }
})

const options = computed<ChartOptions<'bar'>>(() => {
  const look = chartLook(theme.global.current.value.dark)
  const compact = new Intl.NumberFormat(locale.value, { notation: 'compact', compactDisplay: 'long', maximumFractionDigits: 1 })
  const money = (value: unknown) => vnd(Number(value), 1)
  return {
    animation: false,
    maintainAspectRatio: false,
    interaction: { mode: 'index', intersect: false },
    datasets: { bar: { maxBarThickness: 24, categoryPercentage: 0.86, barPercentage: 0.92, borderRadius: 3 } },
    onClick: (_, [column]) => { if (column) emit('pick', column.index === props.picked ? -1 : column.index) },
    onHover: ({ native }, columns) => { (native?.target as HTMLElement).style.cursor = columns.length ? 'pointer' : '' },
    plugins: {
      legend: { display: false },
      tooltip: {
        ...look.tooltip,
        boxWidth: 8,
        boxHeight: 8,
        boxPadding: 4,
        filter: item => !!item.parsed.y,
        itemSort: (a, b) => (b.parsed.y ?? 0) - (a.parsed.y ?? 0),
        callbacks: {
          title: ([item]) => item ? formatCashflowPeriod(props.points[item.dataIndex]!, true) : '',
          label: item => `${item.dataset.label}: ${money(item.parsed.y)}`,
          labelColor: item => { const { color } = props.layers[item.datasetIndex]!; return { borderColor: color, backgroundColor: color } },
          footer: ([item]) => item && props.layers.length > 1 ? `${t('aic_total')}: ${vnd(totals.value[item.dataIndex]!, props.rate)}` : '',
        },
      },
    },
    scales: {
      x: { ...look.x, stacked: true },
      y: { ...look.y, stacked: true, ticks: { ...look.y.ticks, callback: value => compact.format(Number(value)) } },
    },
  }
})

function onKey(event: KeyboardEvent) {
  const last = props.points.length - 1
  const to = {
    ArrowLeft: props.picked < 0 ? last : Math.max(0, props.picked - 1),
    ArrowRight: props.picked < 0 ? 0 : Math.min(last, props.picked + 1),
    Escape: -1,
  }[event.key]
  if (to === undefined || to === props.picked) return
  event.preventDefault()
  emit('pick', to)
}
</script>

<style scoped>
.cost-trend { position: relative; min-width: 0; height: 200px; border-radius: 8px; }
.cost-trend:focus-visible { outline: 2px solid var(--chart-accent); outline-offset: 2px; }
.cost-trend :deep(canvas) { position: absolute; inset: 0; }
</style>
