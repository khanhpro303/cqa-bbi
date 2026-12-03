<template>
  <div>
    <div class="d-flex flex-wrap align-center ga-2 mb-3">
      <v-chip-group v-model="status" mandatory selected-class="text-primary" data-testid="case-status-filter" @update:model-value="load(1)">
        <v-chip v-for="s in statusTabs" :key="s.value" :value="s.value" variant="outlined" size="small" filter>
          {{ s.title }}<span v-if="s.count !== undefined" class="ml-1 text-medium-emphasis">({{ s.count }})</span>
        </v-chip>
      </v-chip-group>
      <v-spacer />
      <v-btn
        v-if="internalWork && canManageAssignees"
        variant="outlined"
        prepend-icon="mdi-account-cog-outline"
        data-testid="internal-work-assignees"
        @click="assigneeSettings = true"
      >{{ $t('iw_assignee_settings') }}</v-btn>
    </div>
    <v-row v-if="!compact" dense class="mb-2">
      <v-col cols="12" md="4">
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
      <v-col cols="12" md="2">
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

    <v-table density="comfortable" hover>
      <thead>
        <tr>
          <th v-if="!internalWork">{{ $t('cc_severity') }}</th>
          <th>{{ $t(internalWork ? 'iw_work' : 'cc_issue') }}</th>
          <th v-if="!compact">{{ $t(internalWork ? 'iw_source' : 'cm_customer') }}</th>
          <th>{{ $t('cc_opened') }}</th>
          <th v-if="!internalWork" class="text-center">{{ $t('cc_followups') }}</th>
          <th>{{ $t('cm_status') }}</th>
          <th v-if="!compact">{{ $t('cc_assignee') }}</th>
        </tr>
      </thead>
      <tbody>
        <tr
          v-for="c in cases"
          :key="c.id"
          class="cursor-pointer"
          tabindex="0"
          role="button"
          :aria-label="c.title"
          :data-testid="`case-${c.id}`"
          @click="open(c)"
          @keydown.enter.prevent="open(c)"
          @keydown.space.prevent="open(c)"
        >
          <td v-if="!internalWork"><v-chip size="x-small" :color="severityColor(c.severity)">{{ severityLabel(c.severity) }}</v-chip></td>
          <td class="title-cell">
            <div v-if="internalWork && c.work_ref" class="text-caption text-primary font-weight-medium">#{{ c.work_ref }}</div>
            <div class="font-weight-medium text-truncate">{{ c.title }}</div>
            <div class="text-caption text-medium-emphasis">
              <template v-if="internalWork">{{ workSourceLabel(c.work_source) }}</template>
              <template v-else>{{ $t(issueTypeLabelKey(c.type)) }}</template>
              <span v-if="c.stream"> · <v-icon size="x-small">mdi-source-fork</v-icon> {{ c.stream_name || streamName(streams, c.stream) }}</span>
              <v-icon v-if="parseCaseImages(c.images).length" size="x-small" class="ml-1">mdi-image-outline</v-icon>
              <span v-if="parseCaseImages(c.images).length">{{ parseCaseImages(c.images).length }}</span>
            </div>
          </td>
          <td v-if="!compact" class="customer-cell">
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
          </td>
          <td class="text-no-wrap">
            <div>{{ formatDateTime(c.created_at) }}</div>
            <div v-if="isActive(c.status)" class="text-caption" :class="waitingHours(c.created_at) >= 24 ? 'text-error' : 'text-medium-emphasis'">
              {{ $t(internalWork ? 'iw_processing' : 'cc_waiting', { d: durationLabel(c.created_at) }) }}
            </div>
            <div v-else-if="internalWork && c.status === 'resolved' && c.resolved_at" class="text-caption text-success" data-testid="internal-work-duration">
              {{ $t('iw_resolved_in', { d: durationLabel(c.created_at, c.resolved_at) }) }}
            </div>
          </td>
          <td v-if="!internalWork" class="text-center">
            <v-chip v-if="c.followup_count" size="x-small" color="warning" variant="tonal">{{ c.followup_count }}</v-chip>
            <span v-else class="text-medium-emphasis">—</span>
          </td>
          <td><v-chip size="small" variant="tonal" :color="caseStatusColor(c.status)">{{ $t(`cc_status_${c.status}`) }}</v-chip></td>
          <td v-if="!compact">
            <div>{{ c.assignee_name || '—' }}</div>
            <div v-if="internalWork && canManageAssignees && c.assignee_zalo_id" class="text-caption text-medium-emphasis" data-testid="internal-work-assignee-zalo-id">
              Zalo ID: {{ c.assignee_zalo_id }}
            </div>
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
      :can-open-source="canOpenSource"
      :deleted-session-id="deletedSessionId"
      :requested-attachment-id="selectedId === initialCaseId ? initialAttachmentId : ''"
      @saved="load()"
      @open-session="id => emit('open-session', id)"
      @open-conversation="c => emit('open-conversation', c)"
    />
    <InternalWorkAssigneesDialog
      v-if="internalWork && canManageAssignees"
      v-model="assigneeSettings"
      :tenant-id="tenantId"
      :channels="assignableChannels"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import CaseDialog from './CaseDialog.vue'
