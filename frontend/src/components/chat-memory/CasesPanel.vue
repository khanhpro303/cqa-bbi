<template>
  <div>
    <div class="d-flex flex-wrap align-center ga-2 mb-3">
      <v-chip-group v-model="status" mandatory class="cases-status-group" data-testid="case-status-filter" @update:model-value="load(1)">
        <v-chip
          v-for="s in statusTabs"
          :key="s.value"
          :value="s.value"
          :variant="status === s.value ? 'tonal' : 'outlined'"
          :color="status === s.value ? 'primary' : undefined"
          size="small"
          rounded="pill"
          filter
          class="cases-status-chip"
        >
          <span>{{ s.title }}</span>
          <span v-if="s.count !== undefined" class="ml-1 cases-status-count">({{ s.count }})</span>
        </v-chip>
      </v-chip-group>
      <v-spacer />
      <v-btn
        v-if="internalWork && canManageAssignees"
        variant="outlined"
        size="small"
        prepend-icon="mdi-account-cog-outline"
        data-testid="internal-work-assignees"
        @click="assigneeSettings = true"
      >{{ $t('iw_assignee_settings') }}</v-btn>
    </div>
    <v-row v-if="!compact" dense class="mb-2">
      <v-col cols="12" :md="internalWork ? 8 : 4">
        <v-text-field
          v-model="query"
          :label="$t(internalWork ? 'iw_search' : 'cc_search')"
          prepend-inner-icon="mdi-magnify"
          density="compact"
          clearable
          hide-details
          @update:model-value="debouncedLoad"
        />
      </v-col>
      <v-col cols="12" :md="internalWork ? 4 : 2">
        <v-select v-model="channel" :items="channelOptions" :label="$t('cc_channel')" density="compact" hide-details data-testid="case-channel-filter" @update:model-value="selectChannel" />
      </v-col>
      <v-col v-if="!internalWork && channel && streams.length" cols="12" md="2">
        <v-select v-model="stream" :items="streamOptions" :label="$t('cc_stream')" density="compact" hide-details data-testid="case-stream-filter" @update:model-value="load(1)" />
      </v-col>
      <v-col v-if="!internalWork" cols="6" :md="channel && streams.length ? 2 : 3">
        <v-select v-model="type" :items="typeOptions" :label="$t('cc_type')" density="compact" hide-details @update:model-value="load(1)" />
      </v-col>
      <v-col v-if="!internalWork" cols="6" :md="channel && streams.length ? 2 : 3">
        <v-select v-model="severity" :items="severityOptions" :label="$t('cc_severity')" density="compact" hide-details @update:model-value="load(1)" />
      </v-col>
    </v-row>

    <v-table density="compact" hover class="cases-table" :class="{ 'cases-table--internal': internalWork }">
      <colgroup v-if="internalWork">
        <col :style="{ width: compact ? '46%' : '31%' }" />
        <col v-if="!compact" style="width: 21%" />
        <col :style="{ width: compact ? '24%' : '14%' }" />
        <col :style="{ width: compact ? '16%' : '11%' }" />
        <col v-if="!compact" style="width: 14%" />
        <col :style="{ width: compact ? '14%' : '9%' }" />
      </colgroup>
      <thead>
        <tr>
          <th v-if="!internalWork">{{ $t('cc_severity') }}</th>
          <th>{{ $t(internalWork ? 'iw_work' : 'cc_issue') }}</th>
          <th v-if="!compact">{{ $t(internalWork ? 'iw_source' : 'cm_customer') }}</th>
          <th>{{ $t('cc_opened') }}</th>
          <th v-if="!internalWork" class="text-center">{{ $t('cc_followups') }}</th>
          <th>{{ $t('cm_status') }}</th>
          <th v-if="!compact">{{ $t('cc_assignee') }}</th>
          <th v-if="internalWork" class="text-right">{{ $t('iw_actions') }}</th>
        </tr>
      </thead>
      <tbody>
        <tr
          v-for="c in cases"
          :key="c.id"
          class="cursor-pointer cases-row"
          tabindex="0"
          role="button"
          :aria-label="c.receipt_code || (internalWork && c.work_ref) ? `#${c.receipt_code || c.work_ref} ${c.title}` : c.title"
          :data-testid="`case-${c.id}`"
          @click="open(c)"
          @keydown.enter.prevent="open(c)"
          @keydown.space.prevent="open(c)"
        >
          <td v-if="!internalWork"><v-chip size="x-small" :color="severityColor(c.severity)">{{ severityLabel(c.severity) }}</v-chip></td>
          <td class="title-cell">
            <template v-if="internalWork">
              <div class="iw-title text-truncate" :title="c.title">{{ c.title }}</div>
              <div class="iw-badge-row">
                <span v-if="c.receipt_code || c.work_ref" class="iw-ref-badge">#{{ c.receipt_code || c.work_ref }}</span>
                <span class="iw-source-badge" :class="`iw-source-badge--${c.work_source || 'unknown'}`">
                  <v-icon size="11" class="mr-1">{{ workSourceIcon(c.work_source) }}</v-icon>{{ workSourceLabel(c.work_source) }}
                </span>
                <span v-if="parseCaseImages(c.images).length" class="iw-img-badge">
                  <v-icon size="11">mdi-image-outline</v-icon>{{ parseCaseImages(c.images).length }}
                </span>
              </div>
            </template>
            <template v-else>
              <div class="font-weight-medium text-truncate">{{ c.title }}</div>
              <div class="text-caption text-medium-emphasis">
                <span v-if="c.receipt_code" class="mr-1">#{{ c.receipt_code }} ·</span>
                {{ $t(issueTypeLabelKey(c.type)) }}
                <span v-if="c.stream"> · <v-icon size="x-small">mdi-source-fork</v-icon> {{ c.stream_name || streamName(streams, c.stream) }}</span>
                <v-icon v-if="parseCaseImages(c.images).length" size="x-small" class="ml-1">mdi-image-outline</v-icon>
                <span v-if="parseCaseImages(c.images).length">{{ parseCaseImages(c.images).length }}</span>
              </div>
            </template>
          </td>
          <td v-if="!compact" class="customer-cell">
            <template v-if="internalWork">
              <div class="iw-party-row">
                <span class="iw-party-name text-truncate" :title="workPrimaryParty(c)">{{ workPrimaryParty(c) }}</span>
                <span v-if="c.customer_code" class="iw-code-badge" :title="c.customer_code">{{ c.customer_code }}</span>
              </div>
              <div class="iw-origin-row text-truncate" :title="workOriginTitle(c)">
                <v-icon size="12" class="mr-1 flex-shrink-0">{{ isGroupCase(c) ? 'mdi-account-group-outline' : 'mdi-chat-outline' }}</v-icon>
                <span class="text-truncate">{{ workOriginSummary(c) }}</span>
              </div>
            </template>
            <template v-else>
              <div>{{ c.customer_name || c.reporter_name || c.subject_id }}</div>
              <div class="text-caption text-medium-emphasis">
                <span v-if="c.customer_code">{{ c.customer_code }} · </span>{{ caseSourceType(c) }}
              </div>
              <div v-if="c.source_group_name || c.zalo_group_id" class="text-caption text-medium-emphasis">
                {{ $t('cc_source_group') }}: {{ c.source_group_name || c.zalo_group_id }}
              </div>
              <div v-if="c.channel_name" class="text-caption text-medium-emphasis">
                {{ $t('cc_channel') }}: {{ c.channel_name }}
              </div>
            </template>
          </td>
          <td class="iw-opened-cell text-no-wrap">
            <div class="iw-opened-time tabular-nums">
              <v-icon v-if="internalWork" size="12" class="iw-opened-icon">mdi-clock-outline</v-icon>
              <span>{{ formatDateTime(c.created_at) }}</span>
            </div>
            <div v-if="isActive(c.status)" class="iw-subline">
              <span
                class="iw-duration-badge tabular-nums"
                :class="isOverdue(c) ? 'iw-duration-badge--overdue' : 'iw-duration-badge--normal'"
                :title="activeDurationTooltip(c)"
                :aria-label="activeDurationTooltip(c)"
                data-testid="case-active-duration"
              >
                <v-icon size="11" class="iw-duration-icon">{{ isOverdue(c) ? 'mdi-timer-alert-outline' : 'mdi-timer-outline' }}</v-icon>
                <span class="iw-duration-text">{{ compactDurationLabel(c.created_at) }}</span>
              </span>
            </div>
            <div v-else-if="internalWork && c.status === 'resolved' && c.resolved_at" class="iw-subline" data-testid="internal-work-duration">
              <span
                class="iw-duration-badge iw-duration-badge--resolved tabular-nums"
                :title="$t('iw_resolved_in', { d: durationLabel(c.created_at, c.resolved_at) })"
                :aria-label="$t('iw_resolved_in', { d: durationLabel(c.created_at, c.resolved_at) })"
              >
                <v-icon size="11" class="iw-duration-icon">mdi-timer-check-outline</v-icon>
                <span class="iw-duration-text">{{ compactDurationLabel(c.created_at, c.resolved_at) }}</span>
              </span>
            </div>
          </td>
          <td v-if="!internalWork" class="text-center">
            <v-chip v-if="c.followup_count" size="x-small" color="warning" variant="tonal">{{ c.followup_count }}</v-chip>
            <span v-else class="text-medium-emphasis">—</span>
          </td>
          <td class="text-no-wrap">
            <v-chip v-if="!internalWork" size="small" variant="tonal" :color="caseStatusColor(c.status)">{{ $t(`cc_status_${c.status}`) }}</v-chip>
            <span v-else class="iw-status-badge" :class="`iw-status-badge--${c.status}`">
              <span class="iw-status-dot" aria-hidden="true" />{{ $t(`cc_status_${c.status}`) }}
            </span>
          </td>
          <td v-if="!compact" class="assignee-cell">
            <template v-if="internalWork">
              <div v-if="c.assignee_name || c.assignee_avatar" class="iw-assignee-row">
                <v-avatar
                  size="26"
                  class="iw-assignee-avatar flex-shrink-0"
                  :color="assigneeAvatarUrl(c) ? undefined : 'teal-lighten-4'"
                >
                  <v-img
                    v-if="assigneeAvatarUrl(c)"
                    :src="assigneeAvatarUrl(c)"
                    :alt="c.assignee_name || ''"
                    cover
                    referrerpolicy="no-referrer"
                    data-testid="internal-work-assignee-avatar"
                    @error="markAvatarFailed(c.assignee_avatar)"
                  />
                  <span v-else-if="assigneeInitial(c.assignee_name)" class="iw-assignee-initial" data-testid="internal-work-assignee-fallback">
                    {{ assigneeInitial(c.assignee_name) }}
                  </span>
                  <v-icon v-else size="15" color="teal-darken-2" data-testid="internal-work-assignee-fallback">mdi-account</v-icon>
                </v-avatar>
                <div class="iw-assignee-meta">
                  <div class="text-truncate iw-assignee-name" :title="c.assignee_name || undefined">{{ c.assignee_name || '—' }}</div>
                  <div v-if="canManageAssignees && c.assignee_zalo_id" class="text-caption text-medium-emphasis text-truncate iw-zalo-id" data-testid="internal-work-assignee-zalo-id" :title="`Zalo ID: ${c.assignee_zalo_id}`">
                    ID: {{ c.assignee_zalo_id }}
                  </div>
                </div>
              </div>
              <span v-else class="text-medium-emphasis">—</span>
            </template>
            <div v-else class="text-truncate" :class="{ 'text-medium-emphasis': !c.assignee_name }" :title="c.assignee_name || undefined">{{ c.assignee_name || '—' }}</div>
          </td>
          <td v-if="internalWork" class="iw-action-cell text-right text-no-wrap">
            <span v-if="isActive(c.status)" class="d-inline-flex" @click.stop>
              <v-btn
                size="x-small"
                variant="tonal"
                color="success"
                rounded="pill"
                prepend-icon="mdi-check"
                class="iw-resolve-btn"
                :loading="Boolean(resolvingIds[c.id])"
                :disabled="Boolean(resolvingIds[c.id])"
                :title="$t('iw_quick_resolve_hint')"
                :aria-label="$t('iw_quick_resolve_aria', { title: c.title })"
                :data-testid="`quick-resolve-${c.id}`"
                @click.stop="quickResolve(c)"
                @keydown.enter.stop
                @keydown.space.stop
              >{{ $t('iw_quick_resolve') }}</v-btn>
            </span>
            <span v-else class="text-medium-emphasis">—</span>
          </td>
        </tr>
        <tr v-if="loadFailed">
          <td :colspan="tableColumns" class="text-center text-error py-6" role="alert">{{ $t('cm_load_failed') }}</td>
        </tr>
        <tr v-else-if="!loading && cases.length === 0">
          <td :colspan="tableColumns" class="text-center text-medium-emphasis py-6">{{ $t(internalWork ? 'iw_no_work' : 'cc_no_cases') }}</td>
        </tr>
      </tbody>
    </v-table>
    <div class="d-flex justify-end mt-2">
      <v-pagination v-if="total > perPage" v-model="page" :length="Math.ceil(total / perPage)" density="compact" @update:model-value="load" />
    </div>

    <CaseDialog
      v-model="dialog"
      :tenant-id="tenantId"
      :case-id="selectedId"
      :case-kind="caseKind"
      :can-manage-assignees="canManageAssignees"
      :can-delete="canDelete"
      :can-open-source="canOpenSource"
      :deleted-session-id="deletedSessionId"
      :requested-attachment-id="selectedId === initialCaseId ? initialAttachmentId : ''"
      @saved="load()"
      @deleted="caseDeleted"
      @open-session="id => emit('open-session', id)"
      @open-conversation="c => emit('open-conversation', c)"
    />
    <InternalWorkAssigneesDialog
      v-if="internalWork && canManageAssignees"
      v-model="assigneeSettings"
      :tenant-id="tenantId"
      :channels="assignableChannels"
      @saved="load()"
    />
    <v-snackbar v-model="snack" :color="snackColor" timeout="4000">
      <span>{{ snackText }}</span>
      <template v-if="undoTarget" #actions>
        <v-btn variant="text" size="small" data-testid="quick-resolve-undo" @click="undoQuickResolve">{{ $t('iw_undo') }}</v-btn>
      </template>
    </v-snackbar>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import CaseDialog from './CaseDialog.vue'
