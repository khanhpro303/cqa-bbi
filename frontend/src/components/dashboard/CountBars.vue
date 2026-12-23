<template>
  <div class="count-bars">
    <Bar :data="data" :options="options" :aria-label="label" />
  </div>
</template>

<script setup lang="ts">
/** One count over time as bars in the app color; the tooltip names the exact days. */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useTheme } from 'vuetify'
import { Bar } from 'vue-chartjs'
import { Chart as ChartJS, BarElement, CategoryScale, LinearScale, Tooltip, type ChartData, type ChartOptions } from 'chart.js'
import '../../plugins/chart-font'
import { chartLook } from './chartLook'

ChartJS.register(CategoryScale, LinearScale, BarElement, Tooltip)

const props = defineProps<{
  /** What is counted, for the tooltip and screen readers. */
  label: string
  bars: { name: string; title: string; value: number }[]
}>()

const { locale } = useI18n()
const theme = useTheme()
const still = typeof matchMedia !== 'undefined' && matchMedia('(prefers-reduced-motion: reduce)').matches

const data = computed<ChartData<'bar'>>(() => {
  const color = String(theme.global.current.value.colors.primary)
  return {
    labels: props.bars.map(bar => bar.name),
    datasets: [{
      label: props.label,
      data: props.bars.map(bar => bar.value),
      backgroundColor: color,
      hoverBackgroundColor: `${color}bf`,
      borderRadius: { topLeft: 4, topRight: 4 },
      borderSkipped: 'bottom',
      maxBarThickness: 24,
      categoryPercentage: .86,
      barPercentage: .86,
    }],
  }
})

const options = computed<ChartOptions<'bar'>>(() => {
  const look = chartLook(theme.global.current.value.dark)
  const number = new Intl.NumberFormat(locale.value)
  return {
    responsive: true,
    maintainAspectRatio: false,
    animation: still ? false : { duration: 450, easing: 'easeOutCubic' },
    // The whole column answers, not only the bar: a day with one message is a sliver.
    interaction: { mode: 'index', axis: 'x', intersect: false },
    plugins: {
      legend: { display: false },
      tooltip: {
        ...look.tooltip,
        displayColors: false,
        callbacks: {
          title: ([item]) => item ? props.bars[item.dataIndex]?.title ?? '' : '',
          label: item => `${props.label}: ${number.format(item.parsed.y ?? 0)}`,
        },
      },
    },
    scales: {
      x: { ...look.x, ticks: { ...look.x.ticks, maxTicksLimit: 12 } },
      y: { ...look.y, ticks: { ...look.y.ticks, callback: value => number.format(Number(value)) } },
    },
  }
})
</script>

<style scoped>
.count-bars { position: relative; flex: 1 0 auto; min-width: 0; min-height: 240px; }
.count-bars :deep(canvas) { position: absolute; inset: 0; }
</style>
