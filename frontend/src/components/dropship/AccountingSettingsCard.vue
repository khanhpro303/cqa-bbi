<template>
  <v-card class="mb-4" variant="outlined">
    <v-card-title class="d-flex align-center ga-2 text-subtitle-1 font-weight-bold">
      <v-icon icon="mdi-cash-sync" />
      {{ t('dropship_accounting_settings') }}
    </v-card-title>
    <v-card-text>
      <p class="text-body-2 text-medium-emphasis mb-4">{{ t('dropship_accounting_settings_help') }}</p>
      <v-alert v-if="loadError" type="error" variant="tonal" density="compact" class="mb-3">
        {{ t('dropship_accounting_settings_load_error') }}
        <v-btn size="small" variant="text" @click="emit('retry')">{{ t('retry') }}</v-btn>
      </v-alert>
      <v-switch v-model="draft.enabled" color="primary" inset :label="t('dropship_accounting_enabled')"
        :disabled="saving || !loaded" data-testid="accounting-enabled" />
      <v-row v-if="draft.enabled" dense>
        <v-col cols="12" md="8">
          <v-text-field v-model.trim="draft.branch_field" :label="t('dropship_accounting_branch_field')"
            :hint="t('dropship_accounting_branch_field_help')" :rules="branchFieldRules" maxlength="80" persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="draft.branch_id" type="number" min="1" step="1"
            :label="t('dropship_accounting_branch_id')" :rules="branchIDRules" />
        </v-col>
      </v-row>
    </v-card-text>
    <v-card-actions>
      <v-spacer />
      <v-btn color="primary" variant="tonal" :loading="saving" :disabled="!loaded" @click="submit">{{ t('save') }}</v-btn>
    </v-card-actions>
  </v-card>
</template>

<script setup lang="ts">
import { computed, reactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AccountingSettings } from './useAccountingSettings'

const props = defineProps<{ accounting: AccountingSettings; loaded: boolean; loadError: boolean; saving: boolean }>()
const emit = defineEmits<{ save: [settings: AccountingSettings]; retry: [] }>()
const { t } = useI18n()

const draft = reactive<AccountingSettings>({ ...props.accounting })
watch(() => props.loaded, () => Object.assign(draft, props.accounting))

const validField = (value: unknown) => /^[A-Za-z_][A-Za-z0-9_]{0,79}$/.test(String(value || ''))
const validID = (value: unknown) => Number.isSafeInteger(Number(value)) && Number(value) > 0
const branchFieldRules = computed(() => [
  (value: unknown) => validField(value) || t('dropship_accounting_branch_field_invalid'),
])
const branchIDRules = computed(() => [
  (value: unknown) => validID(value) || t('dropship_accounting_branch_id_invalid'),
])

// Switching accounting off keeps the saved branch, not the unsaved edits.
function submit() {
  const branchField = draft.enabled ? draft.branch_field.trim() : props.accounting.branch_field
  const branchID = draft.enabled ? Number(draft.branch_id) : Number(props.accounting.branch_id) || 0
  if (!props.loaded || props.saving || draft.enabled && (!validField(branchField) || !validID(branchID))) return
  emit('save', { enabled: draft.enabled, branch_field: branchField, branch_id: branchID || 0 })
}
</script>
