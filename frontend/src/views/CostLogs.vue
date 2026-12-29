<template>
  <div class="cost-page">
    <ModuleHero scene="cost-logs" :title="$t('cost_logs')" />

    <!-- The range and the filters lead the whole page: the chart and the calls below it. -->
    <v-card class="cqa-floating dashboard-chart--cost" data-guide="costs">
      <div class="cqa-range-bar">
        <ViewModeToggle :model-value="presetOf(range)" :label="$t('dash_range')" :options="presets" @update:model-value="choosePreset" />
        <div class="cqa-date-range">
          <span class="date-label" aria-hidden="true">{{ $t('date_from') }}</span>
          <v-text-field v-model="dateFrom" type="date" :aria-label="$t('date_from')" density="compact" hide-details @change="applyDates" />
          <span class="date-separator" aria-hidden="true">–</span>
          <span class="date-label" aria-hidden="true">{{ $t('date_to') }}</span>
          <v-text-field v-model="dateTo" type="date" :aria-label="$t('date_to')" density="compact" hide-details @change="applyDates" />
        </div>
        <p v-if="datesInvalid" class="cqa-state is-error" role="status">{{ $t('dashboard_date_range_invalid') }}</p>
        <div class="cost-filters">
          <v-select :model-value="source" :items="sources" :label="$t('aic_source')" density="compact" hide-details
            @update:model-value="value => filterBy({ source: value || undefined })" />
          <v-select :model-value="provider || null" :items="providerFilterItems" :label="$t('ai_provider')" density="compact" hide-details clearable
            @update:model-value="value => filterBy({ provider: value || undefined })">
            <template #selection="{ item }">
              <div v-if="item?.value" class="d-flex align-center ga-2 text-truncate">
                <AIProviderIcon :provider="item.value" :size="18" variant="mark" />
                <span class="text-truncate">{{ item.title }}</span>
              </div>
              <span v-else-if="item?.title" class="text-truncate">{{ item.title }}</span>
            </template>
            <template #item="{ props: itemProps, item }">
              <v-list-item v-bind="itemProps" :title="undefined">
                <template #prepend>
                  <AIProviderIcon :provider="item.value" :size="18" variant="mark" class="mr-3" />
                </template>
                <v-list-item-title>{{ item.title }}</v-list-item-title>
              </v-list-item>
            </template>
          </v-select>
        </div>
      </div>
      <div class="cost-body">
        <CostExplorer :key="tenantId" v-model:slice="slice" v-model:all="everyPart" :tenant-id="tenantId" :range="range" :filters="filters" full />
      </div>
    </v-card>

    <v-card class="cqa-floating cost-log" :aria-busy="loading">
      <div class="cqa-floating-head"><h2>{{ $t('aic_log') }}</h2></div>
      <v-progress-linear v-if="loading" indeterminate color="primary" height="2" />
      <div v-if="failed" class="cqa-empty" role="status">
        <span>{{ $t('log_load_failed') }}</span>
        <v-btn size="small" variant="tonal" @click="loadLogs">{{ $t('retry') }}</v-btn>
      </div>
      <div v-else-if="!logs.length" class="cqa-empty" role="status">
        <v-icon size="32" aria-hidden="true">{{ loading ? 'mdi-history' : 'mdi-text-box-search-outline' }}</v-icon>
        {{ $t(loading ? 'loading' : 'log_empty') }}
      </div>
      <template v-else>
        <v-table density="compact" class="cost-table" :aria-label="$t('aic_log')">
          <thead>
            <tr>
              <th>{{ $t('time') }}</th>
              <th>{{ $t('aic_purpose') }}</th>
              <th class="is-provider">Provider</th>
              <th>Model</th>
              <th class="text-right">Input Tokens</th>
              <th class="text-right">Output Tokens</th>
              <th class="text-right">{{ $t('cost') }} (USD)</th>
              <th class="text-right">{{ $t('cost') }} (VND)</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="log in logs" :key="log.id">
              <td class="is-time text-caption">{{ formatTime(log.created_at) }}</td>
              <td class="is-purpose">
                <span v-if="log.purpose" class="cost-purpose">
                  <CostPartIcon by="task" :part-key="log.purpose.key" :hint="log.purpose.area" :size="30" />
                  <span>
                    <b>{{ log.purpose.label }}</b>
                    <small>{{ log.area_label }}</small>
                  </span>
                </span>
              </td>
              <td class="is-provider">
                <v-chip size="x-small" :color="aiProviderMeta(log.provider).color" variant="tonal">
                  <AIProviderIcon v-if="log.provider" :provider="log.provider" :size="14" variant="mark" class="mr-1" />
                  {{ aiProviderMeta(log.provider).label }}
                </v-chip>
              </td>
              <td class="is-model text-body-2">
                <span v-if="log.model" class="d-inline-flex align-center ga-2">
                  <AIModelIcon :model="log.model" :provider="log.provider" :size="16" />
                  <span>{{ log.model }}</span>
                </span>
              </td>
              <td class="is-in text-right text-body-2">{{ log.input_tokens?.toLocaleString('vi-VN') }}</td>
              <td class="is-out text-right text-body-2">{{ log.output_tokens?.toLocaleString('vi-VN') }}</td>
              <td class="is-usd text-right text-body-2">${{ log.cost_usd?.toFixed(4) }}</td>
              <td class="is-vnd text-right text-body-2">{{ vnd(log.cost_usd, exchangeRate) }}</td>
            </tr>
          </tbody>
          <tfoot>
            <tr class="font-weight-bold">
              <td class="is-provider" aria-hidden="true" />
              <td colspan="5" class="text-right">{{ $t('aic_page_total') }}:</td>
              <td class="text-right">${{ pageCost.toFixed(4) }}</td>
              <td class="text-right">{{ vnd(pageCost, exchangeRate) }}</td>
            </tr>
          </tfoot>
        </v-table>
        <footer class="cqa-foot">
          <span role="status">{{ $t('log_range', shownRange) }}</span>
          <v-pagination v-if="totalPages > 1" v-model="page" :length="totalPages" :total-visible="5" density="compact" size="small" active-color="primary" />
        </footer>
      </template>
    </v-card>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter, type LocationQueryRaw } from 'vue-router'