import InternalWorkAssigneesDialog from './InternalWorkAssigneesDialog.vue'
import {
  assigneeInitial, type CaseChannel, type CaseStream, type CustomerCase, caseTypes, caseStatusColor, formatCaseDuration, isCaseOverdue, issueTypeLabelKey, parseCaseImages, safeZaloAvatarUrl, severityColor, streamName, workSourceIcon, workSourceText,
} from './labels'

const props = withDefaults(defineProps<{
  tenantId: string
  compact?: boolean
  subjectType?: string
  subjectId?: string
  customerCode?: string
  deletedSessionId?: string
  caseKind?: 'complaint' | 'internal_work'
  canManageAssignees?: boolean
  canDelete?: boolean
  deletedCaseId?: string
  canOpenSource?: boolean
  initialCaseId?: string
  initialAttachmentId?: string
}>(), { canOpenSource: true })
const emit = defineEmits<{
  (e: 'deleted', id: string): void
  (e: 'open-session', id: string): void
  (e: 'open-conversation', c: CustomerCase): void
}>()

const { t } = useI18n()
const perPage = 20
const cases = ref<CustomerCase[]>([])
const total = ref(0)
const page = ref(1)
const counts = ref<Record<string, number>>({})
const loading = ref(false)
const loadFailed = ref(false)
const status = ref(props.compact ? 'all' : 'active')
const query = ref('')
const type = ref('')
const severity = ref('')
const stream = ref('')
const streams = ref<CaseStream[]>([])
const channel = ref('')
const channels = ref<CaseChannel[]>([])
const dialog = ref(false)
const selectedId = ref('')
const assigneeSettings = ref(false)
const resolvingIds = ref<Record<string, boolean>>({})
const snack = ref(false)
const snackText = ref('')
const snackColor = ref('success')
const undoTarget = ref<{ id: string; previousStatus: string } | null>(null)
const failedAvatars = ref<Record<string, boolean>>({})
const internalWork = computed(() => props.caseKind === 'internal_work')
const collectionEndpoint = computed(() => `/tenants/${props.tenantId}/${internalWork.value ? 'internal-work' : 'customer-cases'}`)
const tableColumns = computed(() => internalWork.value ? (props.compact ? 4 : 6) : (props.compact ? 5 : 7))
const assignableChannels = computed(() => channels.value.filter(c => c.channel_type === 'zalo_oa' || c.channel_type === 'personal_zalo_import'))

