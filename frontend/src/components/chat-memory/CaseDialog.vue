<template>
  <v-dialog :model-value="modelValue" max-width="960px" scrollable @update:model-value="v => $emit('update:modelValue', v)">
    <v-card v-if="item">
      <v-card-title class="d-flex align-center">
        <v-icon start :color="internalWork ? 'primary' : severityColor(item.severity)">{{ internalWork ? 'mdi-clipboard-check-outline' : 'mdi-alert-circle-outline' }}</v-icon>
        <span class="text-truncate">{{ item.title }}</span>
        <v-spacer />
        <v-btn icon="mdi-close" variant="text" size="small" @click="$emit('update:modelValue', false)" />
      </v-card-title>
      <v-card-text>
        <div class="d-flex flex-wrap ga-2 mb-3">
          <v-chip size="small" variant="tonal" :color="caseStatusColor(item.status)">{{ $t(`cc_status_${item.status}`) }}</v-chip>
          <v-chip v-if="!internalWork" size="small" :color="severityColor(item.severity)">{{ $t(`cm_severity_${item.severity}`) }}</v-chip>
          <v-chip v-if="!internalWork" size="small" variant="outlined">{{ $t(issueTypeLabelKey(item.type)) }}</v-chip>
          <v-chip v-if="!internalWork && item.stream" size="small" variant="outlined" prepend-icon="mdi-source-fork">{{ item.stream_name || streamName(streams, item.stream) }}</v-chip>
          <v-chip v-if="internalWork && item.work_ref" size="small" variant="outlined" prepend-icon="mdi-pound">{{ item.work_ref }}</v-chip>
          <v-chip size="small" variant="outlined" prepend-icon="mdi-source-branch">{{ internalWork ? workSourceLabel(item.work_source) : $t(`cc_source_${item.source}`) }}</v-chip>
          <v-chip v-if="!internalWork && item.followup_count" size="small" color="warning" variant="tonal">{{ $t('cc_followups') }}: {{ item.followup_count }}</v-chip>
          <v-chip v-if="internalWork && item.status === 'resolved' && item.resolved_at" size="small" color="success" variant="tonal">
            {{ $t('iw_resolved_in', { d: durationLabel(item.created_at, item.resolved_at) }) }}
          </v-chip>
        </div>

        <v-row dense>
          <v-col cols="12" md="7">
            <div class="text-caption text-medium-emphasis mb-2">
              {{ item.customer_name || item.reporter_name || item.subject_id }}
              <span v-if="item.customer_code"> · {{ item.customer_code }}</span>
              · {{ item.zalo_group_id || item.subject_type === 'group' ? $t('cm_group_chat') : $t('cm_direct_chat') }}
              <span v-if="item.reporter_name && item.reporter_name !== item.customer_name"> · {{ $t('cc_reporter') }}: {{ item.reporter_name }}</span>
              · {{ $t('cc_opened') }} {{ formatDateTime(item.created_at) }}
            </div>
            <v-sheet class="pa-3 mb-3 rounded" color="surface-variant" data-testid="case-source">
              <div v-if="item.channel_name"><span class="text-medium-emphasis">{{ $t('cc_channel') }}:</span> {{ item.channel_name }}</div>
              <div v-if="item.source_group_name || item.zalo_group_id">
                <span class="text-medium-emphasis">{{ $t('cc_source_group') }}:</span> {{ item.source_group_name || item.zalo_group_id }}
              </div>
            </v-sheet>
            <div class="text-subtitle-2 mb-1">{{ $t(internalWork ? 'iw_detail' : 'cc_detail') }}</div>
            <p class="mb-3 pre-wrap">{{ item.detail || '—' }}</p>
            <template v-if="item.evidence">
              <div class="text-subtitle-2 mb-1">{{ $t(internalWork ? 'iw_evidence' : 'cc_evidence') }}</div>
              <v-sheet class="pa-2 mb-3 rounded pre-wrap" color="surface-variant">“{{ item.evidence }}”</v-sheet>
            </template>
            <template v-if="internalWork && (workAttachments.length || attachmentsUnavailable)">
              <div class="text-subtitle-2 mb-1">{{ $t('iw_attachments') }}</div>
              <div v-if="attachmentsUnavailable" class="text-body-2 text-error mb-3" role="alert">{{ $t('iw_attachments_unavailable') }}</div>
              <div v-else class="d-flex flex-wrap ga-2 mb-3" data-testid="internal-work-attachments">
                <div
                  v-for="attachment in workAttachments"
                  :key="attachment.id"
                  :id="`work-attachment-${attachment.id}`"
                  class="work-attachment rounded border pa-2"
                  :class="{ 'work-attachment--selected': attachment.id === requestedAttachmentId }"
                  :aria-current="attachment.id === requestedAttachmentId ? 'true' : undefined"
                  :data-testid="`work-attachment-${attachment.id}`"
                >
                  <template v-if="attachment.type === 'image'">
                    <a
                      v-if="activeWorkAttachmentId === attachment.id && activeWorkAttachmentUrl"
                      :href="activeWorkAttachmentUrl"
                      target="_blank"
                      rel="noopener noreferrer"
                      :aria-label="$t('cc_image_full_size')"
                      data-testid="work-attachment-preview"
                    >
                      <img :src="activeWorkAttachmentUrl" :alt="attachment.name || $t('iw_image_attachment')" />
                    </a>
                    <v-btn
                      v-else
                      variant="outlined"
                      size="small"
                      block
                      prepend-icon="mdi-image-search-outline"
                      :loading="workAttachmentLoadingId === attachment.id"
                      :aria-label="$t('iw_view_attachment', { name: attachment.name || $t('iw_image_attachment') })"
                      data-testid="work-attachment-open"
                      @click="openWorkAttachment(attachment)"
                    >{{ attachment.name || $t('iw_image_attachment') }}</v-btn>
                  </template>
                  <v-btn
                    v-else
                    variant="outlined"
                    size="small"
                    block
                    prepend-icon="mdi-download"
                    :loading="workAttachmentLoadingId === attachment.id"
                    :aria-label="$t('iw_download_attachment', { name: attachment.name || $t('iw_file_attachment') })"
                    data-testid="work-attachment-download"
                    @click="openWorkAttachment(attachment)"
                  >{{ attachment.name || $t('iw_file_attachment') }}</v-btn>
                  <div v-if="workAttachmentErrorId === attachment.id" class="text-error text-caption mt-1" role="status">
                    {{ $t('attachment_download_failed') }}
                  </div>
                </div>
              </div>
            </template>
            <template v-if="!internalWork && images.length">
              <div class="text-subtitle-2 mb-1">{{ $t('cc_images') }}</div>
              <div class="d-flex flex-wrap ga-2 mb-3">
                <div v-for="im in images" :key="im.image_id || im.url" class="image-link">
                  <template v-if="im.image_id">
                    <a
                      v-if="activeImageId === im.image_id && activeImageUrl"
                      :href="activeImageUrl"
                      :aria-label="$t('cc_image_full_size')"
                      target="_blank"
                      rel="noopener noreferrer"
                      data-testid="case-image-preview"
                    >
                      <v-img :src="activeImageUrl" :alt="im.description || $t('cc_images')" width="120" height="120" class="rounded border" />
                      <span class="text-caption">{{ $t('cc_image_full_size') }}</span>
                    </a>
                    <v-btn
                      v-else
                      variant="outlined"
                      size="small"
                      block
                      prepend-icon="mdi-image-search-outline"
                      :loading="imageLoadingId === im.image_id"
                      :aria-describedby="im.description ? 'case-image-description-' + im.image_id : undefined"
                      data-testid="case-image-show"
                      @click="loadCaseImage(im)"
                    >{{ imageErrorId === im.image_id ? $t('crm_order_tracking_retry') : $t('cc_view_image') }}</v-btn>
                    <div v-if="imageErrorId === im.image_id" class="text-error image-error" role="alert">{{ $t('cc_image_unavailable') }}</div>
                  </template>
                  <a v-else-if="im.url" :href="im.url" target="_blank" rel="noopener noreferrer" :title="im.description || ''">
                    <v-img :src="im.url" :alt="im.description || $t('cc_images')" width="120" height="120" cover class="rounded border" />
                  </a>
                  <div v-if="im.description" :id="im.image_id ? 'case-image-description-' + im.image_id : undefined" class="image-desc">{{ im.description }}</div>
                </div>
              </div>
            </template>
            <v-btn
              v-if="canOpenSource && item.conversation_id"
              variant="text"
              size="small"
              prepend-icon="mdi-message-text-outline"
              class="mb-3 px-0"
              data-testid="case-open-conversation"
              @click="$emit('open-conversation', item)"
            >{{ $t('cc_view_conversation') }}</v-btn>
            <v-btn
              v-else-if="canOpenSource && item.opened_session_id"
              variant="text"
              size="small"
              prepend-icon="mdi-forum-outline"
              class="mb-3 px-0"
              data-testid="case-open-session"
              @click="$emit('open-session', item.opened_session_id)"
            >{{ $t('cc_view_session') }}</v-btn>

            <div class="text-subtitle-2 mb-1">{{ $t('cc_alert_history') }}</div>
            <div v-if="alertsUnavailable" class="text-body-2 text-error mb-3" role="alert">
              {{ $t('cc_alert_unavailable') }}
            </div>
            <div v-else-if="alerts.length === 0" class="text-body-2 text-medium-emphasis mb-3" data-testid="case-alert-none">
              {{ $t('cc_alert_none') }}
            </div>
            <template v-else>
              <v-sheet
                v-for="(alert, index) in alerts"
                :key="`${alert.created_at}-${index}`"
                class="pa-2 mb-2 rounded border"
                :data-testid="`case-alert-${alert.status}`"
              >
                <div class="d-flex align-center ga-2">
                  <v-chip size="x-small" variant="tonal" :color="alert.status === 'sent' ? 'success' : 'error'">
                    {{ $t(alert.status === 'sent' ? 'cc_alert_sent' : 'cc_alert_failed') }}
                  </v-chip>
                  <span class="text-body-2">{{ alert.group_name || alert.zalo_group_id || alert.group_id || $t(alert.kind === 'fallback_staff' ? 'cc_alert_staff' : 'cc_alert_group_unknown') }}</span>
                  <v-spacer />
                  <span class="text-caption text-medium-emphasis">{{ formatDateTime(alert.created_at) }}</span>
                </div>
                <div v-if="alert.kind === 'fallback' || alert.kind === 'fallback_staff'" class="text-caption text-medium-emphasis">{{ $t('cc_alert_fallback') }}</div>
                <div v-if="alert.error" class="text-caption text-error mt-1">{{ $t(`cc_alert_error_${alert.error}`, $t('cc_alert_error_delivery_failed')) }}</div>
              </v-sheet>
            </template>

            <div class="text-subtitle-2 mb-1">{{ $t('cc_history') }}</div>
            <div class="mb-2">
              <div v-for="e in events" :key="e.id" class="d-flex ga-2 mb-3" :data-testid="`case-event-${e.kind}`">
                <v-icon size="small" class="mt-1" color="medium-emphasis">{{ caseEventIcon(e.kind) }}</v-icon>
                <div>
                  <div class="text-caption text-medium-emphasis">
                    {{ $t(`cc_event_${e.kind}`) }} · {{ actorLabel(e) }} · {{ formatDateTime(e.created_at) }}
                  </div>
                  <div class="pre-wrap text-body-2">{{ e.text }}</div>
                </div>
              </div>
            </div>
          </v-col>

          <v-col cols="12" md="5">
            <v-select v-model="form.status" :items="statusOptions" :label="$t('cm_status')" density="compact" class="mb-2" hide-details data-testid="case-status" />
            <v-row v-if="!internalWork" dense class="mb-2">
              <v-col cols="6"><v-select v-model="form.severity" :items="severityOptions" :label="$t('cc_severity')" density="compact" hide-details /></v-col>
              <v-col cols="6"><v-select v-model="form.type" :items="typeOptions" :label="$t('cc_type')" density="compact" hide-details /></v-col>
            </v-row>
            <v-select
              v-if="!internalWork && streamOptions.length > 1"
              v-model="form.stream"
              :items="streamOptions"
              :label="$t('cc_stream')"
              :hint="$t('cc_stream_hint')"
              persistent-hint
              density="compact"
              class="mb-2"
              data-testid="case-stream"
            />
            <v-combobox
              v-if="!internalWork || canManageAssignees"
              v-model="form.assignee"
              :items="userOptions"
              item-title="title"
              item-value="value"
              :label="$t('cc_assignee')"
              density="compact"
              clearable
              class="mb-2"
              hide-details
              data-testid="case-assignee"
            />
            <v-sheet v-else class="pa-3 mb-2 rounded" color="surface-variant" data-testid="case-assignee-readonly">
              <div class="text-caption text-medium-emphasis">{{ $t('cc_assignee') }}</div>
              <div>{{ item.assignee_name || '—' }}</div>
            </v-sheet>
            <div v-if="internalWork && canManageAssignees && item.assignee_zalo_id" class="text-caption text-medium-emphasis mb-2" data-testid="case-assignee-zalo-id">
              Zalo ID: {{ item.assignee_zalo_id }}
            </div>
            <v-textarea
              v-if="!internalWork"
              v-model="form.customer_update"
              :label="$t('cc_customer_update')"
              :hint="$t('cc_customer_update_hint')"
              persistent-hint
              rows="3"
              auto-grow
              density="compact"
              class="mb-3"
              data-testid="case-customer-update"
            />
            <v-textarea v-model="form.resolution" :label="$t(internalWork ? 'iw_resolution' : 'cc_resolution')" rows="2" auto-grow density="compact" class="mb-2" hide-details />
            <v-textarea v-model="form.note" :label="$t('cc_note')" rows="2" auto-grow density="compact" hide-details />
          </v-col>
        </v-row>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="$emit('update:modelValue', false)">{{ $t('cm_close') }}</v-btn>
        <v-btn color="primary" variant="flat" :loading="saving" data-testid="case-save" @click="save">{{ $t('cc_save') }}</v-btn>
      </v-card-actions>
    </v-card>
    <v-card v-else class="pa-8 text-center"><v-progress-circular indeterminate /></v-card>
    <v-snackbar v-model="snack" :color="snackColor" timeout="2500">{{ snackText }}</v-snackbar>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import {
  type CaseAlert, type CaseEvent, type CaseStream, type CustomerCase, caseEventIcon, caseStatusColor, caseStatuses, caseTypes,
  elapsedMinutes, issueTypeLabelKey, mergeCaseImages, parseCaseImages, severityColor, streamName,
} from './labels'