import api from '../api'
import AIProviderIcon from '../components/AIProviderIcon.vue'
import AIModelIcon from '../components/AIModelIcon.vue'
import ViewModeToggle from '../components/ViewModeToggle.vue'
import CostExplorer from '../components/ai-cost/CostExplorer.vue'
import CostPartIcon from '../components/ai-cost/CostPartIcon.vue'
import { dayIn, daysWithin, sliceFilters, sliceOf, sliceQuery, vnd, type CostSlice } from '../components/ai-cost/slice'
import { providerOptions } from '../composables/aiModelCatalog'
import { aiProviderMeta } from '../utils/aiProvider'
import { DATE_PRESETS, presetDays, presetOf, type DatePreset } from '../utils/datePresets'
import ModuleHero from '../components/module-hero/ModuleHero.vue'

interface CostLog {
  id: string
  created_at: string
  provider: string
  model: string
  input_tokens: number
  output_tokens: number
  cost_usd: number
  purpose?: { key: string; label: string; area: string }
  area_label?: string
}

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const tenantId = computed(() => route.params.tenantId as string)

// ---- What the page shows is its address: back, a reload and a sent link all bring it back.
const query = shallowRef(route.query)
const page = ref(1)
const here = route.name
// The links to this page sit low on the home page.
onMounted(() => window.scrollTo({ top: 0, behavior: 'instant' }))
// The next page's address is not this page's.
watch(() => route.query, value => { if (route.name === here) query.value = value })

