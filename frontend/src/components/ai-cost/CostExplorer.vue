<!-- The AI spend over a range: its total, a column a day (or week, month) and the
     largest parts. A part or a column opens in place, however many parts there are:
     the chart never draws more than five and the rest. The parent keeps the slice. -->
<template>
  <div ref="root" class="cost-explorer" :class="{ 'is-full': full }" :aria-busy="busy" v-on="carousel ? holds : {}">
    <div class="dashboard-chart__heading">
      <span class="dashboard-chart__icon" aria-hidden="true"><v-icon size="20">mdi-chart-bar-stacked</v-icon></span>
      <h2>{{ title }}</h2>
      <slot name="action" />
      <v-btn v-if="carousel && turnable" class="cost-playback" data-carousel-toggle :icon="playing ? 'mdi-pause' : 'mdi-play'" size="32" variant="text"
        :aria-label="$t(playing ? 'aic_pause' : 'aic_play')" :title="$t(playing ? 'aic_pause' : 'aic_play')" @click="playing = !playing" />
    </div>

    <div v-if="failed" class="dashboard-chart__state" role="status">
      <span>{{ $t('dashboard_chart_load_error') }}</span>
      <v-btn size="small" variant="tonal" @click="reload++">{{ $t('retry') }}</v-btn>
    </div>
    <DashboardChartSkeleton v-else-if="!report || !shown" :label="$t('loading')" />
    <template v-else>
      <p class="cost-total" :class="{ 'is-stale': busy }" role="status">
        <strong>{{ money(shown.total.total_cost) }}</strong>
        <span>{{ $t('aic_calls', { count: shown.total.call_count.toLocaleString('vi-VN') }) }}</span>
        <span v-if="change"><v-icon v-if="change.icon" size="16" aria-hidden="true">{{ change.icon }}</v-icon>{{ change.text }}</span>
      </p>

      <div class="cost-cut">
        <div v-if="chips.length" class="cost-chips">
          <button v-for="chip in chips" :key="chip.id" type="button" class="cost-chip" :title="chip.label" :aria-label="$t('aic_close', { name: chip.label })" @click="chip.close">
            <v-icon v-if="chip.id === 'days'" size="16" aria-hidden="true">mdi-calendar-range</v-icon>
            <CostPartIcon v-else :by="chip.id" :part-key="chip.key" :label="chip.label" :hint="chip.hint" :avatar="chip.avatar" :size="18" />
            <span>{{ chip.label }}</span>
            <v-icon size="14" aria-hidden="true">mdi-close</v-icon>
          </button>
          <button v-if="chips.length > 1" type="button" class="cost-clear" @click="closeAll">{{ $t('aic_close_all') }}</button>
        </div>
        <p v-else-if="listed">{{ $t(plotted ? 'aic_hint' : 'aic_hint_list') }}</p>
        <template v-if="splits.length > 1">
          <ViewModeToggle v-if="width >= 900" class="cost-splits" :model-value="report.group_by" :label="$t('aic_split')"
            :options="splits.map(split => ({ value: split, label: $t(`aic_${split}`) }))" @update:model-value="cutBy" />
          <v-menu v-else v-model="choosing" location="bottom end">
            <template #activator="{ props: menu }">
              <v-btn v-bind="menu" class="cost-splits text-none" size="small" variant="outlined" append-icon="mdi-chevron-down">{{ $t('aic_split_by', { name: $t(`aic_${report.group_by}`).toLocaleLowerCase('vi') }) }}</v-btn>
            </template>
            <v-list density="compact" :aria-label="$t('aic_split')">
              <v-list-item v-for="split in splits" :key="split" :active="split === report.group_by" :title="$t(`aic_${split}`)" @click="cutBy(split)">
                <template #append><small class="cost-count">{{ report.splits[split] }}</small></template>
              </v-list-item>
            </v-list>
          </v-menu>
        </template>
      </div>

      <div ref="view" class="cost-view" :class="{ 'is-stale': busy }">
        <CostTrendChart v-if="plotted" class="cost-view__chart" :label="title" :span="span" :points="report.points" :layers="layers"
          :rate="report.exchange_rate" :picked="column" :lit="lit" @pick="pickColumn" />
        <p v-if="!shown.total.call_count" class="cost-none">{{ $t('aic_empty') }}</p>
        <div v-else-if="listed" class="cost-parts" :style="turnable && tallest ? { minHeight: `${tallest}px` } : undefined">
          <v-text-field v-if="all && (search || shown.rows.length > 12)" v-model="search" class="cost-find" :placeholder="$t('aic_find', { count: shown.rows.length })"
            :aria-label="$t('aic_find', { count: shown.rows.length })" prepend-inner-icon="mdi-magnify" density="compact" hide-details clearable />
          <ul ref="list" tabindex="-1" :aria-label="$t(`aic_${shown.group_by}`)" @mouseleave="lit = undefined">
            <li v-for="row in rows" :key="row.key">
              <component :is="canOpen ? 'button' : 'div'" class="cost-part" :type="canOpen ? 'button' : undefined" :title="row.label"
                :aria-label="canOpen ? `${$t('aic_open', { name: row.label })}, ${money(row.total_cost)}, ${share(row)}` : undefined"
                @click="canOpen && open(row)" @mouseenter="light(row.key)" @focus="light(row.key)" @blur="lit = undefined">
                <i :style="{ background: colorOf(row.key) }" />
                <CostPartIcon :by="shown.group_by" :part-key="row.key" :label="row.label" :hint="row.hint" :avatar="row.avatar" />
                <span class="cost-part__name">{{ row.label }}</span>
                <span class="cost-part__bar" aria-hidden="true"><i :style="{ width: barOf(row), background: colorOf(row.key) }" /></span>
                <strong>{{ money(row.total_cost) }}</strong>
                <span class="cost-part__share">{{ share(row) }}</span>
              </component>
            </li>
            <li v-if="shown.others.count && !needle">
              <component :is="rest.is" v-bind="rest.props" class="cost-part" @mouseenter="light(OTHERS)" @focus="light(OTHERS)" @blur="lit = undefined">
                <i :style="{ background: colorOf(OTHERS) }" />
                <span class="cost-part__more" aria-hidden="true"><v-icon size="16">mdi-dots-horizontal</v-icon></span>
                <span class="cost-part__name">{{ $t('aic_others', { count: shown.others.count }) }}</span>
                <span class="cost-part__bar" aria-hidden="true"><i :style="{ width: barOf(shown.others), background: colorOf(OTHERS) }" /></span>
                <strong>{{ money(shown.others.total_cost) }}</strong>
                <span class="cost-part__share">{{ share(shown.others) }}</span>
              </component>
            </li>
          </ul>
          <p v-if="needle && !rows.length" class="cost-none">{{ $t('aic_find_none') }}</p>
          <button v-if="all && shown.rows.length > TOP" type="button" class="cost-clear" @click="all = false">{{ $t('aic_show_top') }}</button>
        </div>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, type RouteLocationRaw } from 'vue-router'
