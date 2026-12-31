<template>
  <v-dialog v-model="open" max-width="960" scrollable>
    <v-card class="cqa-dialog">
      <v-card-title class="flex-nowrap">
        <v-icon color="primary" aria-hidden="true">{{ campaign ? campaignKind(campaign).icon : 'mdi-chart-box-outline' }}</v-icon>
        <span class="min-w-0 text-truncate" :title="campaign?.name">{{ campaign?.name || $t('dash_campaign_scope') }}</span>
        <v-spacer />
        <v-btn icon="mdi-close" variant="text" size="small" :aria-label="$t('crm_directory_close')" @click="open = false" />
      </v-card-title>

      <v-card-text class="content">
        <v-alert v-if="!loading && (lastOfferRunError || stats?.lastDebtCustomerCodeError)" type="warning" variant="tonal" density="compact">
          {{ lastOfferRunError || stats?.lastDebtCustomerCodeError }}
        </v-alert>
        <div class="cqa-panel">
          <CampaignDashboardPanel v-model:preset="preset" v-model:date-from="dateFrom" v-model:date-to="dateTo"
            scoped :stats="stats" :loading="loading" :failed="failed" @retry="load" />
        </div>
        <section v-if="stats?.followUpDeliveries">
          <h3 class="cqa-panel-title">{{ $t(isInternalDelivery ? 'campaign_follow_up_internal_history' : 'campaign_follow_up_history') }}</h3>
          <div class="cqa-panel"><v-table density="compact">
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
                <td class="font-weight-medium">{{ item.orderCode }}</td>
                <td>{{ followUpDate.format(new Date(item.dueAt)) }}</td>
                <td><span class="cqa-pill" :class="`is-${item.held ? 'warning' : runTones[item.status] ?? 'quiet'}`">{{ $t('campaign_follow_up_run_' + (item.held ? 'held' : item.status)) }}</span></td>
                <td v-if="!isInternalDelivery">{{ item.replyStatus ? $t('campaign_follow_up_reply_' + item.replyStatus) : '—' }}</td>
              </tr>
              <tr v-if="!stats.followUpDeliveries.length">
                <td :colspan="isInternalDelivery ? 3 : 4" class="text-center text-medium-emphasis py-6">{{ $t('no_data') }}</td>
              </tr>
            </tbody>
          </v-table></div>
        </section>
      </v-card-text>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import CampaignDashboardPanel from './CampaignDashboardPanel.vue'
import { campaignKind } from './campaigns'
import type { Campaign, CampaignStats } from './types'
import { useCampaignStats } from './useCampaignStats'

const props = defineProps<{
  modelValue: boolean
  campaign: Pick<Campaign, 'id' | 'name' | 'offer' | 'debt' | 'followUp'> | null
}>()
const emit = defineEmits<{ 'update:modelValue': [boolean] }>()

const { stats, loading, failed, load, dateFrom, dateTo, preset } = useCampaignStats(() => props.campaign?.id)
const { t, te, locale } = useI18n()
const isInternalDelivery = computed(() => props.campaign?.followUp?.trigger === 'delivery_created')
const followUpDate = computed(() => new Intl.DateTimeFormat(locale.value, {
  timeZone: 'Asia/Ho_Chi_Minh', dateStyle: 'short', timeStyle: 'short',
}))

type RunStatus = NonNullable<CampaignStats['followUpDeliveries']>[number]['status']
const runTones: Partial<Record<RunStatus, string>> = { pending: 'info', sending: 'info', sent: 'success', drafted: 'warning', unknown: 'error' }

const open = ref(props.modelValue)
watch(() => props.modelValue, (v) => {
  open.value = v
  if (!v) return
  stats.value = null // Never the numbers of the campaign opened before.
  if (props.campaign) load()
})
watch(open, (v) => emit('update:modelValue', v))

const lastOfferRunError = computed(() => {
  if (!props.campaign?.offer || !stats.value) return ''
  const { lastRunStatus, lastRunError } = stats.value
  if (!lastRunError && lastRunStatus !== 'error') return ''
  const key = lastRunError?.startsWith('offer_') ? `campaign_offer_run_${lastRunError.slice(6)}` : ''
  return t(key && te(key) ? key : 'campaign_offer_run_failed')
})
</script>

<style scoped>
.content { display: grid; gap: 18px; max-height: 76vh; }
.content > * { min-width: 0; }
@media (max-width: 599.98px) { .cqa-dialog > .content { padding: 14px !important; } }
</style>