const statusTabs = computed(() => {
  const c = counts.value
  const active = (c.open || 0) + (c.in_progress || 0)
  const all = Object.values(c).reduce((a, b) => a + b, 0)
  return [
    { value: 'active', title: t('cc_status_active'), count: active },
    { value: 'open', title: t('cc_status_open'), count: c.open || 0 },
    { value: 'in_progress', title: t('cc_status_in_progress'), count: c.in_progress || 0 },
    { value: 'resolved', title: t('cc_status_resolved'), count: c.resolved || 0 },
    { value: 'cancelled', title: t('cc_status_cancelled'), count: c.cancelled || 0 },
    { value: 'all', title: t('cc_status_all'), count: all },
  ]
})
const typeOptions = computed(() => [
  { title: t('all'), value: '' },
  ...caseTypes.map(v => ({ title: t(issueTypeLabelKey(v)), value: v })),
])
const streamOptions = computed(() => [
  { title: t('all'), value: '' },
  ...streams.value.map(s => ({ title: s.name, value: s.key })),
  { title: t('cc_stream_none'), value: 'none' },
])
const channelOptions = computed(() => [
  { title: t('all'), value: '' },
  ...channels.value.map(c => ({ title: c.name, value: c.id })),
])
const severityOptions = computed(() => [
  { title: t('all'), value: '' },
  ...['high', 'medium', 'low'].map(v => ({ title: t(`cm_severity_${v}`), value: v })),
])

