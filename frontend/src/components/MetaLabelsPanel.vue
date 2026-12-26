<template>
  <section class="meta-labels-panel">
    <ClassificationDrawer
      :model-value="Boolean(drawerOpen)"
      :tenant-id="tenantId"
      :source="source"
      :channel-id="channelId"
      :data="data"
      :pages="pages"
      :parent-loading="loading"
      :can-edit-settings="canEditSettings"
      :can-edit-tokens="canEditTokens"
      :can-sync="canSync"
      :return-focus-el="returnFocusEl"
      @update:model-value="setDrawerOpen"
      @saved="handleDrawerSaved"
      @apply-view="handleApplyView"
      @synced="handleDrawerSynced"
      @refreshed="handleDrawerRefreshed"
      @catalog-refreshed="handleCatalogRefreshed"
      @notify="showSnack"
    />

    <v-alert v-if="errorMessage" type="error" variant="tonal" closable @click:close="errorMessage = ''">
      {{ errorMessage }}
    </v-alert>

    <v-alert v-if="!pages.length && !loading" type="info" variant="tonal">
      {{ st('quality_meta_no_pages') }}
    </v-alert>

    <v-alert v-else-if="isPancake && !channelId && !loading" type="info" variant="tonal" density="compact">
      <div class="d-flex align-center justify-space-between flex-wrap ga-2">
        <span>{{ t('quality_pancake_pick_page') }}</span>
        <v-btn size="small" variant="outlined" @click="setDrawerOpen(true)">
          {{ t('quality_drawer_open_btn') }}
        </v-btn>
      </div>
    </v-alert>

    <v-card v-else-if="loading && !data" class="cqa-floating sq-card">
      <QualityFigures :skeleton="4" />
      <v-skeleton-loader type="table" />
    </v-card>

    <template v-if="data && !(isPancake && !channelId)">
      <div class="labels-scope">
        <h2>
          <v-icon size="18" aria-hidden="true">mdi-tag-outline</v-icon>
          <span>{{ t('quality_dashboard_scope_meta', { source: sourceDisplayName, page: activePageTitle }) }}</span>
        </h2>
        <span v-if="data.generated_at">
          {{ st('quality_meta_updated', { date: formatDateTime(data.generated_at), seconds: refreshSeconds }) }}
        </span>
        <span v-if="isPancake && pancakeNotice" class="labels-scope__notice" :class="pancakeNotice.type === 'warning' ? 'cqa-state is-warning font-weight-medium' : ''">
          {{ pancakeNotice.text }}
        </span>
      </div>

      <WarningBatch :warnings="labelWarnings">
        <template #action="{ warning }">
          <v-btn v-if="warning.id === 'unclassified'" size="small" variant="outlined" @click="statusFilter = 'unclassified'">{{ st('quality_meta_view_unclassified') }}</v-btn>
        </template>
      </WarningBatch>

      <v-alert v-if="data?.sync.status === 'syncing'" type="info" variant="tonal">
        {{ st('quality_meta_syncing_description') }}
      </v-alert>

      <!-- Said on the card below as soon as there are counts to put on it. -->
      <v-alert v-if="intakeText && !data.counts" type="success" variant="tonal" density="compact">{{ intakeText }}</v-alert>

      <v-progress-linear v-if="loading && !data.counts" indeterminate color="primary" />

      <v-card v-if="data?.counts" class="cqa-floating sq-card">
        <v-progress-linear v-if="loading" class="sq-busy" indeterminate color="primary" height="2" />
        <QualityFigures :items="figures" />

        <div class="labels-groups" role="group" :aria-label="st('quality_meta_group_counts')">
          <button
            v-for="group in groups"
            :key="group.value"
            type="button"
            class="cqa-pill labels-group"
            :class="{ 'is-quiet': group.color === 'grey' }"
            :style="{ '--tone': toneOf(group.color) }"
            :aria-pressed="statusFilter === group.value"
            @click="statusFilter = group.value"
          >
            {{ group.label }} <strong>{{ formatNumber(group.count) }}</strong>
          </button>
        </div>

        <p v-if="intakeText" class="labels-intake cqa-state is-success">
          <v-icon size="18" aria-hidden="true">mdi-check-circle-outline</v-icon>
          <span>{{ intakeText }}</span>
        </p>

        <div class="sq-head labels-head">
          <div class="sq-head__name meta-conversations-title">
            <span class="sq-icon" aria-hidden="true"><v-icon size="20" color="primary" icon="mdi-message-text-outline" /></span>
            <div class="sq-head__words">
              <h3 class="sq-head__title">{{ st('quality_meta_conversations') }}</h3>
              <p>{{ totalDescription(data.counts.total) }}</p>
            </div>
          </div>
          <div class="sq-head__tools">
            <v-select
              v-model="statusFilter"
              :items="statusOptions"
              item-title="title"
              item-value="value"
              :label="st('quality_meta_status')"
              density="compact"
              variant="outlined"
              hide-details
            />
            <v-text-field
              v-model="search"
              :label="st('quality_meta_search')"
              prepend-inner-icon="mdi-magnify"
              clearable
              density="compact"
              variant="outlined"
              hide-details
            />
          </div>
        </div>
        <v-data-table
          :headers="headers"
          :items="filteredRows"
          item-value="conversation_id"
          :items-per-page="20"
          :no-data-text="st('quality_meta_no_rows')"
          class="sq-table labels-table"
          :class="{ 'sq-table--pinned': canViewMessages }"
          hover
        >
          <template #no-data>
            <div class="cqa-empty"><v-icon size="36" aria-hidden="true">mdi-tag-outline</v-icon><span>{{ st('quality_meta_no_rows') }}</span></div>
          </template>
          <template #item.customer_name="{ item }">
            <div class="d-flex align-center ga-2 flex-nowrap">
              <span class="font-weight-medium text-no-wrap">{{ item.customer_name || st('quality_meta_unnamed_customer') }}</span>
            </div>
          </template>
          <template #item.channel_name="{ item }">
            <ChannelLabel :channel-id="item.channel_id" channel-type="facebook" :name="item.channel_name" />
          </template>
          <template #item.customer_error="{ item }">
            <v-tooltip v-if="item.error" :text="item.error" location="top">
              <template #activator="{ props }">
                <v-icon v-bind="props" icon="mdi-close-circle-outline" color="error" size="18" tabindex="0" :aria-label="item.error" />
              </template>
            </v-tooltip>
          </template>
          <template #item.classification="{ item }">
            <TonePill :color="classificationColor(item.classification)">{{ classificationLabel(item.classification) }}</TonePill>
          </template>
          <template #item.labels="{ item }">
            <div v-if="item.intake_labels.length || item.tracking_labels.length" class="labels-cell">
              <div v-if="item.intake_labels.length" class="labels-cell__group">
                <span class="labels-cell__kind">{{ st('quality_meta_default_labels') }}</span>
                <TonePill v-for="label in item.intake_labels" :key="`intake-${label.id}`" icon="mdi-lock-outline" color="grey">
                  {{ label.page_label_name }}
                </TonePill>
              </div>
              <div v-if="item.tracking_labels.length" class="labels-cell__group">
                <span class="labels-cell__kind">{{ st('quality_meta_current_labels') }}</span>
                <TonePill v-for="label in item.tracking_labels" :key="`tracking-${label.id}`" color="primary">
                  {{ label.page_label_name }}
                </TonePill>
              </div>
            </div>
            <v-tooltip v-else-if="!item.intake_captured && item.intake_error" :text="item.intake_error" location="top">
              <template #activator="{ props }">
                <span v-bind="props" class="text-medium-emphasis" tabindex="0">
                  {{ item.intake_error.startsWith('Meta không cho đọc nhãn') ? st('quality_meta_labels_unavailable') : st('quality_meta_labels_error') }}
                </span>
              </template>
            </v-tooltip>
            <span v-else class="text-medium-emphasis">
              {{ item.intake_captured ? st('quality_meta_captured_no_labels') : (item.intake_error || (item.classification === 'unknown' ? st('quality_meta_pending_backfill') : st('quality_meta_no_labels'))) }}
            </span>
          </template>
          <template #item.checked_at="{ item }">
            <span>{{ item.checked_at ? formatDateTime(item.checked_at) : st('quality_meta_not_checked') }}</span>
          </template>
          <template #item.actions="{ item }">
            <v-btn v-if="canViewMessages" size="small" variant="text" color="primary" :to="messageLink(item)">{{ st('quality_meta_open_conversation') }}</v-btn>
          </template>
        </v-data-table>
      </v-card>
    </template>

    <v-snackbar v-model="snackbar" :color="snackColor" timeout="3500">{{ snackText }}</v-snackbar>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import ClassificationDrawer from './ClassificationDrawer.vue'
