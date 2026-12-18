<template>
  <div>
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
      :items="groups"
      :loading="loading"
      :no-data-text="loading ? $t('loading') : $t('campaign_alert_no_groups')"
      :label="$t('campaign_alert_group_label')"
      density="compact"
      clearable
      :hint="$t('campaign_alert_group_hint')"
      persistent-hint
    />
    <CampaignAlertOutputs
      v-if="settings.campaign_alerts_enabled"
      v-model="settings.campaign_alert_outputs"
      :tenant-id="tenantId"
    />
  </div>
</template>

<script setup lang="ts">
import CampaignAlertOutputs from './CampaignAlertOutputs.vue'
import type { CampaignAlerts } from './zaloGroupSettings'
defineProps<{ tenantId: string; groups: Array<{ title: string; value: string }>; loading: boolean }>()
const settings = defineModel<CampaignAlerts>({ required: true })
</script>