// Only the latest request's answer is shown: an earlier, slower one (old
// filter, previous customer) must not replace it.
let requestSeq = 0

async function load(p = page.value) {
  page.value = p
  loading.value = true
  loadFailed.value = false
  const seq = ++requestSeq
  try {
    const { data } = await api.get(collectionEndpoint.value, {
      params: {
        page: p, per_page: perPage, status: status.value,
        case_kind: props.caseKind || 'complaint',
        q: query.value || undefined, type: type.value || undefined, severity: severity.value || undefined,
        channel_id: channel.value || undefined, stream: channel.value ? (stream.value || undefined) : undefined,
        subject_type: props.subjectType || undefined, subject_id: props.subjectId || undefined,
        customer_code: props.customerCode || undefined,
      },
    })
    if (seq !== requestSeq) return
    cases.value = data?.data || []
    total.value = data?.total || 0
    counts.value = data?.counts || {}
    streams.value = Array.isArray(data?.streams) ? data.streams : []
    channels.value = Array.isArray(data?.channels) ? data.channels : []
  } catch {
    if (seq === requestSeq) {
      cases.value = []
      total.value = 0
      counts.value = {}
      loadFailed.value = true
    }
  } finally {
    if (seq === requestSeq) loading.value = false
  }
}

function removeDeletedCase(id: string) {
  if (selectedId.value === id) {
    dialog.value = false
    selectedId.value = ''
  }
  if (undoTarget.value?.id === id) undoTarget.value = null
  if (cases.value.some(row => row.id === id)) {
    cases.value = cases.value.filter(row => row.id !== id)
    total.value--
  }
}

