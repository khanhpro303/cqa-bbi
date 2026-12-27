<template>
  <div class="debt-job">
    <div class="job-header mb-4">
      <div class="d-flex align-center min-width-0">
        <v-btn icon="mdi-arrow-left" variant="text" size="small" :to="`/${tenantId}/jobs`" :aria-label="$t('back')" />
        <h1 class="text-h5 font-weight-bold ml-2">{{ job.name }}</h1>
      </div>
      <div v-if="canRead" class="d-flex ga-2 flex-wrap">
        <v-btn variant="outlined" prepend-icon="mdi-refresh" size="small" :loading="loading" @click="load">{{ $t('debt_reload') }}</v-btn>
        <v-btn v-if="canEdit" variant="outlined" prepend-icon="mdi-cog-outline" size="small" :to="`/${tenantId}/jobs/${job.id}/edit`">
          {{ $t('debt_config_title') }}
        </v-btn>
        <v-btn v-if="canEdit" color="primary" prepend-icon="mdi-cloud-download-outline" size="small" :loading="running" :disabled="loading" @click="run">
          {{ $t('debt_run') }}
        </v-btn>
      </div>
    </div>

    <v-alert v-if="!canRead" type="warning" variant="tonal">{{ $t('debt_report_permission') }}</v-alert>
    <template v-else>
      <v-card class="pa-4 mb-4">
        <h2 class="text-subtitle-1 font-weight-bold"><v-icon start size="small">mdi-information</v-icon>{{ $t('job_info') }}</h2>
        <dl class="info-grid mt-4">
          <div><dt class="info-label">{{ $t('job_type') }}</dt><dd><v-chip color="primary" variant="tonal" size="small">{{ $t('debt_job_type') }}</v-chip></dd></div>
          <div><dt class="info-label">{{ $t('debt_refresh_schedule') }}</dt><dd class="text-body-2">{{ scheduleText }}</dd></div>
          <div>
            <dt class="info-label">{{ $t('status') }}</dt>
            <dd><v-chip :color="job.is_active ? 'success' : 'grey'" variant="tonal" size="small">{{ $t(job.is_active ? 'active' : 'inactive') }}</v-chip></dd>
          </div>
          <div>
            <dt class="info-label">{{ $t('debt_snapshot_time') }}</dt>
            <dd class="text-body-2">{{ !snapshot ? '—' : snapshot.snapshot_at ? time(snapshot.snapshot_at) : $t('debt_no_data_yet') }}</dd>
          </div>
          <template v-if="report">
            <div>
              <dt class="info-label">{{ $t('debt_scope_dates') }}</dt>
              <dd class="text-body-2">{{ $t('debt_scope_range', { start: date(report.start_date), end: date(report.as_of) }) }}</dd>
            </div>
            <div><dt class="info-label">{{ $t('debt_branch') }}</dt><dd class="text-body-2">{{ report.branch || '—' }}</dd></div>
            <div><dt class="info-label">{{ $t('debt_currency') }}</dt><dd class="text-body-2">{{ report.currency }}</dd></div>
          </template>
        </dl>
        <p v-if="report" class="text-caption text-medium-emphasis mt-4 mb-0">{{ $t('debt_scope_hint') }}</p>
      </v-card>

      <v-alert v-if="error" type="error" variant="tonal" class="mb-4">{{ error }}</v-alert>
      <v-alert v-if="running" type="info" variant="tonal" class="mb-4" role="status">{{ $t('debt_working') }}</v-alert>
      <v-alert v-if="snapshot?.latest_run?.status === 'error'" type="error" variant="tonal" class="mb-4">
        <div class="font-weight-bold">{{ $t('debt_run_failed') }}</div>
        <div v-if="snapshot.latest_run.error_message" class="error-text mt-1">{{ snapshot.latest_run.error_message }}</div>
        <div v-if="report" class="text-caption mt-1">{{ $t('debt_using_previous') }}</div>
      </v-alert>
      <v-alert v-if="scopeChanged" type="warning" variant="tonal" class="mb-4">{{ $t('debt_scope_changed') }}</v-alert>

      <div v-if="initialLoading" role="status" :aria-label="$t('loading')">
        <div class="scorecards">
          <v-card v-for="n in 4" :key="n"><v-skeleton-loader type="list-item-two-line" /></v-card>
        </div>
        <v-card><v-skeleton-loader type="heading, table-tbody" /></v-card>
      </div>

      <template v-else-if="report">
        <div v-ascii-reveal class="scorecards">
          <v-card v-for="tile in tiles" :key="tile.label" class="pa-4" data-ascii="surface">
            <div class="stat-content">
              <div class="info-label">{{ tile.label }}</div>
              <v-icon :color="tile.color" size="28">{{ tile.icon }}</v-icon>
            </div>
            <div class="stat-value" data-ascii-value :class="{ 'debt-late': tile.late }">{{ tile.value }}</div>
            <div class="text-caption text-medium-emphasis mt-1">{{ tile.hint }}</div>
          </v-card>
        </div>

        <v-card class="pa-4 mb-4 debt-breakdown">
          <h2 class="text-subtitle-1 font-weight-bold"><v-icon start size="small">mdi-chart-bar-stacked</v-icon>{{ $t('debt_breakdown') }}</h2>
          <template v-if="report.totals.total_outstanding > 0">
            <p class="text-caption text-medium-emphasis mt-1 mb-3">{{ $t('debt_breakdown_hint') }}</p>
            <CustomerDebtBar tall :totals="report.totals" :currency="report.currency" :soon-days="soonDays" :active="shownPart" />
            <div v-ascii-reveal class="debt-groups mt-3">
              <button
                v-for="part in parts"
                :key="part.key"
                type="button"
                class="debt-group debt-part"
                :class="`is-${part.key}`"
                :disabled="!part.amount"
                :aria-pressed="filter === part.key"
                @click="pickPart(part.key)"
                @pointerenter="hovered = $event.pointerType === 'mouse' ? part.key : ''"
                @pointerleave="hovered = ''"
              >
                <span class="debt-group-name"><span class="debt-swatch debt-part-fill" aria-hidden="true" />{{ part.label }}</span>
                <span class="debt-group-amount" data-ascii-value>{{ amount(part.amount) }}</span>
                <span class="debt-group-share" data-ascii-value>{{ share(part.amount) }}</span>
              </button>
            </div>
          </template>
          <p v-else class="text-body-2 text-medium-emphasis mt-3 mb-0">{{ $t('debt_breakdown_empty') }}</p>
          <p v-if="report.due_dates_estimated" class="debt-note text-caption text-medium-emphasis mt-3 mb-0">
            <v-icon size="16">mdi-information-outline</v-icon>{{ $t('debt_due_dates_estimated') }}
          </p>
        </v-card>

        <v-card ref="list" class="debt-list">
          <div class="pa-4 pb-2">
            <div class="d-flex align-center flex-wrap ga-3">
              <div class="debt-list-name">
                <h2 class="text-subtitle-1 font-weight-bold"><v-icon start size="small">mdi-account-cash-outline</v-icon>{{ $t('debt_customers') }}</h2>
                <p class="text-caption text-medium-emphasis mt-1 mb-0" aria-live="polite">{{ listSum }}</p>
              </div>
              <v-text-field
                v-model="search"
                :placeholder="$t('debt_search')"
                :aria-label="$t('debt_search')"
                prepend-inner-icon="mdi-magnify"
                density="compact"
                variant="outlined"
                clearable
                hide-details
                class="debt-search"
              />
            </div>
            <v-chip-group v-model="filter" mandatory selected-class="text-primary" class="mt-1">
              <v-chip
                v-for="item in filters"
                :key="item.value"
                :value="item.value"
                size="small"
                variant="outlined"
                role="button"
                :aria-pressed="filter === item.value"
              >
                {{ item.title }}<span class="ml-1 debt-chip-count">({{ item.count }})</span>
              </v-chip>
            </v-chip-group>
          </div>
          <v-data-table
            :headers="headers"
            :items="customers"
            :items-per-page="15"
            item-value="code"
            density="comfortable"
            class="debt-table cqa-keep-table"
            :no-data-text="$t(search?.trim() || filter !== 'all' ? 'debt_no_match' : 'debt_no_customers')"
            @click:row="openRow"
          >
            <template #[`item.name`]="{ item }">
              <div class="py-2">
                <div class="font-weight-medium">{{ item.name || item.code }}</div>
                <div v-if="item.name" class="text-caption text-medium-emphasis">{{ item.code }}</div>
              </div>
            </template>
            <template #[`item.breakdown`]="{ item }">
              <CustomerDebtBar :totals="item.totals" :currency="report.currency" :soon-days="soonDays" :active="activePart" />
            </template>
            <template #[`item.totals.total_outstanding`]="{ item }"><span class="font-weight-bold">{{ number(item.totals.total_outstanding) }}</span></template>
            <template #[`item.totals.due_amount`]="{ item }"><span :class="{ 'debt-zero': !item.totals.due_amount, 'debt-same': item.totals.due_amount === item.totals.overdue_amount }">{{ number(item.totals.due_amount) }}</span></template>
            <template #[`item.totals.overdue_amount`]="{ item }">
              <span :class="item.totals.overdue_amount > 0 ? 'debt-late font-weight-medium' : 'debt-zero'">{{ number(item.totals.overdue_amount) }}</span>
            </template>
            <template #[`item.totals.due_soon_amount`]="{ item }"><span :class="{ 'debt-zero': !item.totals.due_soon_amount }">{{ number(item.totals.due_soon_amount) }}</span></template>
            <template #[`item.oldest_due_date`]="{ item }">
              <div v-if="item.oldest_due_date" class="debt-oldest">
                <div>{{ $t('debt_days_overdue', { days: daysLate(item) }) }}</div>
                <div class="text-caption text-medium-emphasis">{{ date(item.oldest_due_date) }}</div>
              </div>
              <span v-else class="debt-zero">–</span>
            </template>
            <template #[`item.actions`]="{ item }">
              <v-btn
                icon="mdi-chevron-right"
                variant="text"
                size="small"
                :title="$t('debt_open_customer')"
                :aria-label="`${$t('debt_open_customer')} ${item.name || item.code}`"
                @click.stop="selected = item"
              />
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
      <v-card v-else-if="!error && !running" class="empty-state">
        <v-icon size="32" class="text-medium-emphasis">mdi-file-chart-outline</v-icon>
        <h2 class="text-subtitle-1 font-weight-bold">{{ $t('debt_empty_title') }}</h2>
        <p class="text-body-2 text-medium-emphasis mb-0">{{ $t('debt_empty_hint') }}</p>
      </v-card>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref, useTemplateRef, watch, type ComponentPublicInstance } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { useAuthStore } from '../../stores/auth'