const props = withDefaults(defineProps<{
  modelValue: boolean
  tenantId: string
  caseId: string
  caseKind?: 'complaint' | 'internal_work'
  canManageAssignees?: boolean
  canOpenSource?: boolean
  deletedSessionId?: string
  requestedAttachmentId?: string
}>(), { canOpenSource: true })
const emit = defineEmits<{
  (e: 'update:modelValue', v: boolean): void
  (e: 'saved', c: CustomerCase): void
  (e: 'open-session', id: string): void
  (e: 'open-conversation', c: CustomerCase): void
}>()

const { t } = useI18n()
const item = ref<CustomerCase | null>(null)
const events = ref<CaseEvent[]>([])
const streams = ref<CaseStream[]>([])
const alerts = ref<CaseAlert[]>([])
const alertsUnavailable = ref(false)
const users = ref<{ user_id: string; name: string; email: string }[]>([])
const saving = ref(false)
const snack = ref(false)
const snackText = ref('')
const snackColor = ref('success')
const activeImageId = ref('')
const activeImageUrl = ref('')
const imageLoadingId = ref('')
const imageErrorId = ref('')
let imageRequest: AbortController | undefined
type WorkAttachment = { id: string; type: 'image' | 'file'; name?: string }
const workAttachments = ref<WorkAttachment[]>([])
const attachmentsUnavailable = ref(false)
const activeWorkAttachmentId = ref('')
const activeWorkAttachmentUrl = ref('')
const workAttachmentLoadingId = ref('')
const workAttachmentErrorId = ref('')
let workAttachmentRequest: AbortController | undefined
let handledAttachmentKey = ''
const internalWork = computed(() => props.caseKind === 'internal_work' || item.value?.case_kind === 'internal_work')
const canOpenSource = computed(() => props.canOpenSource !== false)
const caseEndpoint = computed(() => `/tenants/${props.tenantId}/${internalWork.value ? 'internal-work' : 'customer-cases'}`)

