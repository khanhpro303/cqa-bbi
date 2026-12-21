<template>
  <div data-testid="complaint-case-settings">
    <v-alert type="info" variant="tonal" density="compact" class="mb-4">
      {{ $t(channelType === 'personal_zalo_import' ? 'personal_zalo_complaint_settings_desc' : 'zalo_oa_complaint_settings_desc') }}
    </v-alert>
    <v-switch
      v-model="settings.complaint_cases"
      :label="$t('complaint_cases_switch')"
      :hint="$t(channelType === 'personal_zalo_import' ? 'personal_zalo_complaint_cases_switch_hint' : 'complaint_cases_switch_hint')"
      persistent-hint
      density="compact"
      color="primary"
      :data-testid="channelType === 'personal_zalo_import' ? 'personal-zalo-complaint-cases' : 'complaint-cases'"
    />
    <template v-if="settings.complaint_cases">
      <v-text-field
        v-model.number="settings.complaint_resolved_days"
        type="number"
        min="1"
        :max="MAX_COMPLAINT_RESOLVED_DAYS"
        :label="$t('complaint_resolved_days')"
        :hint="$t('complaint_resolved_days_hint')"
        persistent-hint
        density="compact"
        class="mt-3"
        style="max-width: 320px"
        :data-testid="channelType === 'personal_zalo_import' ? 'personal-zalo-complaint-resolved-days' : 'complaint-resolved-days'"
      />
    </template>
    <template v-if="settings.complaint_cases || selectedFallbackGroup || settings.complaint_streams.length">
      <div v-if="channelType === 'personal_zalo_import' && personalAlertGroups.status === 'unavailable' && groupOptions.length" class="text-caption">
        {{ $t('personal_zalo_alert_groups_load_error') }}
      </div>
      <v-select
        :model-value="selectedFallbackGroup"
        :items="alertGroupChoices"
        :loading="loadingGroups || (channelType === 'personal_zalo_import' && personalAlertGroups.status === 'loading')"
        :no-data-text="$t(groupOptionsMessage)"
        :label="$t('complaint_fallback_group')"
        :hint="$t('complaint_fallback_group_hint')"
        persistent-hint
        clearable
        data-testid="complaint-fallback-group"
        class="mt-3"
        @update:model-value="selectFallbackGroup"
      />
      <ComplaintStreams
        v-model="settings.complaint_streams"
        :group-options="alertGroupChoices"
        :loading-groups="loadingGroups || (channelType === 'personal_zalo_import' && personalAlertGroups.status === 'loading')"
        :no-groups-text="$t(groupOptionsMessage)"
      />
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import ComplaintStreams from './ComplaintStreams.vue'
import {
  personalZaloGroupChoicePrefix,
  personalZaloGroupChoices,
  internalZaloGroupOptions,
  type PersonalZaloAlertGroupDirectory,
  type PersonalZaloHandoverGroup,
} from './personalZaloGroupSettings'
import { MAX_COMPLAINT_RESOLVED_DAYS, type ComplaintStream } from './zaloGroupSettings'

const props = defineProps<{
  tenantId: string
  channelId: string
  channelType: 'zalo_oa' | 'personal_zalo_import'
  personalAlertGroups: PersonalZaloAlertGroupDirectory
}>()
const { t } = useI18n()
const settings = defineModel<{
  complaint_cases: boolean
  complaint_resolved_days: number
  complaint_fallback_group_id: string
  complaint_fallback_personal_zalo_group_id: string
  complaint_streams: ComplaintStream[]
}>({ required: true })
const groupOptions = ref<Array<{ title: string; value: string }>>([])
const loadingGroups = ref(true)
const groupLoadError = ref(false)
const alertGroupChoices = computed(() => props.channelType === 'personal_zalo_import'
  ? [
    ...personalZaloGroupChoices(props.personalAlertGroups.groups, name => t('personal_zalo_alert_group_option', { name })),
    ...groupOptions.value,
  ]
  : groupOptions.value)
const selectedFallbackGroup = computed(() => settings.value.complaint_fallback_personal_zalo_group_id
  ? personalZaloGroupChoicePrefix + settings.value.complaint_fallback_personal_zalo_group_id
  : settings.value.complaint_fallback_group_id || null)
const groupOptionsMessage = computed(() => {
  const personalStatus = props.channelType === 'personal_zalo_import' ? props.personalAlertGroups.status : 'ready'
  if (loadingGroups.value || personalStatus === 'loading') return 'loading'
  if (groupLoadError.value || personalStatus === 'unavailable') return 'complaint_stream_groups_load_error'
  return props.channelType === 'personal_zalo_import'
    ? 'personal_zalo_handover_no_groups'
    : 'complaint_stream_no_groups'
})

function selectFallbackGroup(value: string | null) {
  const personal = value?.startsWith(personalZaloGroupChoicePrefix) ? value : ''
  settings.value.complaint_fallback_personal_zalo_group_id = personal.slice(personalZaloGroupChoicePrefix.length)
  settings.value.complaint_fallback_group_id = personal ? '' : value || ''
}

onMounted(async () => {
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/crm/groups`)
    groupOptions.value = internalZaloGroupOptions(
      Array.isArray(data) ? data as PersonalZaloHandoverGroup[] : [], props.channelType, props.channelId,
    )
  } catch {
    groupLoadError.value = true
  } finally {
    loadingGroups.value = false
  }
})
</script>
