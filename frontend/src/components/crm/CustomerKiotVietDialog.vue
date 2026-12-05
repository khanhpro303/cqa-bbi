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
        <v-autocomplete
          :model-value="branchId"
          :items="branchItems"
          item-title="title"
          item-value="id"
          :disabled="saving || loadingBranches || !effectivelyManaged || !!branchLoadError"
          :loading="loadingBranches"
          :label="t('kiotviet_branch')"
          :hint="effectivelyManaged ? t('kiotviet_branch_hint') : t('kiotviet_branch_disabled_hint')"
          :no-data-text="t('kiotviet_branch_empty')"
          persistent-hint
          clearable
          autocomplete="off"
          @update:model-value="onBranchSelectionChanged"
        />
        <v-alert v-if="branchLoadError" type="warning" variant="tonal" density="compact" class="mt-3">
          {{ branchLoadError }}
          <template #append>
            <v-btn size="small" variant="text" :disabled="saving" @click="loadBranches">{{ t('retry') }}</v-btn>
          </template>
        </v-alert>
        <v-alert v-if="effectivelyManaged && !branchId && !loadingBranches && !branchLoadError" type="info" variant="tonal" density="compact" class="mt-3">
          {{ t('kiotviet_customer_pending_link') }}
        </v-alert>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" :disabled="saving" @click="emit('update:modelValue', false)">{{ t('cancel') }}</v-btn>
        <v-btn color="primary" :loading="saving" :disabled="saveDisabled" @click="save">{{ t('save') }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'

interface ManagedCustomer {
  id: string
  name?: string
  needs_management?: boolean
  managed_via_group?: boolean
}

interface KiotVietBranch {
  id: number
  name: string
  code: string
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
const branchId = ref<number | null>(null)
const branches = ref<KiotVietBranch[]>([])
const branchRevision = ref('')
const branchSelectionChanged = ref(false)
const loadingBranches = ref(false)
const branchLoadError = ref('')
const saving = ref(false)
const error = ref('')
let requestVersion = 0
const effectivelyManaged = computed(() => needsManagement.value || !!props.customer?.managed_via_group)
const branchItems = computed(() => {
  return branches.value.map(branch => ({
    ...branch,
    title: `${branch.name} (${branch.code})`,
  }))
})
const saveDisabled = computed(() => {
  if (saving.value) return true
  return effectivelyManaged.value && loadingBranches.value
})

function reset() {
  requestVersion++
  saving.value = false
  loadingBranches.value = false
  error.value = ''
  branchLoadError.value = ''
  branches.value = []
  branchRevision.value = ''
  branchSelectionChanged.value = false
  needsManagement.value = !!props.customer?.needs_management
  branchId.value = null
  if (props.modelValue && effectivelyManaged.value) void loadBranches()
}

async function loadBranches() {
  if (!props.modelValue || !effectivelyManaged.value || loadingBranches.value) return
  const version = requestVersion
  const tenant = props.tenantId
  loadingBranches.value = true
  branchLoadError.value = ''
  try {
    const { data } = await api.get<{ branches: KiotVietBranch[]; revision: string; assigned_branch_id?: number }>(
      `/tenants/${tenant}/crm/kiotviet/branches`,
      { params: { customer_id: props.customer?.id } },
    )
    if (version !== requestVersion || tenant !== props.tenantId) return
    branches.value = Array.isArray(data.branches) ? data.branches : []
    branchRevision.value = data.revision || ''
    branchId.value = data.assigned_branch_id || null
    branchSelectionChanged.value = false
  } catch (cause) {
    if (version === requestVersion) branchLoadError.value = branchErrorMessage(cause)
  } finally {
    if (version === requestVersion) loadingBranches.value = false
  }
}

function onBranchSelectionChanged(value: number | null) {
  branchId.value = value || null
  branchSelectionChanged.value = true
}

function branchErrorMessage(cause: any) {
  const code = String(cause?.response?.data?.error || '')
  if (['kiotviet_not_connected', 'kiotviet_unavailable', 'kiotviet_invalid_credentials'].includes(code)) {
    return t(`kiotviet_error_${code}`)
  }
  return t('kiotviet_branch_load_error')
}

function errorMessage(cause: any) {
  const code = String(cause?.response?.data?.error || '')
  const known = new Set([
    'kiotviet_not_connected', 'kiotviet_unavailable',
    'kiotviet_invalid_credentials', 'kiotviet_branch_not_found', 'kiotviet_branch_in_use', 'invalid_request',
    'kiotviet_configuration_changed',
  ])
  return known.has(code) ? t(`kiotviet_error_${code}`) : t('kiotviet_error_unknown')
}

async function save() {
  if (!props.customer || saveDisabled.value) return
  const version = ++requestVersion
  const tenant = props.tenantId
  const customerId = props.customer.id
  const effectivelyManaged = needsManagement.value || !!props.customer.managed_via_group
  const update: { needs_management: boolean; kiotviet_branch_id?: number; kiotviet_branch_revision?: string } = {
    needs_management: needsManagement.value,
  }
  if (!effectivelyManaged) {
    update.kiotviet_branch_id = 0
  } else if (branchSelectionChanged.value) {
    update.kiotviet_branch_id = branchId.value || 0
    if (update.kiotviet_branch_id > 0) update.kiotviet_branch_revision = branchRevision.value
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
  if (enabled && props.modelValue && !branches.value.length && !loadingBranches.value) void loadBranches()
})
</script>