type AssigneeOption = { title: string; value: string }
const form = reactive({
  status: '', severity: '', type: '', stream: '',
  assignee: null as AssigneeOption | string | null,
  customer_update: '', resolution: '', note: '',
})

const images = computed(() => mergeCaseImages(
  parseCaseImages(item.value?.images),
  ...events.value.map(event => parseCaseImages(event.images)),
))
const statusOptions = computed(() => caseStatuses.map(s => ({ title: t(`cc_status_${s}`), value: s })))
const severityOptions = computed(() => ['high', 'medium', 'low'].map(s => ({ title: t(`cm_severity_${s}`), value: s })))
const typeOptions = computed(() => caseTypes.map(v => ({ title: t(issueTypeLabelKey(v)), value: v })))
// The case's current stream stays pickable even if it was removed from the
// channel settings.
const streamOptions = computed(() => {
  const list = streams.value.map(s => ({ title: s.name, value: s.key }))
  const cur = item.value?.stream
  if (cur && !list.some(o => o.value === cur)) list.push({ title: cur, value: cur })
  return [{ title: t('cc_stream_none'), value: '' }, ...list]
})
// Staff sharing a display name are told apart by their email.
const userOptions = computed<AssigneeOption[]>(() => {
  const count = new Map<string, number>()
  for (const u of users.value) count.set(u.name || u.email, (count.get(u.name || u.email) || 0) + 1)
  return users.value.map(u => {
    const name = u.name || u.email
    return { title: (count.get(name) || 0) > 1 && u.name ? `${u.name} (${u.email})` : name, value: u.user_id }
  })
})