function refreshAfterDeletion(id: string) {
  removeDeletedCase(id)
  void load(Math.min(page.value, Math.max(1, Math.ceil(total.value / perPage))))
}

function caseDeleted(id: string) {
  refreshAfterDeletion(id)
  snackText.value = t(internalWork.value ? 'iw_deleted' : 'cc_deleted')
  snackColor.value = 'success'
  snack.value = true
  emit('deleted', id)
}

watch(() => props.deletedCaseId, id => {
  if (id) refreshAfterDeletion(id)
})

let timer: ReturnType<typeof setTimeout> | undefined
function debouncedLoad() {
  clearTimeout(timer)
  timer = setTimeout(() => load(1), 300)
}

function open(c: CustomerCase) {
  selectedId.value = c.id
  dialog.value = true
}

function selectChannel() {
  stream.value = ''
  streams.value = []
  load(1)
}

function isGroupCase(c: CustomerCase) {
  return Boolean(c.zalo_group_id || c.subject_type === 'group')
}
function caseSourceType(c: CustomerCase) {
  return isGroupCase(c) ? t('cm_group_chat') : t('cm_direct_chat')
}
function workPrimaryParty(c: CustomerCase) {
  const customer = (c.customer_name || '').trim()
  const group = (c.source_group_name || '').trim()
  const reporter = (c.reporter_name || '').trim()
  if (customer && customer !== group) return customer
  if (reporter) return reporter
  return customer || c.subject_id || '—'
}
function workOriginSummary(c: CustomerCase) {
  const place = (c.source_group_name || c.zalo_group_id || '').trim() || caseSourceType(c)
  const channelName = (c.channel_name || '').trim()
  return channelName ? `${place} · ${channelName}` : place
}
function workOriginTitle(c: CustomerCase) {
  const parts: string[] = []
  const group = (c.source_group_name || c.zalo_group_id || '').trim()
  if (group) parts.push(`${t('cc_source_group')}: ${group}`)
  else parts.push(caseSourceType(c))
  if (c.channel_name) parts.push(`${t('cc_channel')}: ${c.channel_name}`)
  return parts.join(' · ')
}

