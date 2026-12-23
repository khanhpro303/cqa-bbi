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

    <v-alert v-if="errorMessage" type="error" variant="tonal" class="mb-4" closable @click:close="errorMessage = ''">
      {{ errorMessage }}
    </v-alert>

    <v-alert v-if="!pages.length && !loading" type="info" variant="tonal" class="mb-4">
      {{ st('quality_meta_no_pages') }}
    </v-alert>

    <v-alert v-else-if="isPancake && !channelId && !loading" type="info" variant="tonal" density="compact" class="mb-4">
      <div class="d-flex align-center justify-space-between flex-wrap ga-2">
        <span>{{ t('quality_pancake_pick_page') }}</span>
        <v-btn size="small" variant="outlined" @click="setDrawerOpen(true)">
          {{ t('quality_drawer_open_btn') }}
        </v-btn>
      </div>
    </v-alert>

    <template v-else-if="loading && !data">
      <v-row class="mb-2">
        <v-col v-for="n in 4" :key="n" cols="12" sm="6" lg="3"><v-skeleton-loader type="article" /></v-col>
      </v-row>
      <v-skeleton-loader type="table" />
    </template>

    <template v-if="data && !(isPancake && !channelId)">
      <div class="d-flex align-center justify-space-between flex-wrap ga-2 mb-3 text-caption text-medium-emphasis">
        <div class="d-flex align-center flex-wrap ga-2">
          <span>{{ t('quality_dashboard_scope_meta', { source: sourceDisplayName, page: activePageTitle }) }}</span>
          <span v-if="isPancake && pancakeNotice" :class="pancakeNotice.type === 'warning' ? 'text-orange-darken-4 font-weight-medium' : ''">
            · {{ pancakeNotice.text }}
          </span>
        </div>
        <span v-if="data.generated_at">
          {{ st('quality_meta_updated', { date: formatDateTime(data.generated_at), seconds: refreshSeconds }) }}
        </span>
      </div>

      <WarningBatch :warnings="labelWarnings" class="mb-4">
        <template #action="{ warning }">
          <v-btn v-if="warning.id === 'unclassified'" size="small" variant="outlined" @click="statusFilter = 'unclassified'">{{ st('quality_meta_view_unclassified') }}</v-btn>
        </template>
      </WarningBatch>

      <v-alert v-if="data?.sync.status === 'syncing'" type="info" variant="tonal" class="mb-4">
        {{ st('quality_meta_syncing_description') }}
      </v-alert>

      <v-alert
        v-if="data?.intake && data.intake.total > 0 && data.intake.captured === data.intake.total"
        :type="data.intake.captured === data.intake.total ? 'success' : 'warning'"
        variant="tonal"
        density="compact"
        class="mb-4"
      >
        {{ intakeSummary(data.intake) }}
        <span v-if="data.intake.failed"> {{ st('quality_meta_intake_failed', { count: formatNumber(data.intake.failed), error: data.intake.error }) }}</span>
      </v-alert>

      <v-progress-linear v-if="loading && data" indeterminate color="primary" class="mb-3" />

      <template v-if="data?.counts">
        <v-row class="mb-2">
          <v-col v-for="kpi in kpis" :key="kpi.label" cols="12" sm="6" lg="3">
            <v-card variant="outlined" class="h-100 kpi-card">
              <v-card-text class="d-flex align-center ga-3">
                <v-avatar :color="kpi.color" variant="tonal" size="44"><v-icon :icon="kpi.icon" /></v-avatar>
                <div class="min-width-0">
                  <div class="text-caption text-medium-emphasis">{{ kpi.label }}</div>
                  <div class="text-h6 font-weight-bold">{{ formatNumber(kpi.value) }}</div>
                  <div class="text-caption text-medium-emphasis">{{ kpi.hint }}</div>
                </div>
              </v-card-text>
            </v-card>
          </v-col>
        </v-row>

        <div class="d-flex flex-wrap ga-2 mb-4" :aria-label="st('quality_meta_group_counts')">
          <v-chip color="success" variant="tonal" @click="statusFilter = 'qualified'">
            {{ st('quality_meta_qualified') }} <strong class="ml-1">{{ formatNumber(data.counts.qualified) }}</strong>
          </v-chip>
          <v-chip color="grey" variant="tonal" @click="statusFilter = 'unqualified'">
            {{ st('quality_meta_unqualified') }} <strong class="ml-1">{{ formatNumber(data.counts.unqualified) }}</strong>
          </v-chip>
          <v-chip color="primary" variant="tonal" @click="statusFilter = 'potential'">
            {{ st('quality_meta_potential') }} <strong class="ml-1">{{ formatNumber(data.counts.potential) }}</strong>
          </v-chip>
        </div>

        <v-card variant="outlined">
          <v-card-title class="d-flex align-center flex-wrap ga-3">
            <div class="title-block">
              <div class="meta-conversations-title text-subtitle-1 font-weight-bold">
                <v-icon start color="primary" icon="mdi-message-text-outline" />
                {{ st('quality_meta_conversations') }}
              </div>
              <div class="panel-description text-medium-emphasis mt-1">
                {{ totalDescription(data.counts.total) }}
              </div>
            </div>
            <v-spacer />
            <v-select
              v-model="statusFilter"
              :items="statusOptions"
              item-title="title"
              item-value="value"
              :label="st('quality_meta_status')"
              density="compact"
              variant="outlined"
              hide-details
              style="min-width: 190px; max-width: 230px"
            />
            <v-text-field
              v-model="search"
              :label="st('quality_meta_search')"
              prepend-inner-icon="mdi-magnify"
              clearable
              density="compact"
              variant="outlined"
              hide-details
              style="min-width: 220px; max-width: 300px"
            />
          </v-card-title>
          <v-divider />
          <v-data-table
            :headers="headers"
            :items="filteredRows"
            item-value="conversation_id"
            :items-per-page="20"
            :no-data-text="st('quality_meta_no_rows')"
            hover
          >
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
              <v-chip :color="classificationColor(item.classification)" size="small" variant="tonal">
                {{ classificationLabel(item.classification) }}
              </v-chip>
            </template>
            <template #item.labels="{ item }">
              <div v-if="item.intake_labels.length || item.tracking_labels.length" class="d-flex flex-nowrap align-center ga-3 py-1">
                <div v-if="item.intake_labels.length" class="d-flex flex-nowrap align-center ga-1">
                  <span class="text-caption text-medium-emphasis mr-1">{{ st('quality_meta_default_labels') }}</span>
                  <v-chip v-for="label in item.intake_labels" :key="`intake-${label.id}`" size="x-small" variant="outlined" prepend-icon="mdi-lock-outline" color="grey">
                    {{ label.page_label_name }}
                  </v-chip>
                </div>
                <div v-if="item.tracking_labels.length" class="d-flex flex-nowrap align-center ga-1">
                  <span class="text-caption text-medium-emphasis mr-1">{{ st('quality_meta_current_labels') }}</span>
                  <v-chip v-for="label in item.tracking_labels" :key="`tracking-${label.id}`" size="x-small" variant="outlined" color="primary">
                    {{ label.page_label_name }}
                  </v-chip>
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
  const term = search.value.trim().toLocaleLowerCase(formatLocale.value)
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
.meta-labels-panel {
  min-width: 0;
}

.title-block,
.min-width-0 {
  min-width: 0;
}

.panel-description {
  font-size: 13px;
  font-weight: 400;
  line-height: 1.5;
  letter-spacing: normal;
  white-space: normal;
  overflow-wrap: anywhere;
}

.kpi-card {
  min-height: 112px;
}

.meta-labels-panel :deep(.v-card-title) {
  white-space: normal;
  overflow-wrap: anywhere;
}

.meta-labels-panel :deep(.v-chip) {
  max-width: 100%;
}

.meta-labels-panel :deep(.v-chip__content) {
  overflow: hidden;
  text-overflow: ellipsis;
}

.meta-labels-panel :deep(.v-data-table__td) {
  white-space: nowrap;
}

@media (max-width: 600px) {
  .meta-labels-panel :deep(.v-data-table__td),
  .meta-labels-panel :deep(.v-data-table__th) {
    white-space: nowrap;
  }
}
</style>
