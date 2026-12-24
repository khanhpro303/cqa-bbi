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

    <v-divider class="my-3" />
    <v-autocomplete
      v-model="settings.personal_zalo_notification_groups"
      :items="personalAlertGroups.groups"
      item-title="name"
      item-value="id"
      :loading="personalAlertGroups.status === 'loading'"
      :disabled="personalAlertGroups.status !== 'ready'"
      :label="$t('zalo_job_groups_label')"
      :hint="$t('zalo_job_groups_hint')"
      persistent-hint multiple chips closable-chips density="compact"
      data-testid="zalo-job-groups"
    />
    <CampaignAlertSettings
      v-model="settings"
      :tenant-id="tenantId"
      :groups="personalAlertGroups.groups.map(g => ({ title: g.name, value: g.id }))"
      :loading="personalAlertGroups.status === 'loading'"
      class="mt-4"
    />

    <v-divider class="my-4" />
    <div class="text-body-2 font-weight-medium mb-1">{{ $t('handover_alert_settings_title') }}</div>
    <v-select
      :model-value="selectedHandoverGroup"
      :items="handoverGroupChoices"
      :loading="loadingRecipients || personalAlertGroups.status === 'loading'"
      :no-data-text="$t(handoverGroupMessage)"
      :label="$t('personal_zalo_handover_group_label')"
      :hint="$t('personal_zalo_handover_group_hint')"
      persistent-hint
      density="compact"
      clearable
      data-testid="personal-zalo-handover-group"
      @update:model-value="selectGroup"
    />
    <div v-if="personalAlertGroups.status === 'unavailable' && recipientGroupOptions.length" class="text-caption">
      {{ $t('personal_zalo_alert_groups_load_error') }}
    </div>
    <div class="text-caption text-medium-emphasis text-center my-2">{{ $t('or') }}</div>
    <UserSelect
      v-model="settings.personal_zalo_handover_staff_id"
      :items="recipientStaffRequestOptions"
      :loading="loadingRecipients"
      :no-data-text="loadingRecipients ? $t('loading') : $t('personal_zalo_handover_no_staff')"
      :label="$t('personal_zalo_handover_staff_label')"
      :hint="$t('personal_zalo_handover_staff_hint')"
      persistent-hint
      density="compact"
      clearable
      data-testid="personal-zalo-handover-staff"
      @update:model-value="selectStaff"
    />
    <ZaloRecipientPicker
      v-model="settings.staff_request_zalo_recipient"
      :group-options="recipientStaffRequestGroupOptions"
      :staff-options="recipientStaffRequestOptions"
      :loading="loadingRecipients"
      :load-failed="recipientOptionsLoadFailed"
      label-key="staff_request_recipient_label"
      class="mt-4"
      test-id="personal-zalo-staff-request-recipient"
    />

    <v-divider class="my-4" />
    <AIFailureAlertSettings
      v-model:alerts-enabled="settings.ai_failure_alerts_enabled"
      v-model:handover-enabled="settings.ai_failure_handover_enabled"
      v-model:outputs="settings.ai_failure_alert_outputs"
      :tenant-id="props.tenantId"
    />
    <ZaloRecipientPicker
      v-model="settings.ai_failure_zalo_recipient"
      :group-options="recipientStaffRequestGroupOptions"
      :staff-options="recipientStaffRequestOptions"
      :loading="loadingRecipients"
      :load-failed="recipientOptionsLoadFailed"
      hint-key="ai_failure_recipient_hint"
      label-key="ai_failure_recipient_label"
      class="mt-3"
      test-id="personal-zalo-ai-failure-recipient"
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
    <ZaloRecipientPicker
      v-model="settings.chat_memory_issue_zalo_recipient"
      :group-options="recipientStaffRequestGroupOptions"
      :staff-options="recipientStaffRequestOptions"
      :loading="loadingRecipients"
      :load-failed="recipientOptionsLoadFailed"
      class="mb-3"
      label-key="session_issue_recipient_label"
      test-id="personal-zalo-session-issue-recipient"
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
import { computed, toRef } from 'vue'
import { useI18n } from 'vue-i18n'
import CampaignAlertSettings from './CampaignAlertSettings.vue'
import AIFailureAlertSettings from './AIFailureAlertSettings.vue'
import UserSelect from '../users/UserSelect.vue'
import ZaloRecipientPicker from './ZaloRecipientPicker.vue'
import {
  personalZaloGroupChoicePrefix,
  personalZaloGroupChoices,
  type PersonalZaloAlertGroupDirectory,
  type PersonalZaloGroupSettings,
} from './personalZaloGroupSettings'
import { useZaloRecipientOptions } from './useZaloRecipientOptions'

const props = defineProps<{ tenantId: string; personalAlertGroups: PersonalZaloAlertGroupDirectory }>()
const { t } = useI18n()
const settings = defineModel<PersonalZaloGroupSettings>({ required: true })
const {
  groupOptions: recipientGroupOptions,
  defaultGroupOptions: legacyHandoverGroupOptions,
  staffRequestOptions: recipientStaffRequestOptions,
  staffRequestGroupOptions: recipientStaffRequestGroupOptions,
  loading: loadingRecipients,
  loadFailed: recipientOptionsLoadFailed,
} = useZaloRecipientOptions(toRef(props, 'tenantId'))

const handoverGroupChoices = computed(() => [
  ...personalZaloGroupChoices(props.personalAlertGroups.groups, name => t('personal_zalo_alert_group_option', { name })),
  ...legacyHandoverGroupOptions.value,
])
const selectedHandoverGroup = computed(() => settings.value.personal_zalo_handover_group_id
  ? personalZaloGroupChoicePrefix + settings.value.personal_zalo_handover_group_id
  : settings.value.handover_alert_group_id || null)
const handoverGroupMessage = computed(() => {
  if (loadingRecipients.value || props.personalAlertGroups.status === 'loading') return 'loading'
  if (recipientOptionsLoadFailed.value || props.personalAlertGroups.status === 'unavailable') return 'complaint_stream_groups_load_error'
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
</script>