import { useTheme } from 'vuetify'
import api from '../../api'
import { useElementWidth } from '../../composables/useElementWidth'
import type { Days } from '../../utils/datePresets'
import { neutral, seriesColor } from '../app-chat/chart'
import { formatCashflowPeriod } from '../dashboard/chartDate'
import DashboardChartSkeleton from '../dashboard/DashboardChartSkeleton.vue'
import ViewModeToggle from '../ViewModeToggle.vue'
import CostPartIcon from './CostPartIcon.vue'
import CostTrendChart from './CostTrendChart.vue'
import { useCarousel } from './useCarousel'
import { SPLITS, closed, daysWithin, keepSlots, opened, sliceFilters, vnd, type CostPart, type CostReport, type CostSlice, type CostSum, type Split } from './slice'

const props = defineProps<{
  tenantId: string
  range: Partial<Days>
  /** What the page filters by besides the slice: provider, source, segment. */
  filters?: Record<string, string>
  /** The cost page: chart and list side by side, and the list can show every part. */
  full?: boolean
  /** Where the small parts are listed, on a card that has no room for them. */
  restTo?: RouteLocationRaw
  /** The card turns to the next way to cut the spend by itself. */
  carousel?: boolean
}>()
const slice = defineModel<CostSlice>('slice', { required: true })
const all = defineModel<boolean>('all', { default: false })

