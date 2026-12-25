<template>
  <LogHistory
    :title="$t('activity_logs')" path="activity-logs" :filters="filters"
    :columns="[$t('action'), $t('user'), $t('detail')]"
    :timestamp="(log: ActivityLog) => log.created_at" :row-label="log => log.action"
  >
    <template #filters>
      <v-select v-model="filterAction" :items="actionOptions" :label="$t('action')" density="compact" clearable hide-details />
    </template>
    <template #cells="{ log }">
      <td class="activity-action">
        <span class="activity-label">
          <v-icon :color="actionColor(log)" size="18">{{ log.error_message ? 'mdi-alert-circle-outline' : 'mdi-history' }}</v-icon>
          <span>
            <b v-if="actionTitle(log.action)">{{ actionTitle(log.action) }}</b>
            <code><template v-for="(part, i) in log.action.split('.')" :key="i"><template v-if="i">.<wbr></template>{{ part }}</template></code>
          </span>
        </span>
      </td>
      <td class="activity-user">{{ log.user_email || $t('log_system') }}</td>
      <td class="activity-preview">
        <span :class="{ 'log-error': log.error_message }">{{ log.error_message || log.detail || '—' }}</span>
      </td>
    </template>
    <template #details="{ log }">
      <template v-if="log.error_message">
        <strong>{{ $t('error') }}</strong>
        <p class="log-error">{{ log.error_message }}</p>
      </template>
      <strong>{{ $t('action') }}</strong>
      <p>{{ log.action }}</p>
      <strong>{{ $t('detail') }}</strong>
      <p>{{ log.detail || '—' }}</p>
    </template>
  </LogHistory>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import LogHistory from '../components/LogHistory.vue'

interface ActivityLog {
  id: string
  created_at: string
  action: string
  user_email?: string
  detail?: string
  error_message?: string
}

const { t } = useI18n()
const filterAction = ref<string | null>('')
const filters = computed((): Record<string, string> => filterAction.value ? { action: filterAction.value } : {})
const actionOptions = computed(() => [
  { title: t('all'), value: '' },
  { title: t('log_channel'), value: 'channel' },
  { title: t('nav_knowledge'), value: 'knowledge.' },
  { title: t('log_ai_config'), value: 'ai' },
  { title: t('log_erp_config'), value: 'erp' },
  { title: t('log_campaign'), value: 'campaign' },
  { title: t('log_gmf'), value: 'crm_group' },
  { title: t('log_users'), value: 'user' },
  { title: t('nav_jobs'), value: 'job' },
  { title: t('log_job_run'), value: 'job.run' },
  { title: t('log_job_create'), value: 'job.create' },
  { title: t('log_job_delete'), value: 'job.delete' },
  { title: t('nav_notification_logs'), value: 'notification' },
  { title: t('nav_settings'), value: 'settings' },
  { title: t('nav_mcp'), value: 'mcp.' },
])

function actionTitle(action: string) {
  const exact = actionOptions.value.find(item => item.value === action)
  if (exact) return exact.title
  const category = action.split('.')[0]
  return actionOptions.value.find(item => item.value.replace(/\.$/, '') === category)?.title
}

function actionColor(log: ActivityLog) {
  if (log.error_message || /error|login_failed|locked/.test(log.action)) return 'error'
  if (/delete|removed/.test(log.action)) return 'warning'
  if (/create|invited|recovered/.test(log.action)) return 'success'
  return 'info'
}
</script>

<style scoped>
.activity-label { display: flex; align-items: flex-start; gap: 8px; }
.activity-label .v-icon { margin-top: 2px; }
.activity-label b { display: block; font-weight: 600; }
.activity-label code { font-size: .78rem; color: var(--cqa-muted); }
.activity-preview span { display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: 2; overflow: hidden; }
@container logs (max-width: 800px) {
  .activity-action { grid-area: 1 / 1; }
  .activity-user { grid-area: 1 / 2; color: var(--cqa-muted); font-size: .8125rem; }
  .activity-preview { grid-area: 2 / 1 / auto / 3; }
}
@container logs (max-width: 500px) {
  .activity-user { grid-area: 2 / 1; }
  .activity-preview { grid-area: 3 / 1 / auto / -1; }
}
</style>
