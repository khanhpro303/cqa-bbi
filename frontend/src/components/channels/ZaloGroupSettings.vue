<template>
  <div>
    <div class="text-body-2 font-weight-medium mb-1">{{ $t('group_assistant_settings_title') }}</div>
    <v-switch
      v-model="settings.group_assistant_mode"
      :label="$t('group_assistant_mode')"
      :hint="$t('group_assistant_mode_hint')"
      persistent-hint
      density="compact"
      color="primary"
      data-testid="group-assistant-mode"
    />
    <v-switch
      v-model="settings.group_staff_call_only"
      :label="$t('group_staff_call_only')"
      :hint="$t('group_staff_call_only_hint')"
      persistent-hint
      density="compact"
      color="primary"
      class="mt-2"
      data-testid="group-staff-call-only"
    />
    <v-text-field
      v-if="settings.group_staff_call_only"
      v-model="settings.group_bot_names"
      :label="$t('group_bot_names')"
      :hint="$t('group_bot_names_hint')"
      placeholder="bot"
      persistent-hint
      density="compact"
      class="mt-2"
      data-testid="group-bot-names"
    />

    <v-divider class="my-3" />
    <div class="text-body-2 font-weight-medium mb-1">{{ $t('campaign_alert_settings_title') }}</div>
    <v-switch
      v-model="settings.campaign_alerts_enabled"
      :label="$t('campaign_alert_enable_switch')"
      density="compact"
      color="primary"
      class="mb-1"
    />
    <v-select
      v-if="settings.campaign_alerts_enabled"
      v-model="settings.campaign_alert_group_id"
      :items="alertGroupOptions"
      :loading="loadingAlertGroups"
      :no-data-text="loadingAlertGroups ? $t('loading') : $t('campaign_alert_no_groups')"
      :label="$t('campaign_alert_group_label')"
      density="compact"
      clearable
      :hint="$t('campaign_alert_group_hint')"
      persistent-hint
    />
    <CampaignAlertOutputs
      v-if="settings.campaign_alerts_enabled"
      v-model="settings.campaign_alert_outputs"
      :tenant-id="props.tenantId"
    />

    <v-divider class="my-3" />
    <div class="text-body-2 font-weight-medium mb-1">{{ $t('handover_alert_settings_title') }}</div>
    <v-select
      v-model="settings.handover_alert_group_id"
      :items="alertGroupOptions"
      :loading="loadingAlertGroups"
      :no-data-text="loadingAlertGroups ? $t('loading') : $t('campaign_alert_no_groups')"
      :label="$t('handover_alert_group_label')"
      density="compact"
      clearable
      :hint="$t('handover_alert_group_hint')"
      persistent-hint
    />
    <v-switch
      v-model="settings.unanswered_handover_enabled"
      :label="$t('unanswered_handover_enabled')"
      :hint="$t('unanswered_handover_enabled_hint')"
      persistent-hint
      density="compact"
      color="primary"
      class="mt-2"
      data-testid="unanswered-handover-enabled"
    />
    <ZaloRecipientPicker
      v-model="settings.staff_request_zalo_recipient"
      :group-options="recipientStaffRequestGroupOptions"
      :staff-options="recipientStaffRequestOptions"
      :loading="loadingRecipients"
      :load-failed="recipientOptionsLoadFailed"
      label-key="staff_request_recipient_label"
      class="mt-4"
      test-id="zalo-oa-staff-request-recipient"
    />

    <v-divider class="my-3" />
    <AIFailureAlertSettings
      v-model:alerts-enabled="settings.ai_failure_alerts_enabled"
      v-model:handover-enabled="settings.ai_failure_handover_enabled"
      v-model:outputs="settings.ai_failure_alert_outputs"
      :tenant-id="props.tenantId"
    />
    <ZaloRecipientPicker
      v-model="settings.ai_failure_zalo_recipient"
      :group-options="recipientGroupOptions"
      :staff-options="recipientStaffOptions"
      :loading="loadingRecipients"
      :load-failed="recipientOptionsLoadFailed"
      hint-key="ai_failure_recipient_hint"
      label-key="ai_failure_recipient_label"
      class="mt-3"
      test-id="zalo-oa-ai-failure-recipient"
    />

    <v-divider class="my-3" />
    <div class="text-body-2 font-weight-medium mb-1">{{ $t('chat_memory_settings_title') }}</div>
    <v-switch
      v-model="settings.chat_memory_issue_alerts"
      :label="$t('chat_memory_issue_alerts')"
      :hint="$t('chat_memory_issue_alerts_hint')"
      persistent-hint
      density="compact"
      color="primary"
      class="mb-2"
      data-testid="chat-memory-issue-alerts"
    />
    <ZaloRecipientPicker
      v-model="settings.chat_memory_issue_zalo_recipient"
      :group-options="recipientGroupOptions"
      :staff-options="recipientStaffOptions"
      :loading="loadingRecipients"
      :load-failed="recipientOptionsLoadFailed"
      class="mb-3"
      label-key="session_issue_recipient_label"
      test-id="zalo-oa-session-issue-recipient"
    />
    <v-switch
      v-model="settings.chat_memory_profile_in_prompt"
      :label="$t('chat_memory_profile_in_prompt')"
      :hint="$t('chat_memory_profile_in_prompt_hint')"
      persistent-hint
      density="compact"
      color="primary"
      data-testid="chat-memory-profile-in-prompt"
    />
  </div>
</template>

<script setup lang="ts">
import { toRef } from 'vue'
import AIFailureAlertSettings from './AIFailureAlertSettings.vue'
import CampaignAlertOutputs from './CampaignAlertOutputs.vue'
import ZaloRecipientPicker from './ZaloRecipientPicker.vue'
import { useZaloRecipientOptions } from './useZaloRecipientOptions'
import type { ZaloGroupSettings } from './zaloGroupSettings'

const props = defineProps<{ tenantId: string; channelId: string }>()
const settings = defineModel<ZaloGroupSettings>({ required: true })
const {
  groupOptions: recipientGroupOptions,
  defaultGroupOptions: alertGroupOptions,
  staffOptions: recipientStaffOptions,
  staffRequestOptions: recipientStaffRequestOptions,
  staffRequestGroupOptions: recipientStaffRequestGroupOptions,
  loading: loadingRecipients,
  loadFailed: recipientOptionsLoadFailed,
} = useZaloRecipientOptions(toRef(props, 'tenantId'), toRef(props, 'channelId'))
const loadingAlertGroups = loadingRecipients
</script>