const range = computed(() => {
  const usual = presetDays('28days')
  return { from: dayIn(query.value.from) || usual.from, to: dayIn(query.value.to) || usual.to }
})
const provider = computed(() => String(query.value.provider ?? ''))
const SOURCES: Record<string, Record<string, string>> = {
  chatbot: { source: 'chatbot' }, public: { source: 'chatbot', segment: 'public' }, private: { source: 'chatbot', segment: 'private' }, job: { source: 'job' },
}
const source = computed(() => String(query.value.source ?? '') in SOURCES ? String(query.value.source) : '')
const filters = computed((): Record<string, string> => ({ ...SOURCES[source.value], ...(provider.value ? { provider: provider.value } : {}) }))
const slice = computed<CostSlice>({
  get: () => sliceOf(query.value),
  // Back returns from a part that was opened, not from every look at a column.
  set: next => {
    const step = next.path.length !== slice.value.path.length
    go({ ...sliceQuery(next), ...(step || next.by !== slice.value.by ? { all: undefined } : {}) }, step)
  },
})
const everyPart = computed({ get: () => query.value.all === '1', set: open => go({ all: open ? '1' : undefined }) })

function go(patch: LocationQueryRaw, step = false) {
  const to = { query: { ...query.value, ...patch } }
  void (step ? router.push(to) : router.replace(to))
}
const filterBy = (patch: LocationQueryRaw) => go(patch)
/** A picked column belongs to the range it was picked in. */
const showDays = (from?: string, to?: string) => go({ from, to, day: undefined, day_to: undefined })

const presets = computed(() => DATE_PRESETS.map(value => ({ value: value as DatePreset | '', label: t(`dash_range_${value}`) })))
function choosePreset(preset: DatePreset | '') {
  if (!preset) return
  const days = presetDays(preset)
  // The usual range stays out of the address, so a kept link stays current.
  if (preset === '28days') showDays()
  else showDays(days.from, days.to)
}
const dateFrom = ref('')
const dateTo = ref('')
const datesInvalid = computed(() => dateFrom.value > dateTo.value)
watch(range, days => { dateFrom.value = days.from; dateTo.value = days.to }, { immediate: true })
function applyDates() {
  if (!dateFrom.value) dateFrom.value = range.value.from
  if (!dateTo.value) dateTo.value = range.value.to
  if (!datesInvalid.value) showDays(dateFrom.value, dateTo.value)
}

const sources = computed(() => [
  { title: t('aic_source_all'), value: '' },
  ...Object.keys(SOURCES).map(value => ({ title: t(`aic_source_${value}`), value })),
])
const providerFilterItems = providerOptions.map(option => ({
  title: aiProviderMeta(option.value).label,
  value: option.value,
}))

// ---- The calls behind the numbers above
const logs = shallowRef<CostLog[]>([])
const total = ref(0)
const perPage = 20
const exchangeRate = ref(26000)
const loading = ref(false)
const failed = ref(false)
const totalPages = computed(() => Math.ceil(total.value / perPage))
const pageCost = computed(() => logs.value.reduce((sum, log) => sum + (log.cost_usd || 0), 0))
const shownRange = computed(() => {
  const from = (page.value - 1) * perPage + 1
  const written = (value: number) => value.toLocaleString(locale.value)
  return { from: written(from), to: written(from + logs.value.length - 1), total: written(total.value) }
})
const logFilters = computed(() => ({ ...filters.value, ...sliceFilters(slice.value), ...range.value, ...daysWithin(slice.value, range.value) }))
let request = 0

