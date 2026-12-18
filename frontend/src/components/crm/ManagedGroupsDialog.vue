<template>
  <v-dialog
    :model-value="modelValue"
    :max-width="groupId ? 480 : 680"
    :persistent="saving"
    aria-labelledby="crm-managed-groups-title"
    @update:model-value="emit('update:modelValue', $event)"
    @after-leave="emit('afterLeave')"
  >
    <v-card class="cqa-dialog">
      <v-card-title id="crm-managed-groups-title">
        <v-icon :color="groupId && !willAssign ? 'warning' : 'primary'">
          {{ groupId && !willAssign ? 'mdi-briefcase-minus-outline' : 'mdi-briefcase-account-outline' }}
        </v-icon>
        {{ t(groupId ? (willAssign ? 'crm_managed_group_quick_title' : 'crm_managed_group_quick_remove_title') : 'crm_managed_groups_title') }}
      </v-card-title>
      <v-card-subtitle v-if="!groupId" class="text-wrap pb-2">
        {{ t(willAssign ? 'crm_managed_groups_subtitle' : 'crm_managed_groups_remove_subtitle') }}
      </v-card-subtitle>
      <v-card-text>
        <v-alert v-if="error || (groupId && !quickGroup)" type="error" variant="tonal" density="compact" class="mb-4" role="alert">
          {{ error || t('crm_managed_groups_unavailable_group') }}
        </v-alert>

        <p v-if="quickGroup" class="text-body-1 font-weight-medium" style="overflow-wrap: anywhere">
          {{ quickGroup.name }}
        </p>
        <template v-if="!groupId">
          <v-btn-toggle
            v-model="mode"
            mandatory
            color="primary"
            variant="outlined"
            divided
            class="mb-4 managed-groups-mode"
            :aria-label="t('crm_managed_groups_mode')"
          >
            <v-btn value="add" prepend-icon="mdi-tag-plus-outline">
              {{ t('crm_managed_groups_add') }}
            </v-btn>
            <v-btn value="remove" prepend-icon="mdi-tag-minus-outline">
              {{ t('crm_managed_groups_remove') }}
            </v-btn>
          </v-btn-toggle>

          <v-autocomplete
            v-model="selectedGroupIds"
            :items="availableGroups"
            item-title="name"
            item-value="id"
            :label="t('crm_managed_groups_select')"
            :hint="t('crm_managed_groups_select_hint')"
            persistent-hint
            multiple
            chips
            closable-chips
            clearable
            :disabled="saving"
            :error-messages="selectionError"
            :no-data-text="t(willAssign ? 'crm_managed_groups_empty' : 'crm_managed_groups_remove_empty')"
            data-testid="managed-groups-select"
          >
            <template #item="{ props: itemProps, item }">
              <v-list-item v-bind="itemProps" :subtitle="groupSubtitle(item.id)" />
            </template>
          </v-autocomplete>
        </template>

        <v-alert v-if="!groupId || quickGroup" type="info" variant="tonal" density="compact" class="mt-4">
          {{ t(willAssign ? 'crm_managed_groups_add_note' : 'crm_managed_groups_remove_note') }}
        </v-alert>
      </v-card-text>
      <v-card-actions>
        <span v-if="!groupId" class="text-caption text-medium-emphasis ms-2" aria-live="polite">
          {{ selectedGroupIds.length }}/20
        </span>
        <v-spacer />
        <v-btn variant="text" :disabled="saving" @click="emit('update:modelValue', false)">{{ t('cancel') }}</v-btn>
        <v-btn
          color="primary"
          variant="flat"
          :loading="saving"
          :disabled="groupIdsToSave.length === 0 || groupIdsToSave.length > 20"
          data-testid="managed-groups-save"
          @click="save"
        >
          {{ t(willAssign ? 'crm_managed_groups_apply' : 'crm_managed_groups_remove_apply') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'

interface ManagedGroup {
  id: string
  name: string
  zalo_group_id?: string | null
  needs_management?: boolean
  needs_management_explicit?: boolean
}

interface ManagementResult {
  updated: number
  pending_roster: number
}

const props = defineProps<{
  modelValue: boolean
  tenantId: string
  groups: ManagedGroup[]
  groupId?: string | null
}>()
const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  saved: [result: ManagementResult]
  afterLeave: []
}>()
const { t } = useI18n()
const mode = ref<'add' | 'remove'>('add')
const selectedGroupIds = ref<string[]>([])
const saving = ref(false)
const error = ref('')
let requestVersion = 0

const quickGroup = computed(() => props.groupId
  ? props.groups.find(group => group.id === props.groupId && (!!group.zalo_group_id || !!group.needs_management_explicit))
  : undefined)
const groupIdsToSave = computed(() => {
  if (quickGroup.value) return [quickGroup.value.id]
  return props.groupId ? [] : selectedGroupIds.value
})
const willAssign = computed(() => mode.value === 'add')
const availableGroups = computed(() => props.groups
  .filter(group => (mode.value === 'add' ? !!group.zalo_group_id : !!group.needs_management_explicit))
  .sort((left, right) => left.name.localeCompare(right.name, 'vi')))

const selectionError = computed(() => selectedGroupIds.value.length > 20
  ? t('crm_managed_groups_limit')
  : '')

function groupSubtitle(groupId: string) {
  const group = props.groups.find(candidate => candidate.id === groupId)
  if (!group) return ''
  return group.needs_management_explicit
    ? t('crm_managed_groups_direct')
    : group.needs_management
      ? t('crm_managed_groups_inherited')
      : t('crm_managed_groups_not_set')
}

function reset() {
  requestVersion++
  saving.value = false
  error.value = ''
  selectedGroupIds.value = []
  if (props.modelValue) {
    mode.value = props.groupId && quickGroup.value?.needs_management_explicit ? 'remove' : 'add'
  }
}

async function save() {
  const groupIds = groupIdsToSave.value
  if (saving.value || groupIds.length === 0 || groupIds.length > 20) return
  const version = ++requestVersion
  const tenant = props.tenantId
  saving.value = true
  error.value = ''
  try {
    const { data } = await api.post<ManagementResult>(`/tenants/${tenant}/crm/groups/management`, {
      group_ids: groupIds,
      needs_management: willAssign.value,
    })
    if (version !== requestVersion || tenant !== props.tenantId) return
    emit('saved', {
      updated: Number(data?.updated || 0),
      pending_roster: Number(data?.pending_roster || 0),
    })
    emit('update:modelValue', false)
  } catch (cause: any) {
    if (version !== requestVersion) return
    const code = cause?.response?.data?.error
    error.value = t(code === 'crm_group_not_found' ? 'crm_managed_groups_unavailable_group' : 'crm_managed_groups_error')
  } finally {
    if (version === requestVersion) saving.value = false
  }
}

watch(() => [props.modelValue, props.tenantId, props.groupId], reset, { immediate: true })
watch(quickGroup, (next, prev) => {
  if (props.modelValue && props.groupId && next && !prev) {
    mode.value = next.needs_management_explicit ? 'remove' : 'add'
  }
})
watch(mode, () => {
  selectedGroupIds.value = []
  error.value = ''
})
</script>

<style scoped>
.managed-groups-mode {
  max-width: 100%;
}

@media (max-width: 599px) {
  .managed-groups-mode {
    display: grid;
    width: 100%;
  }
}
</style>