/** The parts that have a color; the server sums the others up. */
const TOP = 5
const OTHERS = '\n'

const { t } = useI18n()
const theme = useTheme()
const root = ref<HTMLElement>()
const width = useElementWidth(root)

// ---- Data. The numbers on screen stay until all of the new ones are there.
const report = shallowRef<CostReport>()
const dayReport = shallowRef<CostReport>()
const shown = computed(() => dayReport.value ?? report.value)
const busy = ref(false)
const failed = ref(false)
const reload = ref(0)
const days = computed(() => daysWithin(slice.value, props.range))
const params = computed(() => ({
  ...props.filters, ...props.range, ...sliceFilters(slice.value),
  group_by: slice.value.by || undefined, limit: all.value ? 500 : undefined,
}))
/** The chart asked for; `loaded` is the one on screen. */
const wanted = computed(() => JSON.stringify([props.tenantId, params.value, reload.value]))
let loaded = ''
let slots = new Map<string, number>()
const names = new Map<string, { label: string; hint?: string; avatar?: string }>()

/** What the carousel turns back to is not read again for a while. */
const KEEP_MS = 5 * 60 * 1000
const kept = new Map<string, { at: number; report: Promise<CostReport> }>()
async function fetchReport(query: object, signal?: AbortSignal) {
  return (await api.get<CostReport>(`/tenants/${props.tenantId}/analytics/ai-cost`, { params: query, signal })).data
}
function read(query: Record<string, unknown> & { group_by?: Split }, signal?: AbortSignal): Promise<CostReport> {
  if (!props.carousel) return fetchReport(query, signal)
  const keyOf = (by?: Split) => JSON.stringify([props.tenantId, { ...query, group_by: by }])
  const key = keyOf(query.group_by)
  const known = kept.get(key)
  if (known && Date.now() - known.at < KEEP_MS) return known.report
  // Two may wait for one answer, so neither takes it from the other by leaving.
  const entry = { at: Date.now(), report: fetchReport(query) }
  if (kept.size > 60) kept.clear()
  kept.set(key, entry)
  entry.report.then(
    // The cut the server picked is the one the carousel comes back to by name.
    report => { kept.set(keyOf(report.group_by), entry) },
    () => { if (kept.get(key) === entry) kept.delete(key) },
  )
  return entry.report
}

watch(() => JSON.stringify([wanted.value, days.value]), async (_, __, onCleanup) => {
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  const get = (query: Record<string, unknown> & { group_by?: Split }) => read(query, controller.signal)
  busy.value = true
  failed.value = false
  try {
    // A picked column changes the numbers and the list, not the chart.
    const asked = wanted.value
    const whole = asked === loaded && report.value ? report.value : await get(params.value)
    const part = days.value ? await get({ ...params.value, ...days.value, group_by: whole.group_by, trend: 0 }) : undefined
    if (controller.signal.aborted) return
    if (whole !== report.value) slots = keepSlots(whole.group_by === report.value?.group_by ? slots : new Map(), topOf(whole).map(row => row.key))
    for (const { group_by, rows, filters } of part ? [whole, part] : [whole]) {
      for (const row of rows) names.set(group_by + row.key, row)
      for (const filter of filters) names.set(filter.by + filter.key, filter)
    }
    loaded = asked
    report.value = whole
    dayReport.value = part
  } catch {
    if (!controller.signal.aborted) failed.value = true
  } finally {
    if (!controller.signal.aborted) busy.value = false
  }
}, { immediate: true })

const topOf = (from: CostReport) => from.rows.slice(0, from.points[0]?.values.length ?? TOP)
const money = (usd: number) => vnd(usd, shown.value!.exchange_rate)

// ---- Chart
const span = computed(() => {
  const longest = Math.max(1, ...(report.value?.points ?? []).map(point => (Date.parse(point.end_date) - Date.parse(point.date)) / 864e5 + 1))
  return longest > 7 ? 'month' : longest > 1 ? 'week' : 'day'
})
const title = computed(() => t(`aic_title_${span.value}`))
/** One column is what the total already says. */
const plotted = computed(() => !!report.value && report.value.points.length > 1 && report.value.total.call_count > 0)
const column = computed(() => days.value ? report.value!.points.findIndex(point => point.date === days.value!.from && point.end_date === days.value!.to) : -1)
const lit = ref<string>()

