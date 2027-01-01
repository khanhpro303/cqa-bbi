<template>
  <form class="work-due-editor" data-testid="work-due-editor" @submit.prevent="save(value)">
    <p v-if="suggested" class="work-due-editor-note">
      <v-icon size="14">mdi-creation-outline</v-icon>
      <span>{{ reason ? $t('iw_due_ai_reason', { reason }) : $t('iw_due_ai_hint') }}</span>
    </p>
    <template v-if="editable">
      <v-text-field v-model="value" type="datetime-local" :min="min" :label="$t('iw_due')" variant="outlined" density="compact"
        hide-details="auto" :error-messages="error ? [error] : []" :disabled="saving" data-testid="work-due-input" />
      <p class="work-due-editor-hint">{{ $t('iw_due_edit_hint') }}</p>
      <div class="work-due-editor-actions">
        <v-btn v-if="dueAt" variant="text" size="small" color="error" :disabled="saving" data-testid="work-due-remove" @click="save('')">{{ $t('iw_due_remove') }}</v-btn>
        <v-spacer />
        <v-btn variant="text" size="small" :disabled="saving" @click="$emit('cancel')">{{ $t('cancel') }}</v-btn>
        <v-btn type="submit" color="primary" variant="flat" size="small" :loading="saving" :disabled="!value || value === initial" data-testid="work-due-save">{{ $t('iw_due_save') }}</v-btn>
      </div>
    </template>
  </form>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { isAxiosError } from 'axios'
import api from '../../api'
import { dateTimeInputValue, type CustomerCase } from './labels'

const props = defineProps<{
  tenantId: string
  workId: string
  /** The version of assigned work; 0 for work a bot recorded. */
  version: number
  dueAt?: string | null
  dueSource?: string
  reason?: string
  editable: boolean
}>()
const emit = defineEmits<{ saved: [work: CustomerCase]; cancel: [] }>()

const { t } = useI18n()
const seen = props.dueAt || ''
const initial = dateTimeInputValue(seen)
const value = ref(initial)
const min = dateTimeInputValue(new Date().toISOString())
const saving = ref(false), error = ref('')
const suggested = computed(() => Boolean(props.dueAt) && props.dueSource === 'ai')

defineExpose({ dirty: computed(() => props.editable && value.value !== initial) })

async function save(input: string) {
  if (saving.value || !props.editable) return
  saving.value = true
  error.value = ''
  const due_at = input ? new Date(input).toISOString() : ''
  try {
    const { data } = props.version
      ? await api.patch(`/tenants/${props.tenantId}/managed-internal-work/${props.workId}`, { version: props.version, due_at })
      : await api.patch(`/tenants/${props.tenantId}/internal-work/${props.workId}`, { due_at, seen_due_at: seen })
    emit('saved', data.item || data.case)
  } catch (failure) {
    const body = isAxiosError(failure) ? failure.response : undefined
    error.value = body?.status === 409 ? t('iw_due_conflict')
      : typeof body?.data?.message === 'string' && body.data.message ? body.data.message : t('iw_due_save_failed')
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.work-due-editor { display: grid; gap: 8px; }
.work-due-editor-note { display: flex; align-items: flex-start; gap: 6px; margin: 0; font-size: 0.8125rem; line-height: 1.4; overflow-wrap: anywhere; }
.work-due-editor-note .v-icon { margin-block-start: 2px; color: rgb(var(--v-theme-primary)); }
.work-due-editor-hint { margin: 0; font-size: 0.75rem; line-height: 1.4; color: rgba(var(--v-theme-on-surface), 0.66); }
.work-due-editor-actions { display: flex; align-items: center; gap: 4px; }
</style>