function fill(c: CustomerCase) {
  item.value = c
  form.status = c.status
  form.severity = c.severity
  form.type = c.type
  form.stream = c.stream || ''
  form.assignee = c.assignee_name ? { title: c.assignee_name, value: c.assignee_id } : null
  form.customer_update = c.customer_update || ''
  form.resolution = c.resolution || ''
  form.note = ''
}

// Only the latest load fills the dialog: a slower earlier one (another
// case, or the same case opened again) must not overwrite it.
let loadSeq = 0

function clearCaseImage() {
  imageRequest?.abort()
  imageRequest = undefined
  if (activeImageUrl.value) URL.revokeObjectURL(activeImageUrl.value)
  activeImageId.value = ''
  activeImageUrl.value = ''
  imageLoadingId.value = ''
  imageErrorId.value = ''
}

function clearWorkAttachment() {
  workAttachmentRequest?.abort()
  workAttachmentRequest = undefined
  if (activeWorkAttachmentUrl.value) URL.revokeObjectURL(activeWorkAttachmentUrl.value)
  activeWorkAttachmentId.value = ''
  activeWorkAttachmentUrl.value = ''
  workAttachmentLoadingId.value = ''
  workAttachmentErrorId.value = ''
}

function workAttachmentURL(attachmentId: string): string {
  return `/tenants/${encodeURIComponent(props.tenantId)}/internal-work/${encodeURIComponent(props.caseId)}/attachments/${encodeURIComponent(attachmentId)}`
}