const dark = computed(() => theme.global.current.value.dark)
function colorOf(key: string) {
  const slot = slots.get(key)
  if (slot === undefined) return neutral(dark.value)
  // One part is told apart from nothing: it wears the color of AI cost.
  return slots.size === 1 && !hasRest.value ? (dark.value ? '#be7845' : '#c46c31') : seriesColor(slot, dark.value)
}
const hasRest = computed(() => !!report.value?.points.some(point => point.others > 0))
const layers = computed(() => {
  if (!report.value) return []
  const top = topOf(report.value).map((row, index) => ({ key: row.key, label: row.label, color: colorOf(row.key), value: (point: { values: number[] }) => point.values[index] ?? 0 }))
    .sort((a, b) => slots.get(a.key)! - slots.get(b.key)!)
  return hasRest.value ? [...top, { key: OTHERS, label: t('aic_rest'), color: colorOf(OTHERS), value: (point: { others: number }) => point.others }] : top
})
function light(key: string) {
  lit.value = slots.has(key) ? key : hasRest.value ? OTHERS : undefined
}

// ---- List
const list = ref<HTMLElement>()
const search = ref<string | null>('')
const needle = computed(() => (all.value ? search.value ?? '' : '').trim().toLocaleLowerCase('vi'))
const rows = computed(() => shown.value!.rows.filter(row => !needle.value || row.label.toLocaleLowerCase('vi').includes(needle.value)))
/** Of the numbers on screen, which are those of the slice only once they have loaded. */
const isOpen = (split: Split) => !!report.value?.filters.some(filter => filter.by === split)
/** Down to one part that is already named above: a list of it says nothing. */
const listed = computed(() => !!shown.value && !isOpen(shown.value.group_by))
const canOpen = computed(() => (report.value?.splits[report.value.group_by] ?? 0) > 1)
const largest = computed(() => Math.max(...shown.value!.rows.map(row => row.total_cost), shown.value!.others.total_cost))
const barOf = (part: CostSum) => `${largest.value ? part.total_cost / largest.value * 100 : 0}%`
function share(part: CostSum) {
  const percent = shown.value!.total.total_cost ? part.total_cost / shown.value!.total.total_cost * 100 : 0
  return percent > 0 && percent < 1 ? '<1%' : `${Math.round(percent)}%`
}
const rest = computed(() => props.full
  ? all.value ? { is: 'div', props: {} } : { is: 'button', props: { type: 'button', title: t('aic_show_all', { count: shown.value!.rows.length + shown.value!.others.count }), onClick: showAll } }
  : { is: RouterLink, props: { to: props.restTo } })

/** The button goes away with the press, so the focus stays on the list it opens. */
function showAll() {
  all.value = true
  list.value?.focus({ preventScroll: true })
}

const change = computed(() => {
  const { total_cost: now, previous_cost: before } = shown.value!.total
  if (!now && !before) return null
  if (!before) return { text: t('aic_new') }
  const percent = Math.round((now - before) / before * 100)
  if (!percent) return { text: t('aic_same') }
  return { icon: percent > 0 ? 'mdi-arrow-up' : 'mdi-arrow-down', text: t(percent > 0 ? 'aic_up' : 'aic_down', { percent: `${Math.abs(percent).toLocaleString('vi-VN')}%` }) }
})

// ---- Moving around
const splits = computed(() => SPLITS.filter(split => split === report.value?.group_by || ((report.value?.splits[split] ?? 0) > 1 && !isOpen(split))))
const chips = computed(() => {
  void report.value // brings the names
  const path = slice.value.path.map(({ by, key }) => {
    const { label = '…', hint, avatar } = names.get(by + key) ?? {}
    return { id: by, key, label, hint, avatar, close: () => { slice.value = closed(slice.value, by) } }
  })
  return days.value
    ? [...path, { id: 'days' as const, key: '', label: formatCashflowPeriod({ date: days.value.from, end_date: days.value.to }, true), hint: '', avatar: '', close: () => pickColumn(-1) }]
    : path
})

