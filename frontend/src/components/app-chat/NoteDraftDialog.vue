<!--
  A note for the second brain that was drafted on Zalo and is too long to read there, is for customers,
  or changes who reads it. The bot sends its person a link; the card is the one of the in-app chat.
-->
<template>
  <v-dialog :model-value="!!draftId" max-width="640" :fullscreen="smAndDown" persistent scrollable>
    <v-card class="note-draft">
      <v-card-title class="note-draft__title">{{ $t('apc_note_title') }}</v-card-title>
      <v-card-text>
        <div v-if="loading" class="text-center pa-4"><v-progress-circular indeterminate color="primary" /></div>
        <v-alert v-else-if="error" type="error" variant="tonal" density="compact" data-testid="note-draft-error">{{ error }}</v-alert>
        <template v-else-if="action">
          <p v-if="waits" class="note-draft__ask">{{ $t('apc_note_ask') }}</p>
          <ChatAction :action="action" />
          <p v-if="!['pending', 'executing'].includes(action.status)" class="note-draft__ask">{{ $t('apc_note_back') }}</p>
        </template>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" data-testid="note-draft-close" @click="$emit('close')">{{ $t('at_close') }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, provide, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useDisplay } from 'vuetify'
import api from '../../api'
import { CHAT_HERE, type AppChatStore } from '../../stores/appChat'
import { useAuthStore } from '../../stores/auth'
import ChatAction from './ChatAction.vue'
import type { ChatAction as Action } from './types'

const props = defineProps<{ tenantId: string; draftId: string }>()
defineEmits<{ close: [] }>()

const { t, te } = useI18n()
const { smAndDown } = useDisplay()
const auth = useAuthStore()
const action = ref<Action | null>(null)
const loading = ref(false)
const error = ref('')
/** Out of time, the card itself says so. */
const waits = computed(() => action.value?.status === 'pending' && Date.parse(action.value.expires_at) > Date.now())

const path = (id: string) => `/tenants/${props.tenantId}/second-brain/drafts/${encodeURIComponent(id)}`
function problem(e: any): string {
  const status = e?.response?.status
  if ([403, 404].includes(status)) return t('apc_note_not_found', { account: auth.user?.email || '' })
  const { error: code, message } = e?.response?.data ?? {}
  return message || (code && te(`apc_err_${code}`) ? t(`apc_err_${code}`) : t('apc_note_failed'))
}

/** Answers "" when it went through, else a code the card has words for. */
async function act(id: string, what: 'confirm' | 'dismiss'): Promise<string> {
  const shown = action.value
  if (!shown || shown.id !== id) return ''
  if (what === 'confirm') action.value = { ...shown, status: 'executing' }
  try {
    const { data } = await api.post<{ action: Action }>(`${path(id)}/${what}`)
    if (props.draftId === id) action.value = data.action
    return ''
  } catch (e: any) {
    if (props.draftId !== id) return ''
    if ([403, 404, 409].includes(e?.response?.status)) {
      error.value = problem(e)
      return ''
    }
  }
  // No answer: it may have been saved. The server knows.
  try {
    action.value = (await api.get<{ action: Action }>(path(id))).data.action
  } catch {
    action.value = shown
  }
  return 'try_again'
}
// The card presses the chat it is part of: here that is this draft.
provide(CHAT_HERE, { confirm: (id: string) => act(id, 'confirm'), dismiss: (id: string) => act(id, 'dismiss') } as unknown as AppChatStore)

watch(() => [props.tenantId, props.draftId], async ([, id]) => {
  action.value = null
  error.value = ''
  if (!id) return
  loading.value = true
  try {
    const { data } = await api.get<{ action: Action }>(path(id))
    if (props.draftId === id) action.value = data.action
  } catch (e) {
    if (props.draftId === id) error.value = problem(e)
  } finally {
    if (props.draftId === id) loading.value = false
  }
}, { immediate: true })
</script>

<style scoped>
.note-draft { --chat-error: rgb(var(--v-theme-error)); }
.note-draft__title { white-space: normal; }
.note-draft__ask { margin: 0 0 12px; }
.chat-action + .note-draft__ask { margin: 12px 0 0; }
/* All of the note is there to be read before it is saved. */
.note-draft :deep(.chat-action__body) { max-height: 48vh; }
</style>