import ChannelLabel from './channels/ChannelLabel.vue'
import WarningBatch from './WarningBatch.vue'
import QualityFigures, { type QualityFigure } from './service-quality/QualityFigures.vue'
import TonePill from './service-quality/TonePill.vue'
import { toneOf } from './service-quality/tones'
import './service-quality/quality.css'
import { useAuthStore } from '../stores/auth'
import type {
  ClassificationRow,
  LabelClassification,
  LabelPage,
  LabelSource,
  LabelSyncStatus,
  LabelsReport,
  MetaLabel,
} from '../utils/meta-labels'
import {
  classifiedCount,
  readChosenLabelSource,
  rememberChosenLabelSource,
} from '../utils/meta-labels'

const props = withDefaults(defineProps<{
  drawerOpen?: boolean
  returnFocusEl?: HTMLElement | null
}>(), {
  drawerOpen: false,
  returnFocusEl: null,
})

const emit = defineEmits<{
  'update:drawerOpen': [value: boolean]
  'source-change': [source: LabelSource]
  /** Something here needs a look: the page may show it where people are. */
  attention: [value: boolean]
}>()

const { t, te, locale } = useI18n()
const formatLocale = computed(() => locale.value === 'en' ? 'en-US' : 'vi-VN')
const route = useRoute()
const authStore = useAuthStore()
const tenantId = computed(() => route.params.tenantId as string)
const canEditSettings = computed(() => authStore.canEdit('settings'))
const canEditTokens = computed(() => authStore.tenantPerms?.role === 'owner')
const canViewMessages = computed(() => authStore.canView('messages'))
const canSync = computed(() => authStore.canEdit('service_quality'))