import InternalWorkAssigneesDialog from './InternalWorkAssigneesDialog.vue'
import {
  type CaseChannel, type CaseStream, type CustomerCase, caseTypes, caseStatusColor, elapsedMinutes, issueTypeLabelKey, parseCaseImages, severityColor, streamName, waitingHours,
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
  canOpenSource?: boolean
  initialCaseId?: string
  initialAttachmentId?: string
}>(), { canOpenSource: true })
const emit = defineEmits<{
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
const internalWork = computed(() => props.caseKind === 'internal_work')
const collectionEndpoint = computed(() => `/tenants/${props.tenantId}/${internalWork.value ? 'internal-work' : 'customer-cases'}`)
const tableColumns = computed(() => internalWork.value ? (props.compact ? 3 : 5) : (props.compact ? 5 : 7))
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

function caseSourceType(c: CustomerCase) {
  return c.zalo_group_id || c.subject_type === 'group' ? t('cm_group_chat') : t('cm_direct_chat')
}

function isActive(s: string) { return s === 'open' || s === 'in_progress' }
function severityLabel(s: string) { const k = `cm_severity_${s}`; const v = t(k); return v === k ? s : v }
function durationLabel(createdAt: string, endedAt?: string | null) {
  const minutes = elapsedMinutes(createdAt, endedAt)
  if (minutes < 60) return t('cc_minutes', { n: Math.max(1, minutes) })
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return t('cc_hours', { n: hours })
  const days = Math.floor(hours / 24)
  const remainingHours = hours % 24
  return remainingHours ? t('iw_days_hours', { d: days, h: remainingHours }) : t('cc_days', { n: days })
}
function workSourceLabel(source?: string) {
  const key = `iw_source_${source || 'unknown'}`
  const translated = t(key)
  return translated === key ? source || t('iw_source_unknown') : translated
}
function formatDateTime(v?: string | null) {
  if (!v) return '—'
  return new Date(v).toLocaleString('vi-VN', { hour: '2-digit', minute: '2-digit', day: '2-digit', month: '2-digit' })
}

watch(() => [props.subjectId, props.customerCode, props.caseKind], () => load(1))
watch(() => props.deletedSessionId, id => { if (id) void load() })
watch(() => props.initialCaseId, id => {
  if (!internalWork.value || !id) return
  selectedId.value = id
  dialog.value = true
}, { immediate: true })
onMounted(() => load(1))

defineExpose({ load, cases, status, channel, channelOptions, stream, streamOptions, selectChannel, internalWork, durationLabel })
</script>

<style scoped>
.title-cell { max-width: 420px; }
.customer-cell { min-width: 180px; }
.cursor-pointer { cursor: pointer; }
</style>