function isActive(s: string) { return s === 'open' || s === 'in_progress' }
function severityLabel(s: string) { const k = `cm_severity_${s}`; const v = t(k); return v === k ? s : v }
function isOverdue(c: CustomerCase) { return isCaseOverdue(c, internalWork.value) }
function durationLabel(createdAt: string, endedAt?: string | null) {
  return formatCaseDuration(createdAt, t, { endedAt })
}
function compactDurationLabel(createdAt: string, endedAt?: string | null) {
  return formatCaseDuration(createdAt, t, { endedAt, compact: true })
}
function activeDurationTooltip(c: CustomerCase) {
  return t(internalWork.value ? 'iw_processing' : 'cc_waiting', { d: durationLabel(c.created_at) })
}
function workSourceLabel(source?: string) {
  return workSourceText(source, t)
}
function assigneeAvatarUrl(c: CustomerCase): string {
  const url = safeZaloAvatarUrl(c.assignee_avatar)
  if (!url || failedAvatars.value[url]) return ''
  return url
}
function markAvatarFailed(raw?: string | null) {
  const url = safeZaloAvatarUrl(raw)
  if (url) failedAvatars.value = { ...failedAvatars.value, [url]: true }
}
function formatDateTime(v?: string | null) {
  if (!v) return '—'
  return new Date(v).toLocaleString('vi-VN', { hour: '2-digit', minute: '2-digit', day: '2-digit', month: '2-digit' })
}

async function quickResolve(c: CustomerCase) {
  if (!internalWork.value || !isActive(c.status) || resolvingIds.value[c.id]) return
  const previousStatus = c.status
  resolvingIds.value = { ...resolvingIds.value, [c.id]: true }
  try {
    await api.patch(`${collectionEndpoint.value}/${c.id}`, { status: 'resolved' })
    undoTarget.value = { id: c.id, previousStatus }
    snackText.value = t('iw_quick_resolved_toast', { title: c.title })
    snackColor.value = 'success'
    snack.value = true
    await load()
  } catch {
    undoTarget.value = null
    snackText.value = t('cc_save_failed')
    snackColor.value = 'error'
    snack.value = true
  } finally {
    const next = { ...resolvingIds.value }
    delete next[c.id]
    resolvingIds.value = next
  }
}

async function undoQuickResolve() {
  const target = undoTarget.value
  if (!target || resolvingIds.value[target.id]) return
  undoTarget.value = null
  resolvingIds.value = { ...resolvingIds.value, [target.id]: true }
  try {
    await api.patch(`${collectionEndpoint.value}/${target.id}`, { status: target.previousStatus })
    snackText.value = t('iw_quick_reopened_toast')
    snackColor.value = 'info'
    snack.value = true
    await load()
  } catch {
    snackText.value = t('cc_save_failed')
    snackColor.value = 'error'
    snack.value = true
  } finally {
    const next = { ...resolvingIds.value }
    delete next[target.id]
    resolvingIds.value = next
  }
}

watch(() => [props.subjectId, props.customerCode, props.caseKind], () => load(1))
watch(() => props.deletedSessionId, id => { if (id) void load() })
watch(() => props.initialCaseId, id => {
  if (!internalWork.value || !id) return
  selectedId.value = id
  dialog.value = true
}, { immediate: true })
onMounted(() => load(1))

defineExpose({ load, quickResolve, undoQuickResolve, resolvingIds, cases, status, channel, channelOptions, stream, streamOptions, selectChannel, internalWork, durationLabel, compactDurationLabel })
</script>

