<template>
  <div class="opening-panel" data-testid="sm-opening-panel">
    <div class="d-flex align-center ga-2 flex-wrap">
      <v-icon icon="mdi-message-arrow-right-outline" color="primary" size="20" />
      <span class="text-title-small font-weight-bold">{{ $t('sm_open_title') }}</span>
      <v-chip size="x-small" variant="tonal" :color="statusColor" data-testid="sm-opening-status">{{ statusText }}</v-chip>
      <v-spacer />
      <v-btn v-if="canSend && !composing" size="small" variant="tonal" color="primary" prepend-icon="mdi-send-outline" data-testid="sm-opening-open"
        @click="openComposer">
        {{ mission.opening_status === 'sent' ? $t('sm_open_again') : $t('sm_open_now') }}
      </v-btn>
    </div>

    <div v-if="mission.opening_status === 'sent' && mission.opening_text" class="bubble-row mt-2">
      <div v-ascii-reveal="mission.opening_text" class="bubble" data-testid="sm-opening-text">{{ mission.opening_text }}</div>
      <div class="text-body-small text-medium-emphasis mt-1">{{ mission.opening_via }}<span v-if="mission.opening_at"> · {{ when(mission.opening_at) }}</span></div>
    </div>
    <div v-else-if="['failed', 'no_contact'].includes(mission.opening_status || '')" class="text-body-medium text-error mt-2" data-testid="sm-opening-error">
      {{ mission.opening_error || $t('sm_open_status_failed') }}
    </div>
    <div v-else-if="mission.opening_status === 'sending'" class="mt-2"><BotWaiting /></div>
    <div v-else-if="mission.opening_status === 'waiting'" class="text-body-medium mt-2" data-testid="sm-opening-busy">
      {{ $t('sm_open_busy', { where: mission.opening_via, at: mission.opening_next_at ? when(mission.opening_next_at) : '' }) }}
    </div>
    <div v-else-if="mission.opening_status === 'skipped'" class="text-body-small text-medium-emphasis mt-1">{{ mission.opening_error }}</div>
    <div v-else-if="!mission.opening_status" class="text-body-small text-medium-emphasis mt-1">
      {{ mission.open_first ? (mission.status === 'scheduled' ? $t('sm_open_at_start') : $t('sm_open_waiting')) : $t('sm_open_off') }}
    </div>
    <v-alert v-if="question" type="info" variant="tonal" density="compact" class="mt-2" icon="mdi-account-question-outline" data-testid="sm-opening-question">
      {{ $t('sm_open_asked', { code: question.code }) }}
    </v-alert>

    <v-expand-transition>
      <div v-if="composing" class="composer mt-3" data-testid="sm-opening-composer">
        <v-select v-model="contact" :items="contactItems" item-title="title" item-value="value" item-props="props" :label="$t('sm_open_where')"
          :loading="loadingContacts" variant="outlined" density="compact" hide-details class="mb-3" data-testid="sm-opening-contact" />
        <v-textarea v-model="text" :label="$t('sm_open_text')" :hint="$t('sm_open_text_hint')" persistent-hint variant="outlined" density="compact"
          rows="3" auto-grow counter="2000" data-testid="sm-opening-textarea" />
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mt-2">{{ error }}</v-alert>
        <div class="d-flex flex-wrap ga-2 mt-2">
          <v-btn variant="tonal" prepend-icon="mdi-creation-outline" :loading="drafting" data-testid="sm-opening-draft" @click="draftText">{{ $t('sm_open_ai_write') }}</v-btn>
          <BotWaiting v-if="drafting" />
          <v-spacer />
          <v-btn variant="text" @click="composing = false">{{ $t('sm_cancel') }}</v-btn>
          <v-btn color="primary" prepend-icon="mdi-send" :loading="sending" :disabled="!hasUsable" data-testid="sm-opening-send" @click="send">
            {{ text.trim() ? $t('sm_open_send') : $t('sm_open_send_ai') }}
          </v-btn>
        </div>
      </div>
    </v-expand-transition>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import BotWaiting from '../BotWaiting.vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { contactLabel, type OpeningContact } from './openingContacts'
import { vAsciiReveal } from '../../utils/asciiReveal'

// SalesOpeningPanel shows on a mission what became of the bot's opening
// message, and lets a manager send it now: picked chat, own text or one
// the AI writes (POST /sales-missions/:id/opening).