function downloadWorkFile(data: Blob, name: string) {
  const url = URL.createObjectURL(data)
  try {
    const link = document.createElement('a')
    link.href = url
    link.download = name
    link.click()
  } finally {
    window.setTimeout(() => URL.revokeObjectURL(url), 0)
  }
}

async function openWorkAttachment(attachment: WorkAttachment) {
  clearWorkAttachment()
  const request = new AbortController()
  workAttachmentRequest = request
  workAttachmentLoadingId.value = attachment.id
  try {
    const { data } = await api.get<Blob>(workAttachmentURL(attachment.id), { responseType: 'blob', signal: request.signal })
    if (request.signal.aborted) return
    if (attachment.type === 'image') {
      if (!data.type.startsWith('image/')) throw new Error('Unsupported work attachment type')
      activeWorkAttachmentId.value = attachment.id
      activeWorkAttachmentUrl.value = URL.createObjectURL(data)
    } else {
      downloadWorkFile(data, attachment.name || t('iw_file_attachment'))
    }
  } catch {
    if (!request.signal.aborted) workAttachmentErrorId.value = attachment.id
  } finally {
    if (!request.signal.aborted) workAttachmentLoadingId.value = ''
    if (workAttachmentRequest === request) workAttachmentRequest = undefined
  }
}

