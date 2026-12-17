<template>
  <v-dialog :model-value="modelValue" max-width="520" @update:model-value="(open: boolean) => $emit('update:modelValue', open)">
    <v-card data-testid="retention-dialog">
      <v-card-title class="text-h6">{{ $t('as_retention_title') }}</v-card-title>
      <v-card-text>
        <v-progress-linear v-if="loading" indeterminate color="primary" class="mb-3" />
        <v-alert v-if="loadError" type="error" variant="tonal" density="compact" class="mb-3">{{ loadError }}</v-alert>
        <template v-if="view">
          <div class="text-body-2 text-medium-emphasis mb-4">{{ $t('as_retention_intro') }}</div>
          <v-text-field
            v-model.number="form.steps_days"
            type="number"
            :min="1"
            :max="view.max_days"
            :label="$t('as_retention_steps')"
            :hint="$t('as_retention_steps_hint', { n: view.default.steps_days })"
            persistent-hint
            :readonly="!canEdit"
            density="compact"
            variant="outlined"
            class="mb-3"
            data-testid="retention-steps"
          />
          <v-text-field
            v-model.number="form.runs_days"
            type="number"
            :min="1"
            :max="view.max_days"
            :label="$t('as_retention_runs')"
            :hint="$t('as_retention_runs_hint', { n: view.default.runs_days })"
            persistent-hint
            :readonly="!canEdit"
            density="compact"
            variant="outlined"
            class="mb-3"
            data-testid="retention-runs"
          />
          <div class="text-caption text-medium-emphasis">{{ view.custom ? $t('as_retention_custom') : $t('as_retention_default_used') }}</div>
          <v-alert v-if="invalid && canEdit" type="warning" variant="tonal" density="compact" class="mt-3" data-testid="retention-invalid">
            {{ $t('as_retention_invalid', { max: view.max_days }) }}
          </v-alert>
        </template>
      </v-card-text>
      <v-card-actions>
        <v-btn v-if="canEdit && view?.custom" variant="text" :disabled="saving" data-testid="retention-reset" @click="save(true)">{{ $t('as_retention_reset') }}</v-btn>
        <v-spacer />
        <v-btn variant="text" @click="$emit('update:modelValue', false)">{{ canEdit ? $t('cancel') : $t('as_close') }}</v-btn>
        <v-btn v-if="canEdit" color="primary" variant="flat" :loading="saving" :disabled="!view || invalid" data-testid="retention-save" @click="save(false)">
          {{ $t('save') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import type { RetentionView } from './types'

const props = defineProps<{ modelValue: boolean, tenantId: string, canEdit: boolean }>()
const emit = defineEmits<{
  (event: 'update:modelValue', open: boolean): void
  (event: 'notify', text: string, color?: string): void
}>()
const { t } = useI18n()

const view = ref<RetentionView | null>(null)
const form = reactive({ steps_days: 0, runs_days: 0 })
const loading = ref(false)
const saving = ref(false)
const loadError = ref('')

function url(): string {
  return `/tenants/${props.tenantId}/agent-sessions/retention`
}

function show(data: RetentionView) {
  view.value = data
  form.steps_days = data.policy.steps_days
  form.runs_days = data.policy.runs_days
}

// The same bounds the API checks: whole days within max, runs kept at
// least as long as their steps.
const invalid = computed(() => {
  const max = view.value?.max_days || 0
  const ok = (days: number) => Number.isInteger(days) && days >= 1 && days <= max
  return !ok(form.steps_days) || !ok(form.runs_days) || form.runs_days < form.steps_days
})

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const { data } = await api.get<RetentionView>(url())
    show(data)
  } catch {
    loadError.value = t('as_retention_load_failed')
  } finally {
    loading.value = false
  }
}

// Saves the form, or with reset goes back to the server's defaults.
async function save(reset: boolean) {
  if (saving.value || (!reset && invalid.value)) return
  saving.value = true
  try {
    const body = reset ? { steps_days: 0, runs_days: 0 } : { steps_days: form.steps_days, runs_days: form.runs_days }
    const { data } = await api.put<RetentionView>(url(), body)
    show(data)
    emit('notify', t('as_retention_saved'), 'success')
    emit('update:modelValue', false)
  } catch {
    emit('notify', t('as_retention_failed'), 'error')
  } finally {
    saving.value = false
  }
}

watch(() => props.modelValue, open => { if (open) void load() }, { immediate: true })

defineExpose({ view, form, invalid, load, save })
</script>
