<template>
  <div>
    <v-alert type="info" variant="tonal" density="compact" class="mb-4">
      {{ $t('personal_zalo_group_reply_desc') }}
    </v-alert>

    <v-switch
      v-model="settings.personal_zalo_group_reply_enabled"
      :label="$t('personal_zalo_group_reply_enabled')"
      :hint="$t('personal_zalo_group_reply_enabled_hint')"
      persistent-hint
      density="compact"
      color="primary"
      data-testid="personal-zalo-group-reply-enabled"
    />

    <div class="text-body-2 font-weight-medium mt-4 mb-1">{{ $t('personal_zalo_group_assistant_title') }}</div>
    <v-switch
      v-model="settings.group_assistant_mode"
      :disabled="!settings.personal_zalo_group_reply_enabled"
      :label="$t('personal_zalo_group_assistant_mode')"
      :hint="$t('personal_zalo_group_assistant_mode_hint')"
      persistent-hint
      density="compact"
      color="primary"
      data-testid="personal-zalo-group-assistant-mode"
    />
    <v-switch
      v-model="settings.group_staff_call_only"
      :disabled="!settings.personal_zalo_group_reply_enabled || !settings.group_assistant_mode"
      :label="$t('personal_zalo_group_staff_call_only')"
      :hint="$t('personal_zalo_group_staff_call_only_hint')"
      persistent-hint
      density="compact"
      color="primary"
      class="mt-2"
      data-testid="personal-zalo-group-staff-call-only"
    />
    <v-text-field
      v-model="settings.group_bot_names"
      :label="$t('group_bot_names')"
      :hint="$t('personal_zalo_group_bot_names_hint')"
      placeholder="bot"
      persistent-hint
      density="compact"
      class="mt-2"
      data-testid="personal-zalo-group-bot-names"
    />

    <v-divider class="my-4" />
    <div class="text-body-2 font-weight-medium mb-1">{{ $t('handover_alert_settings_title') }}</div>
    <v-select
      :model-value="selectedHandoverGroup"
      :items="handoverGroupChoices"
      :loading="loadingGroups || personalAlertGroups.status === 'loading'"
      :no-data-text="$t(handoverGroupMessage)"
      :label="$t('personal_zalo_handover_group_label')"
      :hint="$t('personal_zalo_handover_group_hint')"
      persistent-hint
      density="compact"
      clearable
      data-testid="personal-zalo-handover-group"
      @update:model-value="selectGroup"
    />
    <div v-if="personalAlertGroups.status === 'unavailable' && handoverGroupOptions.length" class="text-caption">
      {{ $t('personal_zalo_alert_groups_load_error') }}
    </div>
    <div class="text-caption text-medium-emphasis text-center my-2">{{ $t('or') }}</div>
    <v-select
      v-model="settings.personal_zalo_handover_staff_id"
      :items="handoverStaffOptions"
      :loading="loadingStaff"
      :no-data-text="loadingStaff ? $t('loading') : $t('personal_zalo_handover_no_staff')"
      :label="$t('personal_zalo_handover_staff_label')"
      :hint="$t('personal_zalo_handover_staff_hint')"
      persistent-hint
      density="compact"
      clearable
      data-testid="personal-zalo-handover-staff"
      @update:model-value="selectStaff"
    />

    <v-divider class="my-4" />
    <AIFailureAlertSettings
      v-model:alerts-enabled="settings.ai_failure_alerts_enabled"
      v-model:handover-enabled="settings.ai_failure_handover_enabled"
      v-model:outputs="settings.ai_failure_alert_outputs"
      :tenant-id="props.tenantId"
    />

    <v-divider class="my-4" />
    <div class="text-body-2 font-weight-medium mb-1">{{ $t('chat_memory_settings_title') }}</div>
    <v-switch
      v-model="settings.chat_memory_issue_alerts"
      :label="$t('chat_memory_issue_alerts')"
      :hint="$t('personal_zalo_chat_memory_issue_alerts_hint')"
      persistent-hint
      density="compact"
      color="primary"
      class="mb-2"
      data-testid="personal-zalo-chat-memory-issue-alerts"
    />
    <v-switch
      v-model="settings.chat_memory_profile_in_prompt"
      :label="$t('chat_memory_profile_in_prompt')"
      :hint="$t('personal_zalo_chat_memory_profile_in_prompt_hint')"
      persistent-hint
      density="compact"
      color="primary"
      data-testid="personal-zalo-chat-memory-profile-in-prompt"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import AIFailureAlertSettings from './AIFailureAlertSettings.vue'