function open(row: CostPart) {
  // Old rows on screen do not belong to the slice any more.
  if (busy.value) return
  lit.value = undefined
  search.value = ''
  slice.value = opened(slice.value, shown.value!.group_by, row.key)
}
function closeAll() {
  slice.value = { by: slice.value.path[0]?.by ?? slice.value.by, path: [], days: null }
}
function cutBy(split: Split) {
  search.value = ''
  slice.value = { ...slice.value, by: split }
}
function pickColumn(index: number) {
  // Nor does a column of the old range.
  if (index >= 0 && loaded !== wanted.value) return
  const point = report.value?.points[index]
  slice.value = { ...slice.value, days: point ? { from: point.date, to: point.end_date } : null }
}

// ---- Turning by itself
const view = ref<HTMLElement>()
const choosing = ref(false)
/** Only the whole spend turns: what a person opened stays. */
const turnable = computed(() => !!props.carousel && !slice.value.path.length && !slice.value.days && splits.value.length > 1)
const nextSplit = () => splits.value[(splits.value.indexOf(report.value!.group_by) + 1) % splits.value.length]!
/** After a failed reading the card stays as it is, and is left alone for a while. */
const REST_MS = 30_000
let restUntil = 0
async function readNext(): Promise<Split | undefined> {
  if (Date.now() < restUntil) return
  const by = nextSplit()
  try {
    await read({ ...params.value, group_by: by })
    return by
  } catch { restUntil = Date.now() + REST_MS }
}
const { playing, turning, holds } = useCarousel({
  ready: () => turnable.value && !busy.value && !failed.value && !choosing.value,
  slide: () => report.value?.group_by ?? '',
  next: async () => {
    const asked = report.value, by = await readNext()
    // Someone may have come to the card while it was read.
    if (by && turning.value && report.value === asked) cutBy(by)
  },
})
/** Room for the longest list: a shorter one must not pull up the page below the card. */
const tallest = ref(0)
const linesOf = (count: number) => Math.min(count, TOP + 1)
watch([width, () => props.range, () => props.filters], () => { tallest.value = 0 })
watch(report, async (now, before) => {
  if (!props.carousel || !now) return
  await nextTick()
  const lines = list.value?.children.length
  if (lines && turnable.value) {
    const line = list.value!.offsetHeight / lines
    tallest.value = Math.max(tallest.value, Math.ceil(line * Math.max(lines, ...splits.value.map(by => linesOf(report.value?.splits[by] ?? 0)))))
  }
  if (before && before.group_by !== now.group_by && turnable.value && playing.value) view.value?.animate?.([{ opacity: 0, transform: 'translateX(16px)' }, { opacity: 1, transform: 'none' }], { duration: 200, easing: 'ease-out' })
})
// The next one is there when its turn comes.
watch([report, playing, turnable], () => {
  if (playing.value && turnable.value && report.value && !busy.value) void readNext()
})
</script>

<style scoped>
.cost-explorer { display: flex; flex: 1; flex-direction: column; min-width: 0; container: cost / inline-size; letter-spacing: normal; }
.cost-explorer p { margin: 0; }
.dashboard-chart__heading :slotted(*) { margin-inline-start: auto; }

.cost-total { display: flex; align-items: baseline; flex-wrap: wrap; gap: 2px 14px; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.5; }
.cost-total strong { color: rgb(var(--v-theme-on-surface)); font-size: 1.375rem; font-weight: 700; line-height: 1.3; letter-spacing: -0.01em; font-variant-numeric: tabular-nums; }
.cost-total .v-icon { margin-inline-end: 2px; vertical-align: -0.15em; }

