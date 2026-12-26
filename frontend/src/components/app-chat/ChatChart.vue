<!-- A chart under an answer: its name, the drawing or its numbers, and a picture of it to keep. -->
<template>
  <figure ref="frame" class="chat-chart" data-testid="chat-chart">
    <figcaption>
      <div>
        <strong>{{ chart.title }}</strong>
        <small v-if="chart.note || unit">{{ [chart.note, unit].filter(Boolean).join(' · ') }}</small>
      </div>
      <span class="chat-chart__tools" data-no-picture>
        <button v-if="drawable" type="button" :aria-label="t(table ? 'apc_chart_plot' : 'apc_chart_table')" :title="t(table ? 'apc_chart_plot' : 'apc_chart_table')" data-testid="chart-table" @click="table = !table">
          <v-icon size="18">{{ table ? 'mdi-chart-box-outline' : 'mdi-table' }}</v-icon>
        </button>
        <button v-if="drawable && !table" type="button" :disabled="saving" :aria-label="t('apc_chart_save')" :title="t('apc_chart_save')" data-testid="chart-save" @click="save"><v-icon size="18">mdi-download-outline</v-icon></button>
      </span>
    </figcaption>
    <div v-if="table || !drawable" class="chat-chart__table" tabindex="0">
      <table>
        <thead><tr><th v-for="(cell, i) in rows[0]" :key="i" scope="col">{{ cell }}</th></tr></thead>
        <tbody>
          <tr v-for="(row, i) in rows.slice(1)" :key="i"><component :is="j ? 'td' : 'th'" v-for="(cell, j) in row" :key="j" :scope="j ? undefined : 'row'">{{ cell }}</component></tr>
        </tbody>
      </table>
    </div>
    <template v-else>
      <ChartFunnel v-if="chart.type === 'funnel'" :chart="chart" :dark="dark" :locale="locale" />
      <ChartHeatmap v-else-if="chart.type === 'heatmap'" :chart="chart" :dark="dark" :locale="locale" />
      <div v-else class="chat-chart__plot" :class="{ 'is-parts': isParts(chart) }">
        <div class="chat-chart__canvas" :style="{ height: `${plotHeight(chart)}px` }">
          <ChartPlot :chart="chart" :dark="dark" :surface="surface" :locale="locale" :words="words" :label="chart.title" />
        </div>
        <ul v-if="legend.length" class="chat-chart__legend">
          <li v-for="(item, i) in legend" :key="i">
            <i :class="`is-${item.shape}`" :style="{ background: item.color }" aria-hidden="true" /><span>{{ item.label }}</span><b v-if="item.value">{{ item.value }}</b>
          </li>
        </ul>
      </div>
    </template>
    <p v-if="failed" class="chat-chart__failed" role="alert" data-no-picture>{{ t('apc_chart_failed') }}</p>
  </figure>
</template>