const source = ref<LabelSource>(readChosenLabelSource(tenantId.value) ?? 'meta')
const isPancake = computed(() => source.value === 'pancake')
const apiBase = computed(() => isPancake.value ? 'pancake-labels' : 'messenger-labels')
const sourceDisplayName = computed(() => isPancake.value ? 'Pancake' : 'Meta')

// Pancake reuses every Meta text unless a quality_pancake_* override exists.
function st(key: string, values?: Record<string, unknown>) {
  const override = key.replace('quality_meta_', 'quality_pancake_')
  const chosen = isPancake.value && te(override) ? override : key
  return values ? t(chosen, values) : t(chosen)
}

const pages = ref<LabelPage[]>([])
const channelId = ref('')
const data = ref<LabelsReport | null>(null)
const loading = ref(false)
const errorMessage = ref('')
const statusFilter = ref('all')
const search = ref('')
const snackbar = ref(false)
const snackText = ref('')
const snackColor = ref('success')
let refreshTimer: number | undefined
let intakeTimer: number | undefined
let activeController: AbortController | null = null
let requestSequence = 0
let disposed = false
let suppressWatchReload = false

function clearIntakeTimer() {
  if (intakeTimer) {
    window.clearTimeout(intakeTimer)
    intakeTimer = undefined
  }
}

function setDrawerOpen(value: boolean) {
  emit('update:drawerOpen', value)
}

const isAllPages = computed(() => channelId.value === '')
const activePageTitle = computed(() => {
  if (!channelId.value) return t('quality_meta_all_pages')
  const match = pages.value.find(page => page.id === channelId.value)
  return match ? `${match.name}${match.is_active ? '' : t('quality_meta_inactive_suffix')}` : t('quality_meta_all_pages')
})
const refreshSeconds = computed(() => data.value?.sync.status === 'syncing' ? 5 : 60)

