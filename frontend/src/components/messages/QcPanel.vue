<!-- The quality checks of a conversation, the latest first; older ones on a line of time below it. -->
<template>
  <v-skeleton-loader v-if="loading" type="list-item-avatar-two-line, paragraph" color="transparent" role="status" :aria-label="t('loading')" />
  <div v-else-if="!timeline.length" class="cqa-empty">
    <v-icon size="36" aria-hidden="true">mdi-clipboard-text-off</v-icon>
    <span>{{ t('msg_qc_empty') }}</span>
  </div>
  <template v-else>
    <QcSnapshotCard :key="timeline[0]!.jobRunId" :snapshot="timeline[0]!" latest :channel="channel" :customer-name="customer" :format-time="formatTime">
      <v-btn v-if="timeline.length > 1" size="small" variant="text" color="primary" class="text-none" :append-icon="showAll ? 'mdi-chevron-up' : 'mdi-chevron-down'" :aria-expanded="showAll" @click="showAll = !showAll">
        {{ showAll ? t('msg_qc_history_hide') : t('msg_qc_history_show', { count: timeline.length }) }}
      </v-btn>
    </QcSnapshotCard>
    <v-expand-transition>
      <ol v-if="showAll && timeline.length > 1" class="qc-timeline" :aria-label="t('msg_qc_history')">
        <li v-for="snapshot in timeline.slice(1)" :key="snapshot.jobRunId">
          <QcSnapshotCard :snapshot="snapshot" :channel="channel" :customer-name="customer" :format-time="formatTime" />
        </li>
      </ol>
    </v-expand-transition>
  </template>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { QcSnapshot } from '../../utils/qc-evaluation'
import { exactTime } from './messageTime'
import QcSnapshotCard from './QcSnapshotCard.vue'

defineProps<{ loading: boolean; timeline: QcSnapshot[]; channel: { id: string; type: string; name: string; avatarUrl: string }; customer: string }>()
const { t, locale } = useI18n()
const showAll = ref(false)
const formatTime = (value: string | null | undefined) => exactTime(value, locale.value)
</script>

<style scoped>
.qc-timeline { display: grid; gap: 12px; margin: 0; padding: 0; list-style: none; }
.qc-timeline > li { position: relative; padding-inline-start: 24px; }
.qc-timeline > li::before { content: ''; position: absolute; inset: 0 auto -12px 7px; inline-size: 2px; background: rgba(var(--v-theme-primary), 0.22); }
.qc-timeline > li:last-child::before { inset-block-end: 0; }
.qc-timeline > li::after {
  content: '';
  position: absolute;
  inset: 26px auto auto 2px;
  box-sizing: border-box;
  inline-size: 12px;
  block-size: 12px;
  border: 3px solid rgb(var(--v-theme-surface));
  border-radius: 50%;
  background: rgb(var(--v-theme-primary));
  box-shadow: 0 0 0 1px rgba(var(--v-theme-primary), 0.35);
}
</style>
