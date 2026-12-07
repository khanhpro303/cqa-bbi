<template>
  <v-card v-if="settings?.available" class="pa-4 mb-4" data-testid="sales-assignment-session-settings">
    <div class="d-flex align-center flex-wrap ga-2 mb-3">
      <div>
        <div class="text-subtitle-1 font-weight-bold">
          <v-icon start size="small">mdi-clipboard-account-outline</v-icon>
          {{ $t('personal_zalo_sales_assignment_title') }}
        </div>
        <div class="text-body-2 text-medium-emphasis">
          {{ $t('personal_zalo_sales_assignment_agent', { name: settings.sales_agent?.name || '' }) }}
        </div>
      </div>
      <v-spacer />
      <v-chip size="small" :color="draft.enabled ? 'success' : 'grey'" variant="tonal">
        {{ $t(draft.enabled ? 'enabled' : 'disabled') }}
      </v-chip>
    </div>

    <v-alert type="info" variant="tonal" density="compact" class="mb-4">
      {{ $t('personal_zalo_sales_assignment_flow_hint') }}
    </v-alert>
    <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-4">{{ error }}</v-alert>

    <v-switch v-model="draft.enabled" :label="$t('personal_zalo_sales_assignment_enabled')"
      :hint="$t('personal_zalo_sales_assignment_enabled_hint')" :readonly="readonly" persistent-hint color="primary"
      data-testid="sales-assignment-enabled" class="mb-3" />
    <v-text-field v-model="draft.trigger_phrase" :label="$t('personal_zalo_sales_assignment_trigger')"
      :hint="$t('personal_zalo_sales_assignment_trigger_hint')" :readonly="readonly"
      :error-messages="triggerError" persistent-hint counter="200" maxlength="200" data-testid="sales-assignment-trigger" class="mb-3" />
    <v-text-field v-model.number="draft.session_timeout_minutes" :label="$t('personal_zalo_sales_assignment_timeout')"
      :hint="$t('personal_zalo_sales_assignment_timeout_hint')" :readonly="readonly"
      :error-messages="timeoutError" type="number" min="1" max="120" persistent-hint data-testid="sales-assignment-timeout" />

    <div v-if="!readonly" class="d-flex justify-end mt-4">
      <v-btn color="primary" :loading="saving" :disabled="!valid" data-testid="sales-assignment-save" @click="save">{{ $t('save') }}</v-btn>
    </div>
  </v-card>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'

interface SalesAssignmentSessionSettings {
  available: boolean
  sales_agent?: { id: string; name: string }
  enabled: boolean
  trigger_phrase: string
  session_timeout_minutes: number
}

const props = defineProps<{ tenantId: string; channelId: string; readonly?: boolean }>()
const emit = defineEmits<{ saved: [] }>()
const { t } = useI18n()
const settings = ref<SalesAssignmentSessionSettings | null>(null)
const saving = ref(false)
const error = ref('')
const draft = reactive({ enabled: false, trigger_phrase: '', session_timeout_minutes: 30 })
const endpoint = computed(() => `/tenants/${props.tenantId}/channels/${props.channelId}/sales-assignment-session`)
const triggerLength = computed(() => [...draft.trigger_phrase.trim()].length)
const triggerError = computed(() => triggerLength.value < 3 || triggerLength.value > 200 ? t('personal_zalo_sales_assignment_trigger_required') : '')
const timeoutError = computed(() => !Number.isInteger(draft.session_timeout_minutes) || draft.session_timeout_minutes < 1 || draft.session_timeout_minutes > 120
  ? t('personal_zalo_sales_assignment_timeout_invalid') : '')
const valid = computed(() => !triggerError.value && !timeoutError.value)

function applySettings(value: SalesAssignmentSessionSettings) {
  settings.value = value
  draft.enabled = value.enabled
  draft.trigger_phrase = value.trigger_phrase
  draft.session_timeout_minutes = value.session_timeout_minutes
}

async function load() {
  error.value = ''
  try {
    const { data } = await api.get<SalesAssignmentSessionSettings>(endpoint.value)
    applySettings(data)
  } catch {
    settings.value = null
  }
}

async function save() {
  if (props.readonly || !valid.value) return
  saving.value = true
  error.value = ''
  try {
    const { data } = await api.patch<SalesAssignmentSessionSettings>(endpoint.value, {
      enabled: draft.enabled,
      trigger_phrase: draft.trigger_phrase.trim(),
      session_timeout_minutes: draft.session_timeout_minutes,
    })
    applySettings(data)
    emit('saved')
  } catch (err: any) {
    error.value = err.response?.status === 422
      ? t('personal_zalo_sales_assignment_invalid_error')
      : t('personal_zalo_sales_assignment_save_error')
  } finally {
    saving.value = false
  }
}

onMounted(load)
defineExpose({ draft, load, save, settings })
</script>