async function loadWorkAttachments(seq: number) {
  workAttachments.value = []
  attachmentsUnavailable.value = false
  if (!internalWork.value) return
  try {
    const { data } = await api.get<{ data?: WorkAttachment[] }>(`${caseEndpoint.value}/${props.caseId}/attachments`)
    if (seq !== loadSeq) return
    const attachmentId = /^[0-9a-f]{32}$/i
    workAttachments.value = (Array.isArray(data?.data) ? data.data : []).filter(attachment =>
      attachment && attachmentId.test(attachment.id) && (attachment.type === 'image' || attachment.type === 'file'),
    )
    const requested = workAttachments.value.find(attachment => attachment.id === props.requestedAttachmentId)
    if (!requested) return
    await nextTick()
    if (seq !== loadSeq || !props.modelValue || requested.id !== props.requestedAttachmentId) return
    document.getElementById(`work-attachment-${requested.id}`)?.scrollIntoView?.({ block: 'center' })
    const key = `${props.caseId}:${requested.id}`
    if (handledAttachmentKey !== key) {
      handledAttachmentKey = key
      await openWorkAttachment(requested)
    }
  } catch {
    if (seq === loadSeq) attachmentsUnavailable.value = true
  }
}

async function loadCaseImage(image: { image_id?: string }) {
  const imageId = image.image_id
  const caseId = item.value?.id
  if (!imageId || !caseId) return
  clearCaseImage()
  const request = new AbortController()
  imageRequest = request
  imageLoadingId.value = imageId
  try {
    const { data } = await api.get<Blob>(
      `/tenants/${encodeURIComponent(props.tenantId)}/customer-cases/${encodeURIComponent(caseId)}/images/${encodeURIComponent(imageId)}`,
      { responseType: 'blob', signal: request.signal },
    )
    if (request.signal.aborted) return
    if (!['image/jpeg', 'image/png', 'image/gif', 'image/webp'].includes(data.type)) throw new Error('Unsupported case image type')
    activeImageId.value = imageId
    activeImageUrl.value = URL.createObjectURL(data)
  } catch {
    if (!request.signal.aborted) imageErrorId.value = imageId
  } finally {
    if (!request.signal.aborted) imageLoadingId.value = ''
    if (imageRequest === request) imageRequest = undefined
  }
}

async function load(refreshSessionEvidence = false) {
  if (!props.caseId) return
  clearCaseImage()
  const seq = ++loadSeq
  const openedCase = refreshSessionEvidence ? item.value : null
  item.value = null
  events.value = []
  streams.value = []
  alerts.value = []
  alertsUnavailable.value = false
  workAttachments.value = []
  attachmentsUnavailable.value = false
  try {
    const { data } = await api.get<{ case: CustomerCase; events: CaseEvent[]; streams: CaseStream[]; alerts: CaseAlert[]; alerts_unavailable?: boolean }>(
      `${caseEndpoint.value}/${props.caseId}`,
    )
    if (seq !== loadSeq) return
    if (openedCase?.id === data.case.id) {
      // Refresh the linked evidence while keeping the staff draft and its edit baseline.
      const { detail, evidence, opened_session_id } = data.case
      item.value = { ...openedCase, detail, evidence, opened_session_id }
    } else {
      fill(data.case)
    }
    events.value = data.events || []
    streams.value = Array.isArray(data.streams) ? data.streams : []
    alerts.value = Array.isArray(data.alerts) ? data.alerts : []
    alertsUnavailable.value = data.alerts_unavailable === true
    await loadWorkAttachments(seq)
  } catch {
    notify(t('cm_load_failed'), 'error')
  }
  if (users.value.length === 0 && (!internalWork.value || props.canManageAssignees)) {
    try {
      const { data } = await api.get(`/tenants/${props.tenantId}/users`)
      users.value = Array.isArray(data) ? data : []
    } catch {
      users.value = []
    }
  }
}

