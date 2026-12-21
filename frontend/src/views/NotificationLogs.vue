<template>
  <LogHistory
    :title="$t('nav_notification_logs')" path="notification-logs" :filters="filters"
    :columns="[$t('log_source'), $t('notification_channel'), $t('recipient'), $t('status')]"
    :timestamp="(log: NotificationLog) => log.sent_at" :row-label="log => log.recipient"
  >
    <template #filters>
      <v-select v-model="source" :items="sourceOptions" :label="$t('log_source')" density="compact" hide-details />
      <div class="delivery-filter" role="group" :aria-label="$t('status')">
        <button v-for="option in statuses" :key="option.value" type="button" :data-status="option.value"
          :aria-pressed="status === option.value" @click="status = option.value">
          {{ option.title }}
        </button>
      </div>
    </template>
    <template #cells="{ log }">
      <td class="delivery-source">
        <span class="delivery-label">
          <v-icon size="18">{{ sourceMeta(log).icon }}</v-icon>{{ sourceMeta(log).title }}
        </span>
      </td>
      <td class="delivery-provider">
        <span class="delivery-label">
          <NotificationProviderIcon :provider="log.channel_type" :size="18" variant="mark" />
          {{ channelLabel(log.channel_type) }}
        </span>
      </td>
      <td class="delivery-recipient">{{ log.recipient }}</td>
      <td class="delivery-status">
        <span class="delivery-badge" :class="log.status === 'sent' ? 'sent' : log.status === 'unconfirmed' ? 'pending' : 'log-error'">
          <v-icon size="15">{{ log.status === 'sent' ? 'mdi-check-circle-outline' : log.status === 'unconfirmed' ? 'mdi-clock-outline' : 'mdi-alert-circle-outline' }}</v-icon>
          {{ statuses.find(item => item.value === log.status)?.title ?? log.status }}
        </span>
      </td>
    </template>
    <template #details="{ log }">
      <template v-if="log.error_message">
        <strong>{{ $t('error') }}</strong>
        <p class="log-error">{{ log.error_message }}</p>
      </template>
      <template v-if="log.subject">
        <strong>{{ $t('log_subject') }}</strong>
        <p>{{ log.subject }}</p>
      </template>
      <strong>{{ $t('content') }}</strong>
      <p>{{ log.body || '—' }}</p>
    </template>
  </LogHistory>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import LogHistory from '../components/LogHistory.vue'
import NotificationProviderIcon from '../components/settings/NotificationProviderIcon.vue'
import { notificationBrandMeta } from '../utils/notificationProvider'

interface NotificationLog {
  id: string
  sent_at: string
  source?: string
  channel_type: string
  recipient: string
  subject?: string
  body: string
  status: string
  error_message?: string
}

const { t } = useI18n()
const source = ref('')
const status = ref('')
const filters = computed(() => {
  const params: Record<string, string> = {}
  if (source.value) params.source = source.value
  if (status.value) params.status = status.value
  return params
})
const sourceOptions = computed(() => [
  { value: '', title: t('all'), icon: 'mdi-filter-outline' },
  { value: 'job', title: t('nav_jobs'), icon: 'mdi-robot-outline' },
  { value: 'campaign', title: t('log_campaign'), icon: 'mdi-bullhorn-outline' },
  { value: 'handover', title: t('log_handover'), icon: 'mdi-account-arrow-right-outline' },
  { value: 'ai_failure', title: t('log_ai_failure'), icon: 'mdi-alert-circle-outline' },
  { value: 'internal_work', title: t('iw_alert_tab'), icon: 'mdi-clipboard-check-outline' },
  { value: 'agent_memory_guard', title: t('log_agent_guard'), icon: 'mdi-shield-alert-outline' },
  { value: 'order_confirm_debt', title: t('log_order_confirm_debt'), icon: 'mdi-receipt-text-check-outline' },
  { value: 'order_debt_hold', title: t('log_debt_hold'), icon: 'mdi-cash-clock' },
])
const statuses = computed(() => [
  { value: '', title: t('all') },
  { value: 'sent', title: t('log_sent') },
  { value: 'unconfirmed', title: t('log_unconfirmed') },
  { value: 'failed', title: t('error') },
])

function sourceMeta(log: NotificationLog) {
  const value = log.source || 'job'
  return sourceOptions.value.find(item => item.value === value) ?? { title: value, icon: 'mdi-bell-outline' }
}

function channelLabel(type: string) {
  if (type === 'personal_zalo_import') return t('channel_personal_zalo')
  if (type === 'zalo_oa') return t('channel_zalo')
  if (type === 'zalo') return t('cm_group_chat')
  const brand = notificationBrandMeta(type)
  return brand.kind === type ? brand.label : type
}
</script>

<style scoped>
.delivery-filter { display: flex; gap: 3px; padding: 4px; background: var(--cqa-tint); border-radius: 11px; }
.delivery-filter button { appearance: none; border: 0; background: transparent; cursor: pointer; font-family: inherit; font-size: .8125rem; color: var(--cqa-muted); padding: 7px 14px; border-radius: 8px; font-weight: 550; }
.delivery-filter button:hover { color: rgb(var(--v-theme-on-surface)); }
.delivery-filter button[aria-pressed="true"] { color: rgb(var(--v-theme-primary)); background: rgb(var(--v-theme-surface)); box-shadow: 0 1px 4px rgb(0 0 0 / 12%); }
.delivery-label, .delivery-badge { display: inline-flex; align-items: center; gap: 8px; vertical-align: middle; }
.delivery-source { font-weight: 550; }
.delivery-source .v-icon { color: var(--cqa-muted); }
.delivery-recipient { font-variant-numeric: tabular-nums; }
.delivery-badge { border-radius: 20px; gap: 5px; padding: 4px 9px; font-weight: 600; font-size: .78rem; background: rgba(var(--v-theme-error), .09); }
.delivery-badge.sent { color: #13744d; background: rgba(var(--v-theme-success), .11); }
.delivery-badge.pending { color: #905300; background: rgba(var(--v-theme-warning), .13); }
:global(.v-theme--dark .delivery-badge.sent) { color: #88dfb2; }
:global(.v-theme--dark .delivery-badge.pending) { color: #ffd07e; }
@container logs (max-width: 800px) {
  .delivery-source { grid-area: 1 / 1; }
  .delivery-provider { grid-area: 2 / 2; justify-self: end; font-size: .8125rem; }
  .delivery-recipient { grid-area: 2 / 1; }
  .delivery-status { grid-area: 1 / 2; justify-self: end; }
}
@container logs (max-width: 500px) {
  .delivery-filter { width: 100%; flex-wrap: wrap; }
  .delivery-filter button { flex: 1 0 auto; font-size: .75rem; padding: 8px 4px; }
  .delivery-recipient { grid-area: 3 / 1 / auto / -1; }
  .delivery-provider { grid-area: 2 / 1 / auto / 3; justify-self: start; }
  .delivery-status { grid-area: 1 / 2; }
  .delivery-label { gap: 5px; }
  .delivery-badge { padding: 3px 7px; }
}
</style>