import type { Job } from '../../stores/jobs'
import {
  customerDebtAmount,
  customerDebtDate,
  customerDebtDaysBetween,
  customerDebtNumber,
  customerDebtOf,
  customerDebtParts,
  customerDebtTimeZone,
  type CustomerDebtCustomer,
  type CustomerDebtFilter,
  type CustomerDebtPart,
  type CustomerDebtSnapshot,
} from '../../utils/customer-debt'
import { formatJobSchedule } from '../../utils/job-schedule'
import CustomerDebtBar from './CustomerDebtBar.vue'
import CustomerDebtCustomerDialog from './CustomerDebtCustomerDialog.vue'
import './debt.css'
import { vAsciiReveal } from '../../utils/asciiReveal'

const props = defineProps<{ job: Job; tenantId: string }>()
const { t, locale } = useI18n()
const authStore = useAuthStore()
const canRead = computed(() => authStore.canView('crm') && authStore.canView('jobs'))
const canEdit = computed(() => canRead.value && authStore.canEdit('jobs'))
const base = computed(() => `/tenants/${props.tenantId}/jobs/${props.job.id}/customer-debt`)
const snapshot = ref<CustomerDebtSnapshot | null>(null)
const selected = ref<CustomerDebtCustomer | null>(null)
const search = ref<string | null>('')
const filter = ref<CustomerDebtFilter>('all')
const hovered = ref<CustomerDebtPart | ''>('')
const list = useTemplateRef<ComponentPublicInstance>('list')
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
const plainSchedule = /^\d{1,2}\s+\d{1,2}\s+(?:\d{1,2}\s+\*\s+\*|\*\s+\*\s+(?:\*|1-5|0-6|[0-6](?:,[0-6])*))$/
const scheduleText = computed(() => {
  if (props.job.schedule_type === 'manual') return t('schedule_manual')
  // The readable schedule is written in Vietnamese only, and only plain daily, weekly and monthly times read correctly.
  const cron = props.job.schedule_cron
  return locale.value === 'vi' && plainSchedule.test(cron.trim()) ? formatJobSchedule(props.job.schedule_type, cron) : cron
})
let poll: ReturnType<typeof setTimeout> | undefined
const request = new AbortController()