interface OpeningMission {
  id: string
  status: string
  customer_code: string
  alert_group_id: string
  open_first?: boolean
  opening_status?: string
  opening_text?: string
  opening_via?: string
  opening_error?: string
  opening_at?: string | null
  opening_next_at?: string | null
  opening_contact?: string
  chat_scope?: string
}

const props = defineProps<{ tenantId: string, mission: OpeningMission, canEdit: boolean, question?: { code: string } | null }>()
const emit = defineEmits<{ changed: [mission: unknown], refresh: [] }>()
const { t } = useI18n()

const composing = ref(false)
const contacts = ref<OpeningContact[]>([])
const loadingContacts = ref(false)
const contact = ref('')
const text = ref('')
const drafting = ref(false)
const sending = ref(false)
const error = ref('')
let poll: ReturnType<typeof setTimeout> | undefined

const base = computed(() => `/tenants/${props.tenantId}/sales-missions`)
const canSend = computed(() => props.canEdit && props.mission.status === 'active' && props.mission.opening_status !== 'sending')
const hasUsable = computed(() => contacts.value.some(c => c.usable))
const statusText = computed(() => t(`sm_open_status_${props.mission.opening_status || 'none'}`))
const statusColor = computed(() => ({ sent: 'success', sending: 'info', waiting: 'info', failed: 'error', no_contact: 'warning' } as Record<string, string>)[props.mission.opening_status || ''] || 'grey')

function labelOf(c: OpeningContact): string {
  return contactLabel(c, t)
}
const contactItems = computed(() => [
  { title: t('sm_open_auto'), value: '', props: { subtitle: hasUsable.value ? labelOf(contacts.value.find(c => c.usable)!) : t('sm_open_none') } },
  ...contacts.value.map(c => ({ title: labelOf(c), value: c.key, props: { disabled: !c.usable, subtitle: c.usable ? '' : c.reason } })),
])

const timeFormat = new Intl.DateTimeFormat('vi-VN', { hour: '2-digit', minute: '2-digit', day: '2-digit', month: '2-digit' })
function when(at: string): string {
  return timeFormat.format(new Date(at))
}

async function openComposer() {
  composing.value = true
  error.value = ''
  text.value = ''
  contact.value = ''
  loadingContacts.value = true
  try {
    // Every chat of the customer: picking one outside the mission's scope
    // widens it, as when the person in charge picks it in Zalo.
    const { data } = await api.get(`${base.value}/contacts`, { params: { customer: props.mission.customer_code, alert_group_id: props.mission.alert_group_id || undefined } })
    contacts.value = data.contacts || []
    const chosen = props.mission.opening_contact
    if (chosen && contacts.value.some(c => c.key === chosen && c.usable)) contact.value = chosen
  } catch {
    contacts.value = []
  } finally {
    loadingContacts.value = false
  }
}
async function draftText() {
  drafting.value = true
  error.value = ''
  try {
    const { data } = await api.post(`${base.value}/${props.mission.id}/opening`, { draft: true })
    text.value = data.text || ''
  } catch (e: any) {
    error.value = e?.response?.data?.message || t('sm_open_draft_failed')
  } finally {
    drafting.value = false
  }
}
async function send() {
  sending.value = true
  error.value = ''
  try {
    const { data } = await api.post(`${base.value}/${props.mission.id}/opening`, { contact: contact.value, text: text.value.trim() })
    composing.value = false
    emit('changed', data.mission)
  } catch (e: any) {
    const data = e?.response?.data
    error.value = data?.message || t('sm_open_status_failed')
    if (data?.mission) emit('changed', data.mission)
  } finally {
    sending.value = false
  }
}

// A background send takes a few seconds: look again.
watch(() => props.mission.opening_status, (status) => {
  clearTimeout(poll)
  if (status === 'sending') poll = setTimeout(() => emit('refresh'), 4000)
}, { immediate: true })
onBeforeUnmount(() => clearTimeout(poll))

defineExpose({ openComposer, draftText, send, contacts, contact, text, error })
</script>

<style scoped>
.opening-panel {
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 12px;
  padding: 12px 14px;
}
.bubble {
  display: inline-block;
  max-width: 100%;
  white-space: pre-wrap;
  background: rgba(var(--v-theme-primary), 0.08);
  border-radius: 14px 14px 14px 4px;
  padding: 8px 12px;
  font-size: 0.875rem;
}
.composer {
  border-top: 1px dashed rgba(var(--v-border-color), var(--v-border-opacity));
  padding-top: 12px;
}
</style>