async function loadLogs() {
  const current = ++request
  loading.value = true
  failed.value = false
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/cost-logs`, { params: { page: page.value, per_page: perPage, ...logFilters.value } })
    if (current !== request) return
    logs.value = data.data ?? []
    total.value = data.total ?? 0
    exchangeRate.value = data.exchange_rate || 26000
  } catch {
    if (current === request) failed.value = true
  } finally {
    if (current === request) loading.value = false
  }
}
const wanted = computed(() => JSON.stringify([tenantId.value, logFilters.value]))
watch(wanted, () => { page.value = 1 }, { flush: 'sync' })
watch([wanted, page], loadLogs, { immediate: true })

function formatTime(d: string) {
  const dt = new Date(d)
  const dd = String(dt.getDate()).padStart(2, '0')
  const mm = String(dt.getMonth() + 1).padStart(2, '0')
  const hh = String(dt.getHours()).padStart(2, '0')
  const mi = String(dt.getMinutes()).padStart(2, '0')
  return `${dd}/${mm}/${dt.getFullYear()} ${hh}:${mi}`
}
</script>

<style scoped>
.cost-page { container: cost-page / inline-size; letter-spacing: normal; }
.cost-filters { display: flex; flex: 1 1 100%; gap: 12px; }
.cost-filters > .v-select { flex: 0 1 230px; min-width: 0; }
.cost-filters :deep(.v-field) { border-radius: 10px; font-size: 0.875rem; }
.cost-body { padding: 18px 20px 20px; }

/* Clip, not hide: the count and pages stick to the window. */
.cost-log.cqa-floating { overflow: clip; }
.cost-log h2 { margin: 0; font-size: 1rem; font-weight: 700; line-height: 1.35; }
.cost-table { font-variant-numeric: tabular-nums; }
.cost-purpose { display: flex; align-items: center; gap: 10px; min-width: 190px; padding-block: 5px; }
.cost-purpose > span:last-child { min-width: 0; }
.cost-purpose b { display: block; font-size: 0.875rem; font-weight: 600; line-height: 1.35; }
.cost-purpose small { display: block; color: var(--cqa-muted); font-size: 0.75rem; line-height: 1.35; }

/* Beside the chat: the logo of the model already says whose it is. */
@container cost-page (max-width: 1000px) {
  .cost-table.v-table :deep(.is-provider) { display: none; }
  .cost-table.v-table :deep(:is(th, td)) { padding-inline: 8px; }
  .cost-purpose { min-width: 150px; }
}
@container cost-page (max-width: 600px) {
  .cost-filters > .v-select { flex: 1 1 0; }
  .cost-body { padding: 14px; }
}
/* On a phone a call is three short lines: what for and how much, the model, when and how many tokens. */
@media (max-width: 599.98px) {
  .cost-log .cqa-foot { flex-wrap: wrap; justify-content: center; }
  .cost-table.v-table :deep(tbody tr) { display: grid; grid-template-columns: minmax(0, 1fr) auto auto; column-gap: 12px; align-items: center; padding: 10px 14px; }
  .cost-table.v-table :deep(tbody td) { min-height: 0; padding: 2px 0 !important; }
  .cost-table.v-table :deep(tbody td + td) { border-top: 0 !important; }
  .cost-table.v-table :deep(tbody td[data-label] > *) { max-width: 100%; }
  .cost-table.v-table :deep(tbody td::before) { display: none; }
  .cost-table.v-table :deep(tbody td:is(.is-time, .is-purpose, .is-provider, .is-model)) { justify-content: flex-start; text-align: start; }
  .cost-table.v-table :deep(tbody .is-purpose) { grid-area: 1 / 1; }
  .cost-table.v-table :deep(tbody .is-usd) { grid-area: 1 / 2 / auto / -1; font-weight: 600; }
  .cost-table.v-table :deep(tbody .is-model) { grid-area: 2 / 1; }
  .cost-table.v-table :deep(tbody .is-vnd) { grid-area: 2 / 2 / auto / -1; }
  .cost-table.v-table :deep(tbody .is-time) { grid-area: 3 / 1; }
  .cost-table.v-table :deep(tbody .is-in) { grid-area: 3 / 2; }
  .cost-table.v-table :deep(tbody .is-out) { grid-area: 3 / 3; }
  .cost-table.v-table :deep(tbody td:is(.is-time, .is-in, .is-out)) { color: var(--cqa-muted); font-size: 0.75rem; }
  .cost-table.v-table :deep(tbody td:is(.is-in, .is-out)) { gap: 4px; }
  .cost-table.v-table :deep(tbody td:is(.is-in, .is-out)::before) { display: block; flex: none; max-width: none; margin: 0; }
  .cost-table.v-table :deep(tbody .is-in::before) { content: 'in'; }
  .cost-table.v-table :deep(tbody .is-out::before) { content: 'out'; }
  .cost-table.v-table :deep(tfoot) { display: block; }
  .cost-table.v-table :deep(tfoot tr) { display: flex; gap: 16px; padding: 4px 14px 8px; }
  .cost-table.v-table :deep(tfoot td) { height: auto; padding: 0; border: 0; }
  .cost-table.v-table :deep(tfoot td:nth-child(2)) { margin-inline-end: auto; }
}
</style>