function assigneeFields() {
  const a = form.assignee
  if (!a) return { assignee_name: '', assignee_id: '' }
  if (typeof a === 'string') return { assignee_name: a.trim(), assignee_id: '' }
  const u = users.value.find(x => x.user_id === a.value)
  return { assignee_name: u ? (u.name || u.email) : a.title, assignee_id: a.value }
}

// assigneeChanged compares the picked person (by user id when there is one),
// not the name: a renamed user is still the same assignee.
function assigneeChanged(c: CustomerCase) {
  const a = form.assignee
  if (!a) return !!(c.assignee_name || c.assignee_id)
  if (typeof a === 'string') return a.trim() !== (c.assignee_name || '') || !!c.assignee_id
  if (a.value) return a.value !== (c.assignee_id || '')
  return a.title !== (c.assignee_name || '')
}

// changedFields sends only what staff changed in the form, so saving a note
// does not write back fields the bot or another user changed meanwhile.
function changedFields(c: CustomerCase) {
  const body: Record<string, string> = {}
  if (form.status !== c.status) body.status = form.status
  if (form.severity !== c.severity) body.severity = form.severity
  if (form.type !== c.type) body.type = form.type
  if (form.stream !== (c.stream || '')) body.stream = form.stream
  if ((!internalWork.value || props.canManageAssignees) && assigneeChanged(c)) Object.assign(body, assigneeFields())
  if (form.customer_update !== (c.customer_update || '')) body.customer_update = form.customer_update
  if (form.resolution !== (c.resolution || '')) body.resolution = form.resolution
  if (form.note.trim()) body.note = form.note
  return body
}

async function save() {
  if (!item.value) return
  saving.value = true
  try {
    const { data } = await api.patch(`${caseEndpoint.value}/${item.value.id}`, changedFields(item.value))
    notify(t('cc_saved'))
    emit('saved', data.case)
    await load()
  } catch {
    notify(t('cc_save_failed'), 'error')
  } finally {
    saving.value = false
  }
}

function notify(text: string, color = 'success') {
  snackText.value = text
  snackColor.value = color
  snack.value = true
}

function actorLabel(e: CaseEvent) {
  if (e.actor === 'staff') return e.actor_name || t('cm_speaker_staff')
  return t(`cc_actor_${e.actor}`)
}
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
  return new Date(v).toLocaleString('vi-VN', { hour: '2-digit', minute: '2-digit', day: '2-digit', month: '2-digit', year: 'numeric' })
}

watch(() => [props.modelValue, props.tenantId, props.caseId], ([open]) => {
  clearCaseImage()
  clearWorkAttachment()
  handledAttachmentKey = ''
  if (open) void load()
  else loadSeq++
}, { immediate: true })
watch(() => props.requestedAttachmentId, id => {
  if (id && props.modelValue && item.value?.id === props.caseId) {
    clearWorkAttachment()
    void loadWorkAttachments(loadSeq)
  }
})
watch(() => props.deletedSessionId, id => {
  if (props.modelValue && id && (item.value?.opened_session_id === id || events.value.some(event => event.session_id === id))) {
    void load(true)
  }
})

onBeforeUnmount(() => {
  clearCaseImage()
  clearWorkAttachment()
})

defineExpose({ form, save, item, images, streams, alerts, internalWork, workAttachments, durationLabel, loadCaseImage, openWorkAttachment, activeImageUrl, imageErrorId, activeWorkAttachmentUrl, workAttachmentErrorId })
</script>

<style scoped>
.pre-wrap { white-space: pre-wrap; }
.image-link { width: 120px; text-decoration: none; color: inherit; }
.image-link > a { color: inherit; text-decoration: none; }
.image-desc {
  font-size: 0.75rem;
  line-height: 1.2;
  display: -webkit-box;
  -webkit-line-clamp: 3;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.image-error { font-size: 0.75rem; line-height: 1.2; }
.work-attachment { width: 180px; min-width: 0; }
.work-attachment--selected { border-color: rgb(var(--v-theme-primary)) !important; box-shadow: 0 0 0 1px rgb(var(--v-theme-primary)); }
.work-attachment a { display: block; }
.work-attachment img { display: block; width: 100%; max-height: 180px; object-fit: contain; border-radius: 4px; }
.work-attachment a:focus-visible { outline: 2px solid currentColor; outline-offset: 2px; }
</style>