.cost-cut { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 12px; min-height: 36px; margin: 10px 0 12px; }
.cost-cut > p { flex: 1 1 0; min-width: 9rem; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.4; }
.cost-playback.v-btn { flex: none; margin-inline: -8px -6px; color: var(--cqa-muted); }
.cost-splits { margin-inline-start: auto; }
.cost-splits.v-btn { height: 32px; border-color: rgba(var(--v-theme-on-surface), 0.16); border-radius: 9px; letter-spacing: normal; }
.cost-count { margin-inline-start: 20px; color: var(--cqa-muted); font-variant-numeric: tabular-nums; }
.cost-chips { display: flex; align-items: center; flex-wrap: wrap; gap: 6px; min-width: 0; }
.cost-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  max-width: 100%;
  min-height: 32px;
  padding: 4px 8px;
  border: 1px solid color-mix(in srgb, var(--chart-accent) 28%, transparent);
  border-radius: 9px;
  background: var(--chart-tint);
  color: inherit;
  cursor: pointer;
  font: 600 0.8125rem/1.3 var(--cqa-font);
}
.cost-chip > span:not(.cost-icon) { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.cost-chip:hover { border-color: var(--chart-accent); }
.cost-clear { min-height: 32px; padding: 4px 8px; border: 0; border-radius: 8px; background: transparent; color: var(--chart-accent); cursor: pointer; font: 600 0.8125rem/1.3 var(--cqa-font); }
.cost-clear:hover { background: var(--chart-tint); }
:is(.cost-chip, .cost-clear, .cost-part):focus-visible { outline: 2px solid var(--chart-accent); outline-offset: -1px; }

.cost-view { display: grid; grid-template-columns: minmax(0, 1fr); gap: 12px; }
:is(.cost-total, .cost-view) { transition: opacity 120ms ease; }
.is-stale { opacity: 0.55; }
.cost-none { padding: 32px 16px; color: var(--cqa-muted); font-size: 0.875rem; text-align: center; }
.cost-parts { min-width: 0; }
/* One grid for all rows, so the bars start and the amounts end in one line. The
   first track holds the padding of the row too. */
.cost-parts ul { display: grid; grid-template-columns: 18px 22px minmax(0, 1fr) minmax(40px, 22%) auto auto; column-gap: 10px; margin: 0 -8px; padding: 0; list-style: none; }
.cost-parts ul:focus { outline: none; }
.cost-parts li { display: grid; grid-column: 1 / -1; grid-template-columns: subgrid; }
.cost-find { margin-bottom: 8px; }
.cost-part {
  display: grid;
  grid-column: 1 / -1;
  grid-template-columns: subgrid;
  align-items: center;
  min-height: 36px;
  padding: 4px 8px;
  border: 0;
  border-radius: 9px;
  background: transparent;
  color: inherit;
  font: 0.875rem/1.35 var(--cqa-font);
  text-align: start;
  text-decoration: none;
}
:is(button, a).cost-part { cursor: pointer; }
:is(button, a).cost-part:hover { background: rgba(var(--v-theme-on-surface), 0.045); }
.cost-part > i { width: 10px; height: 10px; border-radius: 3px; }
.cost-part__name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.cost-part__more { display: grid; place-items: center; width: 22px; color: var(--cqa-muted); }
.cost-part__bar { height: 6px; border-radius: 3px; background: rgba(var(--v-theme-on-surface), 0.06); overflow: hidden; }
.cost-part__bar > i { display: block; height: 100%; min-width: 2px; border-radius: 3px; }
.cost-part strong { font-weight: 600; font-variant-numeric: tabular-nums; text-align: end; }
.cost-part__share { color: var(--cqa-muted); font-size: 0.8125rem; font-variant-numeric: tabular-nums; text-align: end; }

.is-full .cost-parts ul { max-height: 420px; overflow-y: auto; }
@container cost (max-width: 440px) {
  .cost-parts ul { grid-template-columns: 18px 22px minmax(0, 1fr) auto auto; column-gap: 8px; }
  .cost-part { min-height: 40px; }
  /* Nothing to point at a cut name with on a phone. */
  .cost-part__name { display: -webkit-box; white-space: normal; -webkit-box-orient: vertical; -webkit-line-clamp: 2; }
  .cost-part__bar { display: none; }
}
@container cost (min-width: 900px) {
  .is-full .cost-view:has(.cost-view__chart):has(.cost-parts) { grid-template-columns: minmax(0, 1.25fr) minmax(0, 1fr); gap: 32px; }
  .is-full .cost-view__chart { height: 280px; }
}
@media (prefers-reduced-motion: reduce) { :is(.cost-total, .cost-view) { transition: none; } }
</style>
