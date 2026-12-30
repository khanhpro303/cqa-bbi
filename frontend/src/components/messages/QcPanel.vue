<!-- The quality checks of a conversation on a line of time, the latest first and in full. -->
<template>
  <v-skeleton-loader v-if="loading" type="list-item-avatar-two-line, paragraph" color="transparent" role="status" :aria-label="t('loading')" />
  <div v-else-if="!timeline.length" class="cqa-empty">
    <v-icon size="36" aria-hidden="true">mdi-clipboard-text-off</v-icon>
    <span>{{ t('msg_qc_empty') }}</span>
  </div>
  <RunTimeline v-else :label="t('msg_qc_history')" :runs="runs">
    <template #default="{ index }">
      <QcSnapshotCard :snapshot="timeline[index]!" :latest="index === 0" :channel="channel" :customer-name="customer" :photos="photos" :customer-photo="customerPhoto" :format-time="formatTime" />
    </template>
  </RunTimeline>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { QcSnapshot } from '../../utils/qc-evaluation'
import { exactTime } from './messageTime'
import { qcVerdictTone } from './qcLabels'
import QcSnapshotCard from './QcSnapshotCard.vue'
import RunTimeline from './RunTimeline.vue'

const props = defineProps<{ loading: boolean; timeline: QcSnapshot[]; channel: { id: string; type: string; name: string; avatarUrl: string }; customer: string; photos?: Readonly<Record<string, string>>; customerPhoto?: string }>()
const { t, locale } = useI18n()
const runs = computed(() => props.timeline.map(({ jobRunId, evaluatedAt, verdict }) => ({ id: jobRunId, at: evaluatedAt, tone: qcVerdictTone(verdict) })))
const formatTime = (value: string | null | undefined) => exactTime(value, locale.value)
</script>