const labelWarnings = computed(() => {
  const report = data.value
  if (!report || !channelId.value) return []
  const warnings: { id: string; title: string; detail: string }[] = []
  if (!report.enabled) {
    warnings.push({ id: 'disabled', title: t('quality_meta_disabled_title'), detail: st('quality_meta_disabled_detail') })
  } else if (report.sync.status === 'error' || report.sync.status === 'partial') {
    warnings.push({ id: 'sync', title: syncStatusLabel(report.sync.status), detail: `${report.sync.error || st('quality_meta_sync_partial_detail')} ${t('quality_meta_stale_detail', { minutes: formatNumber(report.freshness_minutes) })}` })
  }
  if (report.intake?.total > 0 && report.intake.captured !== report.intake.total) {
    warnings.push({ id: 'intake', title: t('quality_meta_intake_title'), detail: `${intakeSummary(report.intake)}${report.intake.failed ? ` ${t('quality_meta_intake_failed', { count: formatNumber(report.intake.failed), error: report.intake.error })}` : ''}` })
  }
  if (report.counts?.unclassified) {
    warnings.push({ id: 'unclassified', title: t('quality_meta_unclassified_title', { count: formatNumber(report.counts.unclassified) }), detail: st('quality_meta_unclassified_detail') })
  }
  return warnings
})

const kpis = computed(() => {
  const counts = data.value?.counts || null
  return [
    { label: t('quality_meta_unclassified'), value: counts?.unclassified || 0, hint: t('quality_meta_unclassified_hint'), icon: 'mdi-label-off-outline', color: 'warning' },
    { label: t('quality_meta_classified'), value: classifiedCount(counts), hint: t('quality_meta_classified_hint', { qualified: formatNumber(counts?.qualified || 0), unqualified: formatNumber(counts?.unqualified || 0), potential: formatNumber(counts?.potential || 0) }), icon: 'mdi-check-circle-outline', color: 'success' },
    { label: t('quality_meta_unknown'), value: counts?.unknown || 0, hint: t('quality_meta_unknown_hint'), icon: 'mdi-help-circle-outline', color: 'grey' },
    { label: t('quality_meta_conflict'), value: counts?.conflict || 0, hint: t('quality_meta_conflict_hint'), icon: 'mdi-label-multiple-outline', color: 'error' },
  ]
})

const figures = computed<QualityFigure[]>(() => kpis.value.map(kpi => ({ ...kpi, value: formatNumber(kpi.value) })))

/** Said once every conversation has the labels it came in with; until then it is one of the warnings. */
const intakeText = computed(() => {
  const intake = data.value?.intake
  if (!intake || intake.total <= 0 || intake.captured !== intake.total) return ''
  return [
    intakeSummary(intake),
    intake.failed ? st('quality_meta_intake_failed', { count: formatNumber(intake.failed), error: intake.error }) : '',
  ].filter(Boolean).join(' ')
})

/** The three groups of labels: a press shows only the conversations of one. */
const groups = computed(() => (['qualified', 'unqualified', 'potential'] as const).map(value => ({
  value, label: st(`quality_meta_${value}`), count: data.value?.counts?.[value] ?? 0, color: classificationColor(value),
})))

const statusOptions = computed(() => [
  { title: t('quality_meta_all_statuses'), value: 'all' },
  { title: t('quality_meta_unclassified'), value: 'unclassified' },
  { title: t('quality_meta_qualified'), value: 'qualified' },
  { title: t('quality_meta_unqualified'), value: 'unqualified' },
  { title: t('quality_meta_potential'), value: 'potential' },
  { title: t('quality_meta_conflict'), value: 'conflict' },
  { title: t('quality_meta_unknown'), value: 'unknown' },
])

const headers = computed(() => [
  { title: t('quality_meta_customer'), key: 'customer_name', sortable: true },
  ...(isAllPages.value ? [{ title: t('quality_meta_page'), key: 'channel_name', sortable: true }] : []),
  { title: '', key: 'customer_error', width: '42px', sortable: false },
  { title: t('quality_meta_classification'), key: 'classification', sortable: true },
  { title: st('quality_meta_meta_labels'), key: 'labels', sortable: false },
  { title: t('quality_meta_checked_at'), key: 'checked_at', sortable: true },
  ...(canViewMessages.value ? [{ title: '', key: 'actions', sortable: false, align: 'end' as const }] : []),
])