<style scoped>
.cases-status-group { row-gap: 4px; }
.cases-status-chip { font-weight: 500; }
.cases-status-count { font-variant-numeric: tabular-nums; opacity: 0.78; }

.title-cell { max-width: 420px; min-width: 0; }
.customer-cell { min-width: 180px; }
.cursor-pointer { cursor: pointer; }
.tabular-nums { font-variant-numeric: tabular-nums; }

.cases-table--internal :deep(.v-table__wrapper) {
  overflow-x: hidden;
}
.cases-table--internal :deep(table) {
  width: 100%;
  table-layout: fixed;
}
.cases-table--internal :deep(thead th) {
  font-size: 0.75rem;
  font-weight: 600;
  letter-spacing: 0.01em;
  color: rgba(var(--v-theme-on-surface), 0.68);
  padding: 8px 8px;
  white-space: nowrap;
}
.cases-table--internal :deep(tbody td) {
  height: auto !important;
  min-width: 0;
  padding: 8px 8px !important;
  vertical-align: middle;
}
.iw-resolve-btn {
  font-weight: 600;
  letter-spacing: 0;
  text-transform: none;
}
.cases-table--internal .title-cell,
.cases-table--internal .customer-cell,
.cases-table--internal .assignee-cell,
.cases-table--internal .iw-opened-cell {
  max-width: none;
  min-width: 0;
}
.cases-table--internal .iw-opened-cell {
  overflow: hidden;
}

.iw-title {
  font-size: 0.875rem;
  font-weight: 600;
  line-height: 1.35;
  color: rgb(var(--v-theme-on-surface));
}
.iw-badge-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 5px;
  margin-top: 4px;
}
.iw-ref-badge {
  display: inline-flex;
  align-items: center;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 11px;
  font-weight: 600;
  line-height: 1.35;
  padding: 1px 6px;
  border-radius: 5px;
  color: rgba(var(--v-theme-on-surface), 0.76);
  background: rgba(var(--v-theme-on-surface), 0.055);
  border: 1px solid rgba(var(--v-theme-on-surface), 0.12);
  white-space: nowrap;
}
.iw-source-badge {
  display: inline-flex;
  align-items: center;
  font-size: 11px;
  font-weight: 600;
  line-height: 1.35;
  padding: 1px 7px;
  border-radius: 999px;
  white-space: nowrap;
  border: 1px solid transparent;
}
.iw-source-badge--internbot {
  color: #5e35b1;
  background: rgba(103, 58, 183, 0.1);
  border-color: rgba(103, 58, 183, 0.22);
}
.iw-source-badge--personal_zalo {
  color: #00796b;
  background: rgba(0, 150, 136, 0.1);
  border-color: rgba(0, 150, 136, 0.22);
}
.iw-source-badge--zalo_oa {
  color: #c62828;
  background: rgba(211, 47, 47, 0.09);
  border-color: rgba(211, 47, 47, 0.2);
}
.iw-source-badge--unknown {
  color: rgba(var(--v-theme-on-surface), 0.72);
  background: rgba(var(--v-theme-on-surface), 0.06);
  border-color: rgba(var(--v-theme-on-surface), 0.12);
}
.iw-img-badge {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  font-size: 11px;
  font-weight: 500;
  padding: 1px 5px;
  border-radius: 5px;
  color: rgba(var(--v-theme-on-surface), 0.68);
  background: rgba(var(--v-theme-on-surface), 0.05);
}

