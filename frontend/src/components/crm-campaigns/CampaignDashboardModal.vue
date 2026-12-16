<template>
  <v-dialog v-model="open" max-width="960" scrollable>
    <v-card :loading="loading">
      <v-card-title class="d-flex align-center py-3">
        <v-icon color="primary" class="mr-2">mdi-chart-box-outline</v-icon>
        <span class="text-truncate">
          {{ $t('dash_campaign_scope') }}<template v-if="campaign">: {{ campaign.name }}</template>
        </span>
        <v-spacer />
        <v-btn icon="mdi-close" variant="text" size="small" class="ml-2" @click="open = false" />
      </v-card-title>
      <v-divider />

      <v-card-text style="max-height: 74vh">
        <v-alert v-if="!loading && (lastOfferRunError || stats?.lastDebtCustomerCodeError)" type="warning" variant="tonal" density="compact" class="mb-3">
          {{ lastOfferRunError || stats?.lastDebtCustomerCodeError }}
        </v-alert>
        <template v-if="stats?.followUpDeliveries">
          <h3 class="text-subtitle-2 mb-2">{{ $t(isInternalDelivery ? 'campaign_follow_up_internal_history' : 'campaign_follow_up_history') }}</h3>
          <v-table density="compact" class="mb-4">
            <thead>
              <tr>
                <th scope="col">{{ $t(isInternalDelivery ? 'campaign_follow_up_delivery_list_code' : 'campaign_follow_up_order') }}</th>
                <th scope="col">{{ $t(isInternalDelivery ? 'campaign_follow_up_detected_at' : 'campaign_follow_up_due_at') }}</th>
                <th scope="col">{{ $t('status') }}</th>
                <th v-if="!isInternalDelivery" scope="col">{{ $t('campaign_follow_up_reply') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="item in stats.followUpDeliveries" :key="item.id">
                <td>{{ item.orderCode }}</td>
                <td>{{ followUpDate.format(new Date(item.dueAt)) }}</td>
                <td>{{ $t('campaign_follow_up_run_' + item.status) }}</td>
                <td v-if="!isInternalDelivery">{{ item.replyStatus ? $t('campaign_follow_up_reply_' + item.replyStatus) : '—' }}</td>
              </tr>
              <tr v-if="!stats.followUpDeliveries.length">
                <td :colspan="isInternalDelivery ? 3 : 4">{{ $t('no_data') }}</td>
              </tr>
            </tbody>
          </v-table>
        </template>
        <CampaignDashboardPanel
          :stats="stats"
          :loading="loading"
          :date-from="dateFrom"
          :date-to="dateTo"
          :date-preset="datePreset"
          :presets="presets"
          :first-card-label="$t('dash_segments')"
          @preset="onPreset"
          @update:date-from="onFrom"
          @update:date-to="onTo"
        />
      </v-card-text>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import CampaignDashboardPanel from './CampaignDashboardPanel.vue'
import { useCampaignDateRange } from './useCampaignDateRange'
import { getStats } from './campaignsApi'
import type { Campaign, CampaignStats } from './types'

const props = defineProps<{
  modelValue: boolean
  campaign: Pick<Campaign, 'id' | 'name' | 'offer' | 'followUp'> | null
}>()
const emit = defineEmits<{ 'update:modelValue': [boolean] }>()

const { dateFrom, dateTo, datePreset, presets, applyPreset, setFrom, setTo } = useCampaignDateRange()
const { t, te, locale } = useI18n()
const isInternalDelivery = computed(() => props.campaign?.followUp?.trigger === 'delivery_created')
const followUpDate = computed(() => new Intl.DateTimeFormat(locale.value, {
  timeZone: 'Asia/Ho_Chi_Minh', dateStyle: 'short', timeStyle: 'short',
}))

const open = ref(props.modelValue)
watch(() => props.modelValue, (v) => { open.value = v; if (v) load() })
watch(open, (v) => emit('update:modelValue', v))

const loading = ref(false)
const stats = ref<CampaignStats | null>(null)
let requestId = 0
const lastOfferRunError = computed(() => {
  if (!props.campaign?.offer || !stats.value) return ''
  const { lastRunStatus, lastRunError } = stats.value
  if (!lastRunError && lastRunStatus !== 'error') return ''
  const key = lastRunError?.startsWith('offer_') ? `campaign_offer_run_${lastRunError.slice(6)}` : ''
  return t(key && te(key) ? key : 'campaign_offer_run_failed')
})

async function load() {
  const campaignId = props.campaign?.id
  if (!campaignId) return
  const id = ++requestId
  loading.value = true
  try {
    const data = await getStats(dateFrom.value, dateTo.value, campaignId)
    if (id === requestId) stats.value = data
  } catch {
    if (id === requestId) stats.value = null
  } finally {
    if (id === requestId) loading.value = false
  }
}

function onPreset(v: string) {
  applyPreset(v)
  load()
}
function onFrom(v: string) {
  setFrom(v)
  load()
}
function onTo(v: string) {
  setTo(v)
  load()
}
</script>