const filteredRows = computed(() => {
  const term = (search.value || '').trim().toLocaleLowerCase(formatLocale.value)
  return (data.value?.rows || []).filter(row => {
    if (statusFilter.value !== 'all' && row.classification !== statusFilter.value) return false
    if (!term) return true
    const labels = [...row.intake_labels, ...row.tracking_labels].map(label => label.page_label_name).join(' ')
    return `${row.customer_name} ${labels}`.toLocaleLowerCase(formatLocale.value).includes(term)
  })
})

const socketStatusText = computed(() => {
  const connection = data.value?.connection
  if (!connection) return ''
  if (!connection.socket_enabled) return t('quality_pancake_socket_off')
  if (!connection.has_user_token) return t('quality_pancake_socket_no_token')
  const status = connection.socket_status
  if (status === 'connected') {
    return t('quality_pancake_socket_connected', { date: connection.socket_event_at ? formatDateTime(connection.socket_event_at) : '—' })
  }
  if (status === 'error' || status === 'disconnected') return connection.socket_error || t('quality_pancake_socket_disconnected')
  return t('quality_pancake_socket_waiting')
})

const pancakeNotice = computed<{ type: 'info' | 'warning'; text: string } | null>(() => {
  const report = data.value
  if (!isPancake.value) return null
  if (!channelId.value) return { type: 'info', text: t('quality_pancake_pick_page') }
  if (!report) return null
  if (report.meta_enabled) return { type: 'warning', text: t('quality_pancake_meta_enabled') }
  const parts = [socketStatusText.value]
  if (report.reconciled_at) parts.push(t('quality_pancake_reconciled', { date: formatDateTime(report.reconciled_at) }))
  if (report.unmatched) parts.push(t('quality_pancake_unmatched', { count: formatNumber(report.unmatched) }))
  const warn = report.connection?.socket_status === 'error' || !report.has_page_token
  return { type: warn ? 'warning' : 'info', text: parts.filter(Boolean).join(' · ') }
})

watch(
  () => Boolean(errorMessage.value || labelWarnings.value.length || pancakeNotice.value?.type === 'warning'),
  value => emit('attention', value),
  { immediate: true },
)

function scheduleRefresh() {
  if (disposed) return
  if (refreshTimer) window.clearTimeout(refreshTimer)
  refreshTimer = window.setTimeout(() => loadData(false), refreshSeconds.value * 1000)
}

// Opens the member's own choice for this tab, otherwise the source the company
// enabled. A choice made while the default is loading wins.
async function openInitialSource() {
  const tenant = tenantId.value
  let initial = readChosenLabelSource(tenant)
  if (!initial) {
    const sequence = ++requestSequence
    loading.value = true
    try {
      const { data: response } = await api.get<{ default_source?: LabelSource }>(`/tenants/${tenant}/label-source`)
      initial = response.default_source === 'pancake' ? 'pancake' : 'meta'
    } catch {
      initial = 'meta'
    }
    if (disposed || sequence !== requestSequence) return
  }
  suppressWatchReload = true
  try {
    source.value = initial
  } finally {
    suppressWatchReload = false
  }
  // The watcher stays silent when the source did not change.
  emit('source-change', initial)
  await loadData(true)
}

async function loadData(force = false) {
  if (loading.value && !force) return
  if (force) activeController?.abort()
  const controller = new AbortController()
  activeController = controller
  const sequence = ++requestSequence
  loading.value = true
  errorMessage.value = ''
  try {
    const { data: response } = await api.get<LabelsReport>(`/tenants/${tenantId.value}/${apiBase.value}`, {
      params: { channel_id: channelId.value || undefined },
      signal: controller.signal,
    })
    if (disposed || sequence !== requestSequence) return
    pages.value = response.pages || []
    if (channelId.value && !pages.value.some(page => page.id === channelId.value)) {
      channelId.value = pages.value[0]?.id || ''
      data.value = null
      return
    }
    data.value = response
  } catch (error: any) {
    if (disposed || error?.code === 'ERR_CANCELED' || sequence !== requestSequence) return
    data.value = null
    if (Array.isArray(error?.response?.data?.pages)) pages.value = error.response.data.pages
    if (error?.response?.status === 422 && error?.response?.data?.report?.channel_id === channelId.value) {
      data.value = error.response.data.report
    }
    errorMessage.value = error?.response?.data?.error || t('quality_meta_load_error')
  } finally {
    if (sequence === requestSequence) {
      loading.value = false
      scheduleRefresh()
    }
  }
}