.iw-party-row {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}
.iw-party-name {
  font-size: 0.84rem;
  font-weight: 600;
  line-height: 1.35;
  color: rgb(var(--v-theme-on-surface));
}
.iw-code-badge {
  display: inline-flex;
  align-items: center;
  flex-shrink: 0;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 11px;
  font-weight: 600;
  line-height: 1.35;
  padding: 1px 6px;
  border-radius: 5px;
  color: #1565c0;
  background: rgba(25, 118, 210, 0.09);
  border: 1px solid rgba(25, 118, 210, 0.22);
}
.iw-origin-row {
  display: flex;
  align-items: center;
  min-width: 0;
  margin-top: 3px;
  font-size: 0.75rem;
  line-height: 1.3;
  color: rgba(var(--v-theme-on-surface), 0.64);
}
.iw-opened-time {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  max-width: 100%;
  font-size: 0.8125rem;
  font-weight: 500;
  line-height: 1.35;
  color: rgba(var(--v-theme-on-surface), 0.88);
}
.iw-opened-icon {
  flex-shrink: 0;
  color: rgba(var(--v-theme-on-surface), 0.52);
}
.iw-subline {
  display: flex;
  align-items: center;
  min-width: 0;
  max-width: 100%;
  margin-top: 4px;
}
.iw-duration-badge {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  max-width: 100%;
  min-width: 0;
  padding: 1.5px 6px;
  border-radius: 6px;
  border: 1px solid transparent;
  font-size: 11px;
  font-weight: 500;
  line-height: 1.3;
  letter-spacing: 0.005em;
  white-space: nowrap;
}
.iw-duration-icon {
  flex-shrink: 0;
  opacity: 0.9;
}
.iw-duration-text {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
}
.iw-duration-badge--normal {
  color: rgba(var(--v-theme-on-surface), 0.66);
  background: rgba(var(--v-theme-on-surface), 0.045);
}
.iw-duration-badge--overdue {
  color: #c62828;
  background: rgba(211, 47, 47, 0.075);
  border-color: rgba(211, 47, 47, 0.16);
  font-weight: 600;
}
.iw-duration-badge--resolved {
  color: #2e7d32;
  background: rgba(46, 125, 50, 0.08);
  border-color: rgba(46, 125, 50, 0.18);
  font-weight: 600;
}
:global(.v-theme--dark) .iw-duration-badge--normal {
  color: rgba(var(--v-theme-on-surface), 0.72);
  background: rgba(var(--v-theme-on-surface), 0.08);
}
:global(.v-theme--dark) .iw-duration-badge--overdue {
  color: #fca5a5;
  background: rgba(244, 67, 54, 0.14);
  border-color: rgba(248, 113, 113, 0.24);
}
:global(.v-theme--dark) .iw-duration-badge--resolved {
  color: #86efac;
  background: rgba(76, 175, 80, 0.14);
  border-color: rgba(74, 222, 128, 0.24);
}

.iw-status-badge {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 11.5px;
  font-weight: 600;
  line-height: 1.4;
  padding: 2px 8px;
  border-radius: 999px;
  white-space: nowrap;
}
.iw-status-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
}
.iw-status-badge--open {
  color: #c62828;
  background: rgba(211, 47, 47, 0.1);
}
.iw-status-badge--in_progress {
  color: #b45309;
  background: rgba(245, 158, 11, 0.14);
}
.iw-status-badge--resolved {
  color: #2e7d32;
  background: rgba(76, 175, 80, 0.12);
}
.iw-status-badge--cancelled {
  color: rgba(var(--v-theme-on-surface), 0.65);
  background: rgba(var(--v-theme-on-surface), 0.08);
}

.iw-zalo-id {
  font-size: 0.7rem;
  line-height: 1.25;
}
.iw-assignee-row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.iw-assignee-avatar {
  border: 1px solid rgba(var(--v-theme-on-surface), 0.1);
}
.iw-assignee-meta {
  min-width: 0;
  flex: 1;
}
.iw-assignee-name {
  font-size: 0.84rem;
  font-weight: 500;
  line-height: 1.3;
}
.iw-assignee-initial {
  font-size: 0.72rem;
  font-weight: 700;
  color: #00695c;
}

@media (max-width: 719px) {
  .cases-table--internal :deep(table),
  .cases-table--internal :deep(tbody),
  .cases-table--internal :deep(tr),
  .cases-table--internal :deep(td) {
    display: block;
    width: 100% !important;
  }
  .cases-table--internal :deep(thead),
  .cases-table--internal :deep(colgroup) {
    display: none;
  }
  .cases-table--internal :deep(tbody tr) {
    border: 1px solid rgba(var(--v-theme-on-surface), 0.1);
    border-radius: 8px;
    padding: 8px 10px;
    margin-bottom: 8px;
  }
  .cases-table--internal :deep(tbody td) {
    padding: 3px 0 !important;
    border-bottom: 0 !important;
  }
  .cases-table--internal :deep(tbody td.iw-opened-cell) {
    display: flex !important;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px 8px;
  }
  .cases-table--internal :deep(tbody td.iw-opened-cell) .iw-subline {
    margin-top: 0;
  }
  .cases-table--internal .iw-action-cell {
    text-align: left !important;
    padding-top: 6px !important;
  }
}
</style>
