<template>
  <v-dialog :model-value="modelValue" max-width="560" :persistent="saving" @update:model-value="emit('update:modelValue', $event)">
    <v-card>
      <v-card-title class="d-flex align-center ga-2">
        <v-icon color="primary">mdi-store-account-outline</v-icon>
        {{ t('kiotviet_customer_title') }}
      </v-card-title>
      <v-card-subtitle v-if="customer" class="pb-2">{{ customer.name }}</v-card-subtitle>
      <v-card-text>
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-4">
          {{ error }}
        </v-alert>
        <v-switch
          v-model="needsManagement"
          :disabled="saving"
          :label="t('kiotviet_needs_management')"
          :hint="t('kiotviet_needs_management_direct_hint')"
          persistent-hint
          color="primary"
          class="mb-4"
        />
        <v-alert
          v-if="customer?.managed_via_group"
          type="info"
          variant="tonal"
          density="compact"
          class="mb-4"
          data-testid="managed-via-group-note"
        >
          {{ t('kiotviet_managed_via_group_note') }}
        </v-alert>
        <v-text-field
          v-model="customerCode"
          :disabled="saving || (!needsManagement && !customer?.managed_via_group)"
          :label="t('kiotviet_customer_code')"
          :hint="needsManagement || customer?.managed_via_group ? t('kiotviet_customer_code_hint') : t('kiotviet_customer_code_disabled_hint')"
          persistent-hint
          autocomplete="off"
        />
        <v-alert v-if="(needsManagement || customer?.managed_via_group) && !customerCode.trim()" type="info" variant="tonal" density="compact" class="mt-3">
          {{ t('kiotviet_customer_pending_link') }}
        </v-alert>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" :disabled="saving" @click="emit('update:modelValue', false)">{{ t('cancel') }}</v-btn>
        <v-btn color="primary" :loading="saving" @click="save">{{ t('save') }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'

interface ManagedCustomer {
  id: string
  name?: string
  needs_management?: boolean
  managed_via_group?: boolean
  kiotviet_customer_code?: string
}

const props = defineProps<{
  modelValue: boolean
  tenantId: string
  customer: ManagedCustomer | null
}>()
const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  saved: [customer: ManagedCustomer]
}>()
const { t } = useI18n()
const needsManagement = ref(false)
const customerCode = ref('')
const saving = ref(false)
const error = ref('')
let requestVersion = 0

function reset() {
  requestVersion++
  saving.value = false
  error.value = ''
  needsManagement.value = !!props.customer?.needs_management
  customerCode.value = props.customer?.kiotviet_customer_code || ''
}

function errorMessage(cause: any) {
  const code = String(cause?.response?.data?.error || '')
  const known = new Set([
    'kiotviet_not_connected', 'kiotviet_customer_not_found', 'kiotviet_unavailable',
    'kiotviet_invalid_credentials', 'invalid_request', 'kiotviet_configuration_changed',
  ])
  return known.has(code) ? t(`kiotviet_error_${code}`) : t('kiotviet_error_unknown')
}

async function save() {
  if (!props.customer || saving.value) return
  const version = ++requestVersion
  const tenant = props.tenantId
  const customerId = props.customer.id
  const effectivelyManaged = needsManagement.value || !!props.customer.managed_via_group
  const update = {
    needs_management: needsManagement.value,
    kiotviet_customer_code: effectivelyManaged ? customerCode.value.trim() : '',
  }
  saving.value = true
  error.value = ''
  try {
    const { data } = await api.put<ManagedCustomer>(
      `/tenants/${tenant}/crm/customers/${customerId}/kiotviet`,
      update,
    )
    if (version !== requestVersion || tenant !== props.tenantId || customerId !== props.customer?.id) return
    emit('saved', {
      ...props.customer,
      ...update,
      ...data,
    })
    emit('update:modelValue', false)
  } catch (cause) {
    if (version === requestVersion) error.value = errorMessage(cause)
  } finally {
    if (version === requestVersion) saving.value = false
  }
}

watch(() => [props.modelValue, props.tenantId, props.customer?.id], reset, { immediate: true })
watch(needsManagement, enabled => {
  if (!enabled && !props.customer?.managed_via_group) customerCode.value = ''
})
</script>