function applySelectionAndReload(nextSource: LabelSource, nextChannelId: string) {
  clearIntakeTimer()
  suppressWatchReload = true
  try {
    if (source.value !== nextSource) {
      source.value = nextSource
      rememberChosenLabelSource(tenantId.value, nextSource)
    }
    channelId.value = nextChannelId
    statusFilter.value = 'all'
    search.value = ''
    data.value = null
  } finally {
    suppressWatchReload = false
  }
  requestSequence++
  activeController?.abort()
  void loadData(true)
}

function handleDrawerSaved(payload: { source: LabelSource; channelId: string; report: LabelsReport | null }) {
  applySelectionAndReload(payload.source, payload.channelId)
}

function handleApplyView(payload: { source: LabelSource; channelId: string }) {
  applySelectionAndReload(payload.source, payload.channelId)
}

function handleDrawerSynced(payload: { source: LabelSource; channelId: string; status: string }) {
  if (payload.source !== source.value || payload.channelId !== channelId.value) return
  if (data.value && payload.status === 'syncing') {
    data.value.sync.status = 'syncing'
    data.value.counts = null
    data.value.rows = []
  }
  clearIntakeTimer()
  if (payload.status === 'capturing_intake') {
    intakeTimer = window.setTimeout(() => {
      intakeTimer = undefined
      if (!disposed) void loadData(true)
    }, 3000)
  }
  scheduleRefresh()
}

function handleDrawerRefreshed(payload: { source: LabelSource; channelId: string; report: LabelsReport }) {
  if (payload.source !== source.value || payload.channelId !== channelId.value) return
  data.value = payload.report
  if (payload.report.pages?.length) pages.value = payload.report.pages
  scheduleRefresh()
}

function handleCatalogRefreshed(payload: { source: LabelSource; channelId: string; catalog: MetaLabel[]; catalogSyncedAt: string | null }) {
  if (payload.source !== source.value || payload.channelId !== channelId.value || !data.value) return
  data.value = {
    ...data.value,
    catalog: [...payload.catalog],
    catalog_synced_at: payload.catalogSyncedAt,
  }
}

function messageLink(row: ClassificationRow) {
  return { name: 'messages', params: { tenantId: tenantId.value }, query: { conv: row.conversation_id, channel_id: row.channel_id } }
}

function totalDescription(total: number) {
  return t(isAllPages.value ? 'quality_meta_total_description_all' : 'quality_meta_total_description', { total: formatNumber(total) })
}

function classificationLabel(status: LabelClassification) {
  return ({
    unclassified: t('quality_meta_unclassified'),
    qualified: t('quality_meta_qualified'),
    unqualified: t('quality_meta_unqualified'),
    potential: t('quality_meta_potential'),
    conflict: t('quality_meta_conflict'),
    unknown: t('quality_meta_unknown'),
  } as Record<LabelClassification, string>)[status]
}

function classificationColor(status: LabelClassification) {
  return ({ unclassified: 'warning', qualified: 'success', unqualified: 'grey', potential: 'primary', conflict: 'error', unknown: 'grey' } as Record<LabelClassification, string>)[status]
}

function syncStatusLabel(status: LabelSyncStatus) {
  return ({ never: t('quality_meta_sync_never'), syncing: t('quality_meta_sync_running'), success: t('quality_meta_sync_success'), partial: t('quality_meta_sync_partial'), error: t('quality_meta_sync_failed') } as Record<LabelSyncStatus, string>)[status]
}

function formatNumber(value: number) {
  return value.toLocaleString(formatLocale.value)
}

function intakeSummary(intake: LabelsReport['intake']) {
  return t('quality_meta_intake_summary', { captured: formatNumber(intake.captured), total: formatNumber(intake.total), withLabels: formatNumber(intake.with_labels) })
}

function formatDateTime(value: string) {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? '—' : date.toLocaleString(formatLocale.value, { dateStyle: 'short', timeStyle: 'short', timeZone: 'Asia/Ho_Chi_Minh' })
}