const tiles = computed(() => {
  const totals = report.value?.totals
  if (!totals) return []
  const owing = report.value?.customers?.filter(item => item.totals.total_outstanding > 0).length ?? 0
  const late = totals.overdue_amount > 0
  return [
    { label: t('debt_total'), value: amount(totals.total_outstanding), hint: t('debt_open_items_of', { count: totals.open_items, customers: owing }), icon: 'mdi-wallet-outline', color: 'primary' },
    { label: t('debt_due'), value: amount(totals.due_amount), hint: t('debt_share_of_total', { share: share(totals.due_amount) }), icon: 'mdi-calendar-check-outline', color: 'warning' },
    { label: t('debt_overdue'), value: amount(totals.overdue_amount), hint: t('debt_overdue_items', { count: totals.overdue_items }), icon: late ? 'mdi-alert-circle-outline' : 'mdi-check-circle-outline', color: late ? 'error' : 'success', late },
    { label: t('debt_credit'), value: amount(totals.credit_amount), hint: t('debt_credit_hint'), icon: 'mdi-cash-refund', color: 'info' },
  ]
})
const parts = computed(() => {
  const totals = report.value?.totals
  if (!totals) return []
  return customerDebtParts.map(({ key, label }) => ({ key, label: t(label, { days: soonDays.value }), amount: customerDebtOf(totals, key) }))
})
const activePart = computed(() => parts.value.find(part => part.key === filter.value)?.key ?? '')
const shownPart = computed(() => hovered.value || activePart.value)
/** How long the oldest debt is late: shown, and what its column sorts by. */
const daysLate = (item: CustomerDebtCustomer) => item.oldest_due_date && report.value ? customerDebtDaysBetween(item.oldest_due_date, report.value.as_of) : 0
const headers = computed(() => [
  { title: t('debt_customer'), key: 'name', cellProps: { class: 'debt-cell-name' } },
  { title: t('debt_breakdown_short'), key: 'breakdown', sortable: false, cellProps: { class: 'debt-cell-bar' }, headerProps: { class: 'debt-cell-bar' } },
  { title: t('debt_total'), key: 'totals.total_outstanding', align: 'end', cellProps: { class: 'debt-cell-total' } },
  { title: t('debt_due'), key: 'totals.due_amount', align: 'end', cellProps: { 'data-label': t('debt_due') } },
  { title: t('debt_overdue'), key: 'totals.overdue_amount', align: 'end', cellProps: { 'data-label': t('debt_overdue') } },
  { title: t('debt_soon', { days: soonDays.value }), key: 'totals.due_soon_amount', align: 'end', cellProps: { 'data-label': t('debt_soon', { days: soonDays.value }) } },
  { title: t('debt_oldest_due'), key: 'oldest_due_date', value: daysLate, align: 'end', cellProps: { 'data-label': t('debt_oldest_due') } },
  { title: '', key: 'actions', sortable: false, align: 'end', cellProps: { class: 'debt-cell-open' } },
] as const)
const owes = (item: CustomerDebtCustomer, key: CustomerDebtFilter) => key === 'all' || customerDebtOf(item.totals, key) > 0
const filters = computed(() => {
  const all = report.value?.customers ?? []
  const days = soonDays.value
  const items: { value: CustomerDebtFilter; title: string }[] = [
    { value: 'all', title: t('debt_filter_all') },
    { value: 'overdue_amount', title: t('debt_overdue') },
    { value: 'due_today_amount', title: t('debt_today') },
    { value: 'due_soon_amount', title: t('debt_soon', { days }) },
    { value: 'unknown_due_amount', title: t('debt_unknown') },
    { value: 'credit_amount', title: t('debt_credit') },
  ]
  // A group picked in the breakdown joins the row, so what filters the list is always named beside it.
  const picked = parts.value.find(part => part.key === filter.value)
  if (picked && !items.some(item => item.value === picked.key)) items.push({ value: picked.key, title: picked.label })
  return items.map(item => ({ ...item, count: all.filter(customer => owes(customer, item.value)).length }))
})
const customers = computed(() => {
  const query = (search.value ?? '').trim().toLocaleLowerCase(locale.value)
  return (report.value?.customers ?? []).filter(item =>
    owes(item, filter.value) && `${item.code} ${item.name}`.toLocaleLowerCase(locale.value).includes(query),
  )
})
const listSum = computed(() => {
  const key = filter.value === 'all' ? 'total_outstanding' : filter.value
  const sum = customers.value.reduce((total, item) => total + (key === 'total_outstanding' ? item.totals.total_outstanding : customerDebtOf(item.totals, key)), 0)
  return `${t('debt_list_sum', { count: customers.value.length, amount: amount(sum) })}. ${t('debt_unit', { currency: report.value?.currency ?? 'VND' })}.`
})
const shareFormat = computed(() => new Intl.NumberFormat(locale.value, { style: 'percent', maximumFractionDigits: 1 }))
const share = (value: number) => {
  const total = report.value?.totals.total_outstanding ?? 0
  return shareFormat.value.format(total > 0 ? value / total : 0)
}
const number = (value: number) => customerDebtNumber(value, locale.value)
const amount = (value: number) => customerDebtAmount(value, report.value?.currency || 'VND', locale.value)
const date = (value: string) => customerDebtDate(value, locale.value)
const time = (value: string) => new Intl.DateTimeFormat(locale.value, { day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit', timeZone: customerDebtTimeZone }).format(new Date(value))

/** Picking a group again gives the whole list back. */
function pickPart(key: CustomerDebtPart) {
  filter.value = filter.value === key ? 'all' : key
  const card = list.value?.$el as HTMLElement | undefined
  // On a small screen the list is far below: go there, or the press seems to do nothing.
  if (filter.value !== 'all' && card && card.getBoundingClientRect().top > window.innerHeight * 0.75) {
    card.scrollIntoView({ block: 'start', behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' })
  }
}

function openRow(_event: Event, { item }: { item: CustomerDebtCustomer }) {
  // Somebody marking a code to copy it is not opening the customer.
  if (!window.getSelection()?.toString()) selected.value = item
}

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
/* Header, info grid and scorecards are those of the other job pages (ReconciliationSendJob, RecommendationJob). */
/* Sized by the page, not the window: the docked chat panel takes room from it. */
.debt-job { container: debt-job / inline-size; min-width: 0; max-width: 100%; }
.job-header { display: flex; justify-content: space-between; align-items: center; gap: 12px; flex-wrap: wrap; }
.job-header h1 { overflow-wrap: anywhere; }
.min-width-0 { min-width: 0; }
.debt-job :is(h2, p) { margin-block-start: 0; }
.debt-job h2 { margin-block-end: 0; }
.info-grid, .scorecards { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 16px; }
.scorecards { margin-block-start: 0; }
.scorecards { margin-block-end: 16px; }
.info-grid dd { margin: 0; }
.info-label { margin-bottom: 4px; color: rgba(var(--v-theme-on-surface), 0.6); font-size: 0.75rem; }
.stat-content { display: flex; align-items: center; justify-content: space-between; gap: 12px; }
.stat-content .info-label { margin: 0; font-size: 0.875rem; }
.stat-value { font-size: 1.375rem; font-weight: 700; line-height: 1.3; white-space: nowrap; }
.error-text { white-space: pre-wrap; overflow-wrap: anywhere; }
.empty-state { display: flex; flex-direction: column; align-items: center; gap: 8px; padding: 32px 16px; text-align: center; }

/* ---------- Breakdown ---------- */
.debt-breakdown, .debt-list { container-type: inline-size; }
.debt-groups { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 4px; }
.debt-group {
  display: grid;
  align-content: start;
  gap: 2px;
  min-width: 0;
  padding: 10px 12px;
  border: 1px solid transparent;
  border-radius: 10px;
  background: transparent;
  color: inherit;
  font: inherit;
  text-align: start;
  cursor: pointer;
  transition: background-color 0.15s ease;
}
.debt-group:hover { background: var(--cqa-tint); }
.debt-group[aria-pressed='true'] { border-color: var(--part); background: var(--cqa-tint); }
.debt-group:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.debt-group:disabled { cursor: default; background: transparent; opacity: 0.55; }
.debt-group-name { display: flex; align-items: center; gap: 8px; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.35; }
.debt-swatch { flex: none; width: 10px; height: 10px; border-radius: 3px; }
.debt-group-amount { font-size: 1rem; font-weight: 600; font-variant-numeric: tabular-nums; }
.debt-group-share { color: var(--cqa-muted); font-size: 0.75rem; font-variant-numeric: tabular-nums; }
.debt-note { display: flex; gap: 6px; }

/* ---------- Customers ---------- */
.debt-list { scroll-margin-top: 80px; }
.debt-list-name { flex: 1 1 280px; min-width: 0; }
.debt-search { flex: 0 1 300px; min-width: 220px; }
.debt-chip-count { opacity: 0.7; font-variant-numeric: tabular-nums; }
.debt-zero { color: var(--cqa-muted); }
.debt-table { font-variant-numeric: tabular-nums; }
.debt-table :deep(thead th) { background: var(--cqa-tint) !important; color: var(--cqa-muted); font-size: 0.75rem !important; font-weight: 600 !important; }
.debt-table :deep(:is(th, td)) { padding-inline: 10px !important; }
.debt-table :deep(:is(th, td):first-child) { padding-inline-start: 16px !important; }
.debt-table :deep(tbody tr:not(.v-data-table-rows-no-data)) { cursor: pointer; }
.debt-table :deep(tbody tr:hover > td) { background: var(--cqa-tint); }
.debt-table :deep(td:not(.debt-cell-name)) { white-space: nowrap; }
.debt-table :deep(.debt-cell-bar) { width: 15%; min-width: 110px; }

@container (max-width: 900px) {
  .debt-table :deep(.debt-cell-bar) { display: none; }
}
@container (max-width: 640px) {
  /* Name, amount and share on one line each: the whole split fits one screen. */
  .debt-groups { grid-template-columns: minmax(0, 1fr); gap: 0; margin-inline: -8px; }
  .debt-group { grid-template-columns: minmax(0, 1fr) auto 3.5em; align-items: center; gap: 8px; padding: 9px 8px; }
  .debt-group-amount { font-size: 0.875rem; }
  .debt-group-share { text-align: end; }
  .debt-search { flex: 1 1 100%; }

  /* A customer is a small block: name and total, the split, then the late part. */
  .debt-table :deep(thead) { display: none; }
  .debt-table :deep(:is(table, tbody)) { display: block; }
  .debt-table :deep(tbody tr:not(.v-data-table-rows-no-data)) {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto 40px;
    column-gap: 8px;
    padding: 10px 4px 10px 16px;
    border-bottom: 1px solid var(--cqa-line);
  }
  .debt-table :deep(tbody tr:not(.v-data-table-rows-no-data) > td) { height: auto !important; padding: 0 !important; border: 0 !important; background: transparent; }
  .debt-table :deep(td.debt-cell-name) { grid-area: 1 / 1; }
  .debt-table :deep(td.debt-cell-name > div) { padding: 0 !important; }
  .debt-table :deep(td.debt-cell-total) { grid-area: 1 / 2; }
  .debt-table :deep(td.debt-cell-open) { grid-area: 1 / 3 / 6; align-self: center; }
  .debt-table :deep(tbody tr > td.debt-cell-bar:not([data-label])) { display: block; grid-area: 2 / 1 / auto / 3; width: auto; padding-block: 8px !important; }
  .debt-table :deep(td[data-label]) { display: flex; grid-column: 1 / 3; align-items: baseline; justify-content: space-between; gap: 12px; font-size: 0.8125rem; line-height: 1.7; }
  .debt-table :deep(td[data-label])::before { color: var(--cqa-muted); content: attr(data-label); }
  .debt-table :deep(td[data-label]:has(> :is(.debt-zero, .debt-same))) { display: none; }
  .debt-oldest { display: flex; align-items: baseline; gap: 8px; }
}
@container debt-job (max-width: 980px) { .info-grid, .scorecards { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
@container debt-job (max-width: 560px) {
  .info-grid, .scorecards { gap: 12px; }
  .scorecards > .v-card { padding: 12px !important; }
  .stat-value { font-size: clamp(0.8125rem, 4.1cqi, 1.0625rem); }
  .stat-content .v-icon { display: none; }
  .job-header h1 { font-size: 20px !important; }
}
@media (prefers-reduced-motion: reduce) { .debt-group { transition: none; } }
</style>
