<template>
  <div>
    <header class="d-flex align-center justify-space-between flex-wrap ga-3 mb-4">
      <div class="d-flex align-center ga-2">
        <v-btn icon="mdi-arrow-left" variant="text" size="small" :to="`/${tenantId}/jobs`" :aria-label="$t('back')" />
        <h1 class="text-h5 font-weight-bold">{{ job.name }}</h1>
      </div>
      <div v-if="canRead" class="d-flex ga-2 flex-wrap">
        <v-btn variant="outlined" prepend-icon="mdi-refresh" :loading="loading" @click="load">{{ $t('debt_reload') }}</v-btn>
        <v-btn v-if="canEdit" variant="outlined" prepend-icon="mdi-cog-outline" :to="`/${tenantId}/jobs/${job.id}/edit`">
          {{ $t('debt_config_title') }}
        </v-btn>
        <v-btn v-if="canEdit" color="primary" prepend-icon="mdi-cloud-download-outline" :loading="running" :disabled="loading" @click="run">
          {{ $t('debt_run') }}
        </v-btn>
      </div>
    </header>

    <v-alert v-if="!canRead" type="warning" variant="tonal">{{ $t('debt_report_permission') }}</v-alert>
    <template v-else>
      <v-alert v-if="error" type="error" variant="tonal" class="mb-4">{{ error }}</v-alert>
      <v-progress-linear v-if="initialLoading || running" indeterminate :aria-label="$t('loading')" class="mb-4" />
      <p v-if="running" role="status" class="text-body-2 text-medium-emphasis mb-4">{{ $t('debt_working') }}</p>

      <v-alert v-if="snapshot?.latest_run?.status === 'error'" type="error" variant="tonal" class="mb-4">
        <strong>{{ $t('debt_run_failed') }}</strong>
        <p v-if="snapshot.latest_run.error_message">{{ snapshot.latest_run.error_message }}</p>
        <p v-if="report">{{ $t('debt_using_previous') }}</p>
      </v-alert>

      <template v-if="report">
        <v-alert v-if="scopeChanged" type="warning" variant="tonal" class="mb-4">{{ $t('debt_scope_changed') }}</v-alert>
        <v-card variant="flat" border class="pa-4 mb-4">
          <div class="d-flex flex-wrap ga-2 align-center justify-space-between">
            <p class="text-body-2 font-weight-medium">
              {{ $t('debt_scope', { start: date(report.start_date), end: date(report.as_of), branch: report.branch, currency: report.currency }) }}
            </p>
            <p v-if="snapshot?.snapshot_at" class="text-caption text-medium-emphasis">
              {{ $t('debt_snapshot_at', { time: time(snapshot.snapshot_at) }) }}
            </p>
          </div>
          <p class="text-caption text-medium-emphasis mt-2 mb-2">{{ $t('debt_scope_hint') }}</p>
          <p class="text-caption text-medium-emphasis">{{ scheduleText }}</p>
          <p v-if="report.due_dates_estimated" class="text-caption text-medium-emphasis mt-2">{{ $t('debt_due_dates_estimated') }}</p>
        </v-card>

        <div class="debt-scorecards mb-4">
          <dl
            v-for="group in metricGroups"
            :key="group.name"
            class="debt-score-group"
            :class="`debt-score-group--${group.name}`"
          >
            <div
              v-for="metric in group.metrics"
              :key="metric.field"
              class="debt-score-card"
              :class="{ 'debt-score-card--overdue': metric.field === 'overdue_amount' && report.totals.overdue_amount > 0 }"
            >
              <dt class="debt-score-label">{{ $t(metric.label, { days: soonDays }) }}</dt>
              <dd class="debt-score-value">{{ amount(report.totals[metric.field]) }}</dd>
              <dd v-if="metric.count" class="debt-score-count">
                {{ $t(metric.count.label, { count: report.totals[metric.count.field] }) }}
              </dd>
            </div>
          </dl>
        </div>

        <section class="debt-aging mb-4" aria-labelledby="debt-aging-title">
          <h2 id="debt-aging-title" class="debt-aging-title">{{ $t('debt_aging') }}</h2>
          <table class="debt-aging-table" aria-labelledby="debt-aging-title">
            <thead>
              <tr>
                <th scope="col">{{ $t('debt_aging_range') }}</th>
                <th scope="col" class="debt-aging-number">{{ $t('debt_aging_amount') }}</th>
                <th scope="col" class="debt-aging-number">{{ $t('debt_aging_share') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="bucket in agingBuckets" :key="bucket.label">
                <th scope="row">{{ $t(bucket.label) }}</th>
                <td class="debt-aging-number debt-aging-amount">{{ amount(bucket.amount) }}</td>
                <td class="debt-aging-number">
                  <div class="debt-aging-share">
                    <span class="debt-aging-track" aria-hidden="true">
                      <span class="debt-aging-fill" :style="{ width: `${bucket.share * 100}%` }" />
                    </span>
                    <span>{{ shareFormat.format(bucket.share) }}</span>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </section>

        <v-card variant="flat" border>
          <div class="d-flex flex-wrap ga-2 justify-space-between align-center pa-4">
            <h2 class="text-subtitle-1 font-weight-bold">{{ $t('debt_customers') }}</h2>
            <div class="debt-filters d-flex flex-wrap ga-2">
              <v-select
                v-model="balanceFilter"
                :items="balanceFilters"
                :label="$t('debt_filter')"
                density="compact"
                variant="outlined"
                hide-details
                class="debt-search"
              />
              <v-text-field v-model="search" :label="$t('debt_search')" prepend-inner-icon="mdi-magnify" density="compact" variant="outlined" hide-details class="debt-search" />
            </div>
          </div>
          <v-data-table
            :headers="headers"
            :items="customers"
            :items-per-page="15"
            item-value="code"
            density="comfortable"
            :no-data-text="$t(search.trim() || balanceFilter !== 'all' ? 'debt_no_match' : 'debt_no_customers')"
          >
            <template #[`item.name`]="{ item }">
              <div class="py-2">
                <span class="font-weight-medium">{{ item.name || item.code }}</span>
                <div v-if="item.name" class="text-caption text-medium-emphasis">{{ item.code }}</div>
              </div>
            </template>
            <template #[`item.totals.total_outstanding`]="{ item }">{{ amount(item.totals.total_outstanding) }}</template>
            <template #[`item.totals.due_amount`]="{ item }">{{ amount(item.totals.due_amount) }}</template>
            <template #[`item.totals.overdue_amount`]="{ item }">
              <span :class="{ 'text-error font-weight-medium': item.totals.overdue_amount > 0 }">{{ amount(item.totals.overdue_amount) }}</span>
            </template>
            <template #[`item.totals.due_soon_amount`]="{ item }">{{ amount(item.totals.due_soon_amount) }}</template>
            <template #[`item.oldest_due_date`]="{ item }">{{ item.oldest_due_date ? date(item.oldest_due_date) : '—' }}</template>
            <template #[`item.actions`]="{ item }">
              <v-btn variant="text" size="small" :aria-label="`${$t('debt_open_customer')} · ${item.code}`" @click="selected = item">
                {{ $t('debt_open_customer') }}
              </v-btn>
            </template>
          </v-data-table>
        </v-card>

        <CustomerDebtCustomerDialog
          v-if="selected"
          :key="selected.code"
          :customer="selected"
          :base="base"
          :currency="report.currency"
          :soon-days="soonDays"
          :can-send="canEdit && authStore.canEdit('crm')"
          @close="selected = null"
        />
      </template>
      <v-card v-else-if="!initialLoading && !error && !running" class="pa-6">
        <h2 class="text-subtitle-1 font-weight-bold">{{ $t('debt_empty_title') }}</h2>
        <p class="text-body-2 text-medium-emphasis mt-2">{{ $t('debt_empty_hint') }}</p>
        <p class="text-caption text-medium-emphasis mt-2">{{ scheduleText }}</p>
      </v-card>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { useAuthStore } from '../../stores/auth'
import type { Job } from '../../stores/jobs'
import {
  customerDebtAmount,
  customerDebtDate,
  customerDebtTimeZone,
  type CustomerDebtCustomer,
  type CustomerDebtSnapshot,
  type CustomerDebtTotals,
} from '../../utils/customer-debt'
import CustomerDebtCustomerDialog from './CustomerDebtCustomerDialog.vue'

const props = defineProps<{ job: Job; tenantId: string }>()
const { t, locale } = useI18n()
const authStore = useAuthStore()
const canRead = computed(() => authStore.canView('crm') && authStore.canView('jobs'))
const canEdit = computed(() => canRead.value && authStore.canEdit('jobs'))
const base = computed(() => `/tenants/${props.tenantId}/jobs/${props.job.id}/customer-debt`)
const snapshot = ref<CustomerDebtSnapshot | null>(null)
const selected = ref<CustomerDebtCustomer | null>(null)
const search = ref('')
const balanceFilter = ref<keyof CustomerDebtTotals | 'all'>('all')
const error = ref('')
const loading = ref(false)
const initialLoading = ref(true)
const starting = ref(false)
const running = computed(() => starting.value || snapshot.value?.latest_run?.status === 'running')
const report = computed(() => snapshot.value?.report)
const soonDays = computed(() => report.value?.upcoming_days || 7)
const scopeChanged = computed(() => {
  const config = snapshot.value?.config
  const current = report.value
  return !!config && !!current && (
    config.start_date.trim() !== current.start_date
    || (config.currency.trim().toUpperCase() || 'VND') !== current.currency
    || (!!config.branch.trim() && config.branch.trim() !== current.branch)
  )
})
const scheduleText = computed(() => {
  if (props.job.schedule_type === 'manual') return t('schedule_manual')
  return props.job.is_active ? t('debt_schedule_detail', { cron: props.job.schedule_cron }) : t('debt_schedule_paused')
})
let poll: ReturnType<typeof setTimeout> | undefined
const request = new AbortController()

type DebtMetric = {
  field: keyof CustomerDebtTotals
  label: string
  count?: { field: keyof CustomerDebtTotals; label: string }
}

const metricGroups: { name: 'primary' | 'secondary'; metrics: DebtMetric[] }[] = [
  {
    name: 'primary',
    metrics: [
      { field: 'total_outstanding', label: 'debt_total', count: { field: 'open_items', label: 'debt_open_items' } },
      { field: 'due_amount', label: 'debt_due' },
      { field: 'overdue_amount', label: 'debt_overdue', count: { field: 'overdue_items', label: 'debt_overdue_items' } },
    ],
  },
  {
    name: 'secondary',
    metrics: [
      { field: 'due_today_amount', label: 'debt_today' },
      { field: 'due_soon_amount', label: 'debt_soon' },
      { field: 'unknown_due_amount', label: 'debt_unknown' },
      { field: 'credit_amount', label: 'debt_credit' },
    ],
  },
]
const aging = [
  { field: 'overdue_1_30', label: 'debt_aging_1_30' },
  { field: 'overdue_31_60', label: 'debt_aging_31_60' },
  { field: 'overdue_61_90', label: 'debt_aging_61_90' },
  { field: 'overdue_over_90', label: 'debt_aging_90_plus' },
] as const
const agingBuckets = computed(() => {
  const totals = report.value?.totals
  const overdue = totals?.overdue_amount ?? 0
  return aging.map(({ field, label }) => {
    const balance = totals?.[field] ?? 0
    return { label, amount: balance, share: overdue > 0 ? balance / overdue : 0 }
  })
})
const shareFormat = computed(() => new Intl.NumberFormat(locale.value, { style: 'percent', maximumFractionDigits: 1 }))
const headers = computed(() => [
  { title: t('debt_customer'), key: 'name' },
  { title: t('debt_total'), key: 'totals.total_outstanding', align: 'end' },
  { title: t('debt_due'), key: 'totals.due_amount', align: 'end' },
  { title: t('debt_overdue'), key: 'totals.overdue_amount', align: 'end' },
  { title: t('debt_soon', { days: soonDays.value }), key: 'totals.due_soon_amount', align: 'end' },
  { title: t('debt_oldest_due'), key: 'oldest_due_date' },
  { title: t('actions'), key: 'actions', sortable: false },
] as const)
const balanceFilters = computed(() => [
  { title: t('debt_filter_all'), value: 'all' },
  { title: t('debt_overdue'), value: 'overdue_amount' },
  { title: t('debt_today'), value: 'due_today_amount' },
  { title: t('debt_soon', { days: soonDays.value }), value: 'due_soon_amount' },
  { title: t('debt_unknown'), value: 'unknown_due_amount' },
  { title: t('debt_credit'), value: 'credit_amount' },
])
const customers = computed(() => {
  const query = search.value.trim().toLocaleLowerCase(locale.value)
  const filter = balanceFilter.value
  return (report.value?.customers ?? []).filter(item =>
    (filter === 'all' || item.totals[filter] > 0)
    && `${item.code} ${item.name}`.toLocaleLowerCase(locale.value).includes(query),
  )
})
const amount = (value: number) => customerDebtAmount(value, report.value?.currency || 'VND', locale.value)
const date = (value: string) => customerDebtDate(value, locale.value)
const time = (value: string) => new Intl.DateTimeFormat(locale.value, { dateStyle: 'short', timeStyle: 'short', timeZone: customerDebtTimeZone }).format(new Date(value))

async function load() {
  if (loading.value || !canRead.value || request.signal.aborted) return
  clearTimeout(poll)
  loading.value = true
  error.value = ''
  try {
    const { data } = await api.get<CustomerDebtSnapshot>(base.value, { signal: request.signal })
    snapshot.value = data
    if (data.latest_run?.status === 'running') poll = setTimeout(load, 2500)
  } catch (err: any) {
    if (!request.signal.aborted) error.value = err?.response?.data?.details || err?.response?.data?.message || t('debt_load_failed')
  } finally {
    loading.value = false
    initialLoading.value = false
  }
}

async function run() {
  if (running.value || loading.value) return
  starting.value = true
  error.value = ''
  try {
    await api.post(`${base.value}/run`, {}, { signal: request.signal })
    await load()
  } catch (err: any) {
    if (!request.signal.aborted) error.value = err?.response?.data?.message || t('debt_start_failed')
  } finally {
    starting.value = false
  }
}

watch(canRead, ready => { if (ready) void load() }, { immediate: true })
onUnmounted(() => {
  clearTimeout(poll)
  request.abort()
})
</script>

<style scoped>
.debt-scorecards,
.debt-aging {
  container-type: inline-size;
}

.debt-score-group {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0.75rem;
  margin: 0;
}

.debt-score-group--primary {
  --debt-score-size: 1.625rem;
  margin-block-end: 0.75rem;
}

.debt-score-group--primary > :first-child {
  grid-column: 1 / -1;
}

.debt-score-card {
  display: grid;
  grid-row: span 3;
  grid-template-rows: subgrid;
  row-gap: 0.375rem;
  min-inline-size: 0;
  padding: 0.875rem;
}

.debt-score-card,
.debt-aging {
  border: thin solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 0.75rem;
  background: rgb(var(--v-theme-surface));
}

.debt-score-card--overdue {
  border-color: rgba(var(--v-theme-primary), 0.35);
}

.debt-score-card--overdue .debt-score-value {
  color: color-mix(in srgb, rgb(var(--v-theme-primary)) 76%, rgb(var(--v-theme-on-surface)));
}

.debt-score-label,
.debt-score-count {
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
  line-height: 1.35;
}

.debt-score-label {
  font-size: 0.875rem;
  font-weight: 500;
}

.debt-score-value {
  min-block-size: 1.2em;
  margin: 0;
  overflow-x: auto;
  font-size: clamp(1rem, 3.5cqi, var(--debt-score-size, 1.25rem));
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  line-height: 1.2;
  white-space: nowrap;
}

.debt-score-count {
  margin: 0;
  font-size: 0.75rem;
}

.debt-aging-title {
  margin: 0;
  padding: 1rem;
  font-size: 1rem;
  font-weight: 700;
}

.debt-aging-table {
  inline-size: 100%;
  border-collapse: collapse;
  font-size: 0.875rem;
  text-align: start;
}

.debt-aging-table thead {
  background: rgba(var(--v-theme-on-surface), 0.04);
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

.debt-aging-table :is(th, td) {
  padding: 0.625rem 1rem;
  border-block-start: thin solid rgba(var(--v-border-color), var(--v-border-opacity));
}

.debt-aging-table th {
  font-weight: 500;
}

.debt-aging-table th:first-child {
  text-align: start;
}

.debt-aging-number {
  text-align: end;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.debt-aging-amount {
  font-weight: 650;
}

.debt-aging-share {
  display: grid;
  grid-template-columns: minmax(3rem, 1fr) 4.5em;
  align-items: center;
  column-gap: 0.75rem;
}

.debt-aging-track {
  block-size: 0.375rem;
  background: rgba(var(--v-theme-on-surface), 0.08);
}

.debt-aging-track,
.debt-aging-fill {
  border-radius: 100px;
}

.debt-aging-fill {
  display: block;
  block-size: 100%;
  max-inline-size: 100%;
  background: rgb(var(--v-theme-primary));
}

@container (min-width: 36rem) {
  .debt-score-group--primary {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }

  .debt-score-group--primary > :first-child {
    grid-column: auto;
  }
}

@container (min-width: 48rem) {
  .debt-score-group--secondary {
    grid-template-columns: repeat(4, minmax(0, 1fr));
  }
}

@container (width < 36rem) {
  .debt-score-group--primary > :first-child .debt-score-value {
    font-size: 1.375rem;
  }
}

@container (max-width: 25rem) {
  .debt-aging-title {
    padding-inline: 0.75rem;
  }

  .debt-aging-table :is(th, td) {
    padding-inline: 0.5rem;
  }

  .debt-aging-share {
    display: block;
  }

  .debt-aging-track {
    display: none;
  }
}

@container (max-width: 18rem) {
  .debt-score-group {
    grid-template-columns: minmax(0, 1fr);
  }
}

.debt-filters {
  max-width: 100%;
}

.debt-search {
  max-width: 20rem;
  min-width: min(100%, 15rem);
}
</style>