function showSnack(message: string, color: string) {
  snackText.value = message
  snackColor.value = color
  snackbar.value = true
}

watch(channelId, () => {
  if (suppressWatchReload) return
  clearIntakeTimer()
  requestSequence++
  activeController?.abort()
  data.value = null
  statusFilter.value = 'all'
  search.value = ''
  loadData(true)
}, { flush: 'sync' })

watch(source, value => {
  emit('source-change', value)
  if (suppressWatchReload) return
  clearIntakeTimer()
  requestSequence++
  activeController?.abort()
  data.value = null
  statusFilter.value = 'all'
  search.value = ''
  loadData(true)
}, { flush: 'sync' })

watch(tenantId, () => {
  clearIntakeTimer()
  requestSequence++
  activeController?.abort()
  if (refreshTimer) window.clearTimeout(refreshTimer)
  suppressWatchReload = true
  try {
    pages.value = []
    channelId.value = ''
    data.value = null
    statusFilter.value = 'all'
    search.value = ''
  } finally {
    suppressWatchReload = false
  }
  setDrawerOpen(false)
  void openInitialSource()
})

onMounted(() => {
  void openInitialSource()
})

onBeforeUnmount(() => {
  disposed = true
  clearIntakeTimer()
  requestSequence++
  activeController?.abort()
  if (refreshTimer) window.clearTimeout(refreshTimer)
})

defineExpose({
  source,
  channelId,
  data,
  loadData,
})
</script>

<style scoped>
.meta-labels-panel { display: flex; flex-direction: column; gap: 14px; min-width: 0; letter-spacing: normal; }
.labels-scope { display: flex; align-items: baseline; flex-wrap: wrap; gap: 4px 16px; padding: 4px 4px 0; color: var(--cqa-muted); font-size: .75rem; line-height: 1.5; }
.labels-scope h2 { display: flex; flex: 1 1 auto; align-items: center; gap: 8px; min-width: 0; margin: 0; color: rgb(var(--v-theme-on-surface)); font-size: 1rem; font-weight: 700; line-height: 1.4; }
.labels-scope h2 .v-icon { color: rgb(var(--v-theme-primary)); }
.labels-scope__notice { flex: 1 1 100%; font-size: .8125rem; }

.labels-groups { display: flex; flex-wrap: wrap; gap: 8px; padding: 2px 20px 14px; }
.labels-group { min-height: 32px; padding: 4px 14px; border: 0; border-radius: 16px; font-family: inherit; font-size: .8125rem; cursor: pointer; transition: background-color .18s ease, box-shadow .18s ease; }
.labels-group strong { font-weight: 700; font-variant-numeric: tabular-nums; }
.labels-group:hover { background: rgba(var(--tone), .2); }
.labels-group[aria-pressed='true'] { box-shadow: inset 0 0 0 1.5px rgba(var(--tone), .55); }
.labels-group:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.labels-intake { display: flex; align-items: center; gap: 8px; margin: 0; padding: 0 20px 14px; font-size: .8125rem; line-height: 1.45; }
.labels-intake .v-icon { flex: none; }
.labels-head { border-top: 1px solid var(--cqa-line); }

.labels-cell { display: flex; align-items: center; gap: 12px; padding-block: 4px; }
.labels-cell__group { display: flex; align-items: center; flex-wrap: wrap; gap: 4px; }
.labels-cell__kind { margin-inline-end: 2px; color: var(--cqa-muted); font-size: .75rem; }

@container quality (max-width: 1299px) {
  .labels-cell { flex-direction: column; align-items: flex-start; gap: 3px; }
}
@media (max-width: 599.98px) {
  .labels-groups, .labels-intake { padding-inline: 14px; }
  .labels-scope h2 { flex-basis: 100%; }
  .labels-table :deep(.text-no-wrap) { white-space: normal; }
  .labels-cell, .labels-cell__group { flex-wrap: wrap; justify-content: flex-end; }
  .labels-cell { align-items: flex-end; gap: 6px; }
  .labels-cell :deep(.tone-pill) { flex: 0 1 auto; white-space: normal; text-align: start; }
}
@media (prefers-reduced-motion: reduce) { .labels-group { transition: none; } }
</style>