<script setup lang="ts">
import { computed, defineAsyncComponent, ref, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { useTheme } from 'vuetify'
import ChartFunnel from './ChartFunnel.vue'
import ChartHeatmap from './ChartHeatmap.vue'
import { isParts, isPlot, isPoints, legendOf, plotHeight, tableOf, type ChartWords } from './chart'
import type { Chart } from './types'

const ChartPlot = defineAsyncComponent(() => import('./ChartPlot.vue'))

const props = defineProps<{ chart: Chart }>()
const { t, locale } = useI18n()
const theme = useTheme()
const dark = computed(() => theme.current.value.dark)
const surface = computed(() => String(theme.current.value.colors?.surface ?? '#ffffff'))
const frame = useTemplateRef('frame')

const words = computed<ChartWords>(() => ({
  others: n => t('apc_chart_others', { n }), up: t('apc_chart_up'), down: t('apc_chart_down'), total: t('apc_chart_total'), item: t('apc_chart_item'),
  value: t('apc_chart_value'), share: t('apc_chart_share'), ofFirst: t('apc_chart_of_first'), size: t('apc_chart_size'),
}))
/** A type this page does not know (it is older than the server) is still a table of numbers. */
const drawable = computed(() => isPlot(props.chart.type) || props.chart.type === 'funnel' || props.chart.type === 'heatmap')
const table = ref(false)
const rows = computed(() => tableOf(props.chart, words.value, locale.value))
const legend = computed(() => legendOf(props.chart, dark.value, words.value, locale.value))
/** The axes leave the unit out: it is said once here. */
const unit = computed(() => (props.chart.unit && (props.chart.unit !== '%' || isPoints(props.chart)) ? `${t('apc_chart_unit')}: ${props.chart.unit}` : ''))

const saving = ref(false)
const failed = ref(false)
async function save() {
  if (!frame.value) return
  saving.value = true
  failed.value = false
  // A heatmap wider than the panel scrolls: its picture is taken of a copy that is wide enough.
  const wide = frame.value.querySelector('[data-scrolls]')
  const hidden = wide ? wide.scrollWidth - wide.clientWidth : 0
  let copy: HTMLElement | undefined
  try {
    const { toBlob } = await import('html-to-image')
    if (hidden > 0) {
      copy = frame.value.cloneNode(true) as HTMLElement
      copy.inert = true
      Object.assign(copy.style, { position: 'fixed', top: '0', left: '-20000px', width: `${frame.value.offsetWidth + hidden}px` })
      frame.value.after(copy)
    }
    const blob = await toBlob(copy ?? frame.value, { pixelRatio: 2, backgroundColor: surface.value, style: { margin: '0', position: 'static' }, filter: node => !(node instanceof HTMLElement && node.dataset.noPicture !== undefined) })
    if (!blob) throw new Error('no picture')
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = `${props.chart.title.replace(/[^\p{L}\p{N}_-]+/gu, '-').replace(/^-+|-+$/g, '') || 'cqa'}.png`
    link.click()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  } catch {
    failed.value = true
  } finally {
    copy?.remove()
    saving.value = false
  }
}
</script>

<style scoped>
button { padding: 0; border: 0; background: none; color: inherit; font: inherit; }
.chat-chart { min-width: 0; margin: 4px 0 6px; padding: 12px 14px 14px; border: 1px solid var(--cqa-line); border-radius: 12px; background: rgb(var(--v-theme-surface)); container: chart / inline-size; }
figcaption { display: flex; align-items: flex-start; gap: 8px; margin-bottom: 10px; }
figcaption > div { flex: 1; min-width: 0; overflow-wrap: anywhere; }
figcaption strong { display: block; font-size: 0.9063rem; font-weight: 650; line-height: 1.4; }
figcaption small { display: block; color: var(--cqa-muted); font-size: 0.75rem; }
.chat-chart__tools { display: flex; flex: none; margin: -4px -6px 0 0; color: var(--cqa-muted); }
.chat-chart__tools button { display: grid; place-items: center; width: 30px; height: 30px; border-radius: 8px; cursor: pointer; }
.chat-chart__tools button:hover { background: var(--cqa-tint); color: rgb(var(--v-theme-on-surface)); }
.chat-chart__tools button:focus-visible, .chat-chart__table:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); }
.chat-chart__tools button:disabled { opacity: 0.4; cursor: default; }
@media (pointer: coarse) { .chat-chart__tools button { width: 40px; height: 40px; } }

.chat-chart__canvas { position: relative; min-width: 0; }
.chat-chart__legend { display: flex; flex-wrap: wrap; gap: 4px 14px; margin: 10px 0 0; padding: 0; font-size: 0.8125rem; list-style: none; }
.chat-chart__legend li { display: flex; align-items: center; gap: 7px; min-width: 0; }
.chat-chart__legend span { flex: 0 1 auto; min-width: 40%; overflow-wrap: anywhere; }
.chat-chart__legend b { max-width: 60%; margin-inline-start: auto; font-weight: 500; font-variant-numeric: tabular-nums; text-align: end; }
.chat-chart__legend i { flex: none; width: 10px; height: 10px; border-radius: 3px; }
.chat-chart__legend .is-line { height: 3px; width: 14px; border-radius: 2px; }
.chat-chart__legend .is-circle { border-radius: 50%; }
.chat-chart__legend .is-rect { border-radius: 0; }
.chat-chart__legend .is-rectRot { border-radius: 0; transform: rotate(45deg) scale(0.8); }
.chat-chart__legend .is-triangle { border-radius: 0; clip-path: polygon(50% 0, 100% 100%, 0 100%); }
.chat-chart__plot:not(.is-parts) .chat-chart__legend span { min-width: 0; }
.is-parts .chat-chart__legend { display: grid; gap: 6px; }
@container chart (min-width: 460px) {
  .chat-chart__plot.is-parts { display: grid; grid-template-columns: minmax(180px, 0.8fr) 1fr; align-items: center; gap: 20px; }
  .is-parts .chat-chart__legend { margin: 0; }
}

.chat-chart__table { max-height: 340px; overflow: auto; border: 1px solid var(--cqa-line); border-radius: 10px; }
table { width: 100%; border-collapse: collapse; font-size: 0.8125rem; font-variant-numeric: tabular-nums; }
th, td { padding: 6px 10px; border-bottom: 1px solid var(--cqa-line); font-weight: 400; text-align: end; }
tr > :first-child { text-align: start; }
tr:last-child > * { border-bottom: 0; }
thead th { position: sticky; top: 0; background: color-mix(in srgb, rgb(var(--v-theme-on-surface)) 5%, rgb(var(--v-theme-surface))); font-weight: 600; }
.chat-chart__failed { margin: 8px 0 0; color: var(--chat-error); font-size: 0.8125rem; }
</style>
