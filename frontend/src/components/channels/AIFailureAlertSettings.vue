<template>
  <div>
    <div class="text-body-2 font-weight-medium mb-1">{{ $t('ai_failure_settings_title') }}</div>
    <v-switch
      v-model="alertsEnabled"
      :label="$t('ai_failure_alerts_enabled')"
      :hint="$t('ai_failure_alerts_enabled_hint')"
      persistent-hint
      density="compact"
      color="primary"
      data-testid="ai-failure-alerts-enabled"
    />
    <CampaignAlertOutputs v-if="alertsEnabled" v-model="outputs" :tenant-id="tenantId" />
    <v-switch
      v-model="handoverEnabled"
      :label="$t('ai_failure_handover_enabled')"
      :hint="$t('ai_failure_handover_enabled_hint')"
      persistent-hint
      density="compact"
      color="primary"
      class="mt-2"
      data-testid="ai-failure-handover-enabled"
    />
  </div>
</template>

<script setup lang="ts">
import CampaignAlertOutputs, { type AlertOutput } from './CampaignAlertOutputs.vue'

// The alert goes to the channel's handover recipient (set above); outputs
// add Telegram/email copies. Both switches are on unless turned off.
defineProps<{ tenantId: string }>()
const alertsEnabled = defineModel<boolean>('alertsEnabled', { required: true })
const handoverEnabled = defineModel<boolean>('handoverEnabled', { required: true })
const outputs = defineModel<AlertOutput[]>('outputs', { required: true })
</script>
