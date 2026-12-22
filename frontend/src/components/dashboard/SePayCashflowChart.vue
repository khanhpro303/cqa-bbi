<template>
  <div class="cashflow-chart">
    <Bar :data="data" :options="options" :aria-label="t('sepay_home_chart')" />
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useTheme } from 'vuetify'
import { Bar } from 'vue-chartjs'
import {
  BarElement, CategoryScale, Chart as ChartJS, LinearScale, Tooltip,
  type ChartData, type ChartOptions,
} from 'chart.js'
import '../../plugins/chart-font'
import { formatDashboardDate, formatCashflowPeriod } from './chartDate'

ChartJS.register(BarElement, CategoryScale, LinearScale, Tooltip)

const props = defineProps<{
  daily: { date: string; end_date?: string; money_in: number; money_out: number }[]
  colors: { in: string; out: string }
}>()
const { t, locale } = useI18n()
const theme = useTheme()
const isDark = computed(() => theme.global.current.value.dark)
const data = computed<ChartData<'bar'>>(() => ({
  labels: props.daily.map(day => formatDashboardDate(day.date)),
  datasets: [
    { label: t('sepay_home_money_in'), data: props.daily.map(day => day.money_in), backgroundColor: props.colors.in },
    { label: t('sepay_home_money_out'), data: props.daily.map(day => day.money_out), backgroundColor: props.colors.out },
  ],
}))

const options = computed<ChartOptions<'bar'>>(() => {
  const axis = isDark.value ? '#c2c6d0' : '#546077'
  const compact = new Intl.NumberFormat(locale.value, { notation: 'compact', maximumFractionDigits: 1 })
  const currency = new Intl.NumberFormat(locale.value, { style: 'currency', currency: 'VND' })

  return {
    animation: false,
    maintainAspectRatio: false,
    interaction: { mode: 'index', intersect: false },
    datasets: { bar: { maxBarThickness: 22, borderRadius: 4 } },
    plugins: {
      legend: { display: false },
      tooltip: {
        callbacks: {
          title: ([item]) => item ? formatCashflowPeriod(props.daily[item.dataIndex], true) : '',
          label: item => `${item.dataset.label}: ${currency.format(item.parsed.y ?? 0)}`,
        },
      },
    },
    scales: {
      x: {
        border: { display: false },
        grid: { display: false },
        ticks: { color: axis, maxRotation: 0, maxTicksLimit: 7 },
      },
      y: {
        beginAtZero: true,
        border: { display: false },
        grid: { color: isDark.value ? '#ffffff20' : '#172d4619', drawTicks: false },
        ticks: { color: axis, padding: 8, maxTicksLimit: 5, precision: 0, callback: value => compact.format(Number(value)) },
      },
    },
  }
})
</script>

<style scoped>
.cashflow-chart {
  position: relative;
  min-width: 0;
}
</style>
