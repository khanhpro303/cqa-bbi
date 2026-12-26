<!-- A chart of an answer, drawn by chart.js. It comes in its own chunk. -->
<template>
  <!-- vue-chartjs takes plugins once: the numbers on the bars need a new chart for another theme or language. -->
  <Chart :key="`${chart.type} ${dark} ${locale}`" class="chart-plot" :type="plot.type" :data="plot.data" :options="plot.options" :plugins="plot.plugins" role="img" :aria-label="label" />
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { Chart } from 'vue-chartjs'
import {
  ArcElement, BarController, BarElement, BubbleController, CategoryScale, Chart as ChartJS, DoughnutController, Filler, LinearScale, LineController, LineElement,
  PieController, PointElement, PolarAreaController, RadarController, RadialLinearScale, ScatterController, Tooltip,
} from 'chart.js'
import '../../plugins/chart-font'
import type { ChartWords } from './chart'
import { plotOf } from './plot'
import type { Chart as ChartData } from './types'

ChartJS.register(ArcElement, BarController, BarElement, BubbleController, CategoryScale, DoughnutController, Filler, LinearScale, LineController, LineElement,
  PieController, PointElement, PolarAreaController, RadarController, RadialLinearScale, ScatterController, Tooltip)

const props = defineProps<{ chart: ChartData; dark: boolean; surface: string; locale: string; words: ChartWords; label: string }>()
const plot = computed(() => plotOf(props.chart, props))
</script>

<style scoped>
.chart-plot { position: absolute; inset: 0; }
</style>