import type { Channel } from '../../stores/channels'
import {
  personalZaloGroupChoicePrefix,
  personalZaloGroupChoices,
  personalZaloHandoverGroupOptions,
  type PersonalZaloAlertGroupDirectory,
  personalZaloHandoverStaffOptions,
  type PersonalZaloGroupSettings,
  type PersonalZaloHandoverGroup,
  type PersonalZaloHandoverStaff,
} from './personalZaloGroupSettings'

const props = defineProps<{ tenantId: string; personalAlertGroups: PersonalZaloAlertGroupDirectory }>()
const { t } = useI18n()
const settings = defineModel<PersonalZaloGroupSettings>({ required: true })
const handoverGroupOptions = ref<Array<{ title: string; value: string }>>([])
const handoverStaffOptions = ref<Array<{ title: string; value: string }>>([])
const loadingGroups = ref(true)
const groupLoadError = ref(false)
const loadingStaff = ref(true)

const handoverGroupChoices = computed(() => [
  ...personalZaloGroupChoices(props.personalAlertGroups.groups, name => t('personal_zalo_alert_group_option', { name })),
  ...handoverGroupOptions.value,
])
const selectedHandoverGroup = computed(() => settings.value.personal_zalo_handover_group_id
  ? personalZaloGroupChoicePrefix + settings.value.personal_zalo_handover_group_id
  : settings.value.handover_alert_group_id || null)
const handoverGroupMessage = computed(() => {
  if (loadingGroups.value || props.personalAlertGroups.status === 'loading') return 'loading'
  if (groupLoadError.value || props.personalAlertGroups.status === 'unavailable') return 'complaint_stream_groups_load_error'
  return 'personal_zalo_handover_no_groups'
})

function selectGroup(value: string | null) {
  const personal = value?.startsWith(personalZaloGroupChoicePrefix) ? value : ''
  settings.value.personal_zalo_handover_group_id = personal.slice(personalZaloGroupChoicePrefix.length)
  settings.value.handover_alert_group_id = personal ? '' : value || ''
  if (value) settings.value.personal_zalo_handover_staff_id = ''
}

function selectStaff(value: string | null) {
  if (!value) return
  settings.value.handover_alert_group_id = ''
  settings.value.personal_zalo_handover_group_id = ''
}

onMounted(async () => {
  await Promise.all([
    api.get(`/tenants/${props.tenantId}/crm/groups`)
      .then(({ data }) => {
        handoverGroupOptions.value = personalZaloHandoverGroupOptions(
          Array.isArray(data) ? data as PersonalZaloHandoverGroup[] : [],
        )
      })
      .catch(() => { groupLoadError.value = true })
      .finally(() => { loadingGroups.value = false }),
    Promise.all([
      api.get<PersonalZaloHandoverStaff[]>(`/tenants/${props.tenantId}/zalo-whitelist`),
      api.get<Channel[]>(`/tenants/${props.tenantId}/channels`),
    ])
      .then(([{ data: staff }, { data: channels }]) => {
        const activeOAChannelIds = channels
          .filter((channel) => channel.channel_type === 'zalo_oa' && channel.is_active)
          .map((channel) => channel.id)
        handoverStaffOptions.value = personalZaloHandoverStaffOptions(staff, activeOAChannelIds)
      })
      .catch(() => { handoverStaffOptions.value = [] })
      .finally(() => { loadingStaff.value = false }),
  ])
})
</script>
