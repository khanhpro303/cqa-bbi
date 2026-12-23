<template>
  <v-table density="comfortable" hover class="session-table" :class="{ 'session-table--compact': compact }">
    <colgroup>
      <col class="time-column" />
      <col v-if="!compact" class="customer-column" />
      <col v-if="!compact" class="channel-column" />
      <col />
      <col class="issues-column" />
      <col class="status-column" />
    </colgroup>
    <thead>
      <tr>
        <th scope="col">{{ $t('cm_time') }}</th>
        <th v-if="!compact" scope="col">{{ $t('cm_customer') }}</th>
        <th v-if="!compact" scope="col">{{ $t('cm_channel') }}</th>
        <th scope="col">{{ $t('cm_summary') }}</th>
        <th scope="col">{{ $t('cm_issues') }}</th>
        <th scope="col">{{ $t('cm_status') }}</th>
      </tr>
    </thead>
    <tbody>
      <tr v-for="{ session: s, name, codes, issueCount, severity } in rows" :key="s.id" class="session-row" :data-testid="`session-${s.id}`" @click="$emit('open', s)">
        <td class="text-no-wrap">{{ formatDateTime(s.last_activity_at) }}</td>
        <td v-if="!compact">
          <div class="font-weight-medium text-truncate" :title="name">{{ name }}</div>
          <div v-if="codes" class="text-caption text-medium-emphasis text-truncate" :title="codes">{{ codes }}</div>
        </td>
        <td v-if="!compact">
          <ChannelBadge :kind="s.channel_kind" :channel-id="s.channel_id" :name="s.channel_name" :title="s.channel_name" />
        </td>
        <td>
          <button
            type="button"
            class="session-summary"
            aria-haspopup="dialog"
            :class="{ 'text-medium-emphasis': !s.summary }"
            :title="s.summary || undefined"
            :aria-label="s.summary ? undefined : `${$t('cm_transcript')} · ${name}`"
            @click.stop="$emit('open', s)"
          ><span class="session-summary-preview">{{ s.summary || '—' }}</span></button>
        </td>
        <td>
          <div class="session-issues">
            <v-chip v-if="issueCount" size="x-small" :color="severityColor(severity)">
              {{ issueCount }} · {{ $t(`cm_severity_${severity}`) }}
            </v-chip>
            <v-icon v-if="s.alerted_at" size="small" color="warning" :title="$t('cm_alerted_at')">mdi-bell-ring</v-icon>
          </div>
        </td>
        <td class="session-status">{{ $t(`cm_status_${s.status}`) }}</td>
      </tr>
      <tr v-if="!loading && sessions.length === 0">
        <td :colspan="compact ? 4 : 6" class="text-center text-medium-emphasis py-6">{{ $t('cm_no_sessions') }}</td>
      </tr>
    </tbody>
  </v-table>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { type ChatSession, customerCodes, parseIssues, highestSeverity, severityColor } from './labels'
import ChannelBadge from './ChannelBadge.vue'

const props = defineProps<{ sessions: ChatSession[]; loading?: boolean; compact?: boolean }>()
defineEmits<{ (e: 'open', s: ChatSession): void }>()

const rows = computed(() => props.sessions.map(session => {
  const issues = parseIssues(session.issues)
  return {
    session,
    name: session.customer_name || session.subject_id,
    codes: customerCodes(session).join(', '),
    issueCount: issues.length,
    severity: highestSeverity(issues),
  }
}))

function formatDateTime(v?: string | null) {
  if (!v) return '—'
  return new Date(v).toLocaleString('vi-VN', { hour: '2-digit', minute: '2-digit', day: '2-digit', month: '2-digit' })
}
</script>

<style scoped>
.session-table :deep(table) {
  min-width: 54rem;
  table-layout: fixed;
}
.session-table--compact :deep(table) { min-width: 34rem; }
.time-column { width: 7rem; }
.customer-column { width: 25%; }
.channel-column { width: 8.5rem; }
.issues-column { width: 9.25rem; }
.status-column { width: 9.5rem; }

.session-table :deep(.v-table__wrapper > table > :is(thead, tbody) > tr > :is(th, td)) {
  padding-inline: 12px;
}
.session-row { cursor: pointer; }
.session-table :deep(.v-table__wrapper > table > tbody > .session-row > td) {
  height: 56px;
  padding-block: 4px;
  vertical-align: middle;
}
.session-summary {
  appearance: none;
  background: transparent;
  border: 0;
  color: rgb(var(--v-theme-on-surface));
  display: block;
  width: 100%;
  min-height: 32px;
  padding-block: 2px;
  text-align: start;
}
.session-summary:focus-visible { outline: 2px solid currentColor; outline-offset: 2px; }
.session-summary-preview {
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  overflow: hidden;
  overflow-wrap: anywhere;
  line-height: 18px;
}
.session-issues { display: flex; align-items: center; gap: 4px; white-space: nowrap; }
.session-issues > * { flex-shrink: 0; }
.session-status { line-height: 1.25; overflow-wrap: anywhere; }
</style>
