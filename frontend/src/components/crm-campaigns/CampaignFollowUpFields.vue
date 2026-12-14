<template>
  <div>
    <v-alert type="info" variant="tonal" density="compact" class="mb-4 text-body-2">
      {{ $t(isInternalDelivery ? 'campaign_follow_up_internal_intro' : 'campaign_follow_up_intro') }}
    </v-alert>

    <v-select
      v-model="trigger"
      :items="triggerItems"
      item-title="title"
      item-value="value"
      :label="$t('campaign_follow_up_trigger') + ' *'"
      :rules="[v => !!v || $t('campaign_follow_up_trigger_required')]"
      variant="outlined"
      density="comfortable"
      prepend-inner-icon="mdi-source-branch"
      class="mb-1"
    />

    <v-row v-if="statusItems.length > 0" dense>
      <v-col cols="12" sm="6">
        <v-select
          v-model="fromStatus"
          :items="statusItems"
          item-title="title"
          item-value="value"
          :label="$t('campaign_follow_up_from_status')"
          :placeholder="$t('campaign_follow_up_any_status')"
          clearable
          variant="outlined"
          density="comfortable"
        />
      </v-col>
      <v-col cols="12" sm="6">
        <v-select
          v-model="toStatus"
          :items="statusItems"
          item-title="title"
          item-value="value"
          :label="$t('campaign_follow_up_to_status')"
          :placeholder="$t('campaign_follow_up_any_status')"
          clearable
          variant="outlined"
          density="comfortable"
        />
      </v-col>
    </v-row>

    <v-row v-if="!isInternalDelivery" dense>
      <v-col cols="12" sm="6">
        <v-text-field
          v-model.number="days"
          type="number"
          min="1"
          max="365"
          step="1"
          :label="$t('campaign_follow_up_days') + ' *'"
          :rules="daysRules"
          variant="outlined"
          density="comfortable"
          prepend-inner-icon="mdi-calendar-clock"
        />
      </v-col>
      <v-col cols="12" sm="6">
        <v-text-field
          v-model="sendTime"
          type="time"
          :label="$t('campaign_follow_up_time') + ' *'"
          :rules="[v => /^([01]\d|2[0-3]):[0-5]\d$/.test(v || '') || $t('campaign_follow_up_time_required')]"
          variant="outlined"
          density="comfortable"
          prepend-inner-icon="mdi-clock-outline"
        />
      </v-col>
    </v-row>

    <v-alert variant="tonal" color="primary" density="comfortable" class="mb-2">
      <div class="font-weight-medium mb-1">{{ $t(isInternalDelivery ? 'campaign_follow_up_internal_preview_title' : 'campaign_follow_up_preview_title') }}</div>
      <div v-if="!isInternalDelivery" class="text-body-2 mb-2">
        {{ $t('campaign_follow_up_preview_schedule', { days: model.days, time: model.time }) }}
      </div>
      <div class="text-body-2 follow-up-preview">{{ previewText }}</div>
    </v-alert>
    <div class="text-caption text-medium-emphasis">
      {{ $t(isInternalDelivery ? 'campaign_follow_up_internal_variables' : 'campaign_follow_up_variables') }}
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { campaignFollowUpTriggers, deliveryStatusOptions, orderStatusOptions, renderInternalDeliveryPreview } from './followUpOptions'
import type { InternalDeliveryPreview } from './followUpOptions'
import type { CampaignFollowUp, CampaignFollowUpTrigger } from './types'

const props = defineProps<{ messageText: string }>()
const model = defineModel<CampaignFollowUp>({ required: true })
const { t } = useI18n()

const triggerItems = computed(() => campaignFollowUpTriggers.map((item) => ({
  value: item.value,
  title: t(item.titleKey),
})))

const statusItems = computed(() => {
  const source = model.value.trigger === 'status_changed'
    ? orderStatusOptions
    : model.value.trigger === 'delivery_status' ? deliveryStatusOptions : []
  return source.map((item) => ({ value: item.value, title: t(item.titleKey) }))
})
const isInternalDelivery = computed(() => model.value.trigger === 'delivery_created')

const trigger = computed({
  get: () => model.value.trigger,
  set: (value: CampaignFollowUpTrigger) => {
    const leavingInternalDelivery = model.value.trigger === 'delivery_created' && value !== 'delivery_created'
    model.value = {
      ...model.value,
      trigger: value,
      days: value === 'delivery_created' ? 0 : leavingInternalDelivery ? 2 : model.value.days,
      time: value === 'delivery_created' ? '' : leavingInternalDelivery ? '09:00' : model.value.time,
      fromStatus: undefined,
      toStatus: undefined,
      internalGroupId: value === 'delivery_created' ? model.value.internalGroupId : undefined,
      internalGroupConfirmed: value === 'delivery_created' ? model.value.internalGroupConfirmed : undefined,
    }
  },
})
const fromStatus = computed({
  get: () => model.value.fromStatus,
  set: (value?: string) => { model.value = { ...model.value, fromStatus: value || undefined } },
})
const toStatus = computed({
  get: () => model.value.toStatus,
  set: (value?: string) => { model.value = { ...model.value, toStatus: value || undefined } },
})
const days = computed({
  get: () => model.value.days,
  set: (value: number) => { model.value = { ...model.value, days: Number(value) } },
})
const sendTime = computed({
  get: () => model.value.time,
  set: (value: string) => { model.value = { ...model.value, time: value } },
})

const daysRules = [
  (value: number | string) => Number.isInteger(Number(value)) && Number(value) >= 1 && Number(value) <= 365
    || t('campaign_follow_up_days_rule'),
]

const internalPreviewSample: InternalDeliveryPreview = {
  listCode: 'BKGH01212',
  date: '09/12/2026',
  value: '18.750.000đ',
  collect: '2.500.000đ',
  customers: [
    { code: 'S062', name: 'Đại lý Minh Phát', orders: ['DHWS606343', 'DHWS606350'], value: '12.500.000đ', collect: '2.500.000đ' },
    { code: 'K010', name: 'Cửa hàng An Khang', orders: ['DHWS606361'], value: '6.250.000đ', collect: '0đ' },
  ],
}

const previewText = computed(() => isInternalDelivery.value
  ? renderInternalDeliveryPreview(props.messageText || t('campaign_follow_up_internal_default_message'), internalPreviewSample)
  : (props.messageText || t('campaign_follow_up_default_message'))
  .replaceAll('{ma_don}', 'DHWS606343')
  .replaceAll('{khach_hang}', 'Anh/chị')
  .replaceAll('{so_bang_ke}', 'BKGH01212')
  .replaceAll('{phieu_xuat}', 'PXK01234')
  .replaceAll('{ngay_moc}', '09/12/2026')
  .replaceAll('{ngay}', '09/12/2026')
  .replaceAll('{trang_thai}', t('campaign_follow_up_delivery_status_delivered'))
  .replaceAll('{trang_thai_cu}', t('campaign_follow_up_delivery_status_delivering')))
</script>

<style scoped>
.follow-up-preview {
  white-space: pre-wrap;
}
</style>
