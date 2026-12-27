<template>
  <!-- One quality check of a conversation: verdict, score, what was found. -->
  <article class="qc-card cqa-panel" :class="{ 'is-latest': latest }">
    <div v-ascii-reveal class="qc-card__head">
      <v-progress-circular v-if="snapshot.score != null" class="qc-card__score" :model-value="snapshot.score" :size="latest ? 58 : 46" width="5"
        :color="tone === 'quiet' ? 'grey' : tone" :aria-label="t('msg_qc_score', { score: snapshot.score })" :title="t('msg_qc_score', { score: snapshot.score })">
        <strong data-ascii-value>{{ snapshot.score }}</strong>
      </v-progress-circular>
      <div class="qc-card__title">
        <h3>{{ snapshot.jobName }}</h3>
        <time :datetime="snapshot.evaluatedAt || undefined">{{ formatTime(snapshot.evaluatedAt) }}</time>
      </div>
      <div class="qc-card__pills">
        <span v-if="latest" class="cqa-pill is-quiet">{{ t('msg_qc_latest') }}</span>
        <span v-if="snapshot.scoreDelta != null" class="cqa-pill" :class="snapshot.scoreDelta > 0 ? 'is-success' : snapshot.scoreDelta < 0 ? 'is-error' : 'is-quiet'">{{ qcDeltaLabel(snapshot.scoreDelta, t) }}</span>
        <span class="cqa-pill" :class="`is-${tone}`">{{ qcVerdictLabel(snapshot.verdict, t) }}</span>
      </div>
    </div>

    <p v-if="snapshot.review" v-ascii-reveal="snapshot.review" class="qc-card__review">{{ snapshot.review }}</p>

    <div v-if="facts" class="qc-card__facts">
      <span v-if="snapshot.sourceMessageCount != null"><v-icon size="14" aria-hidden="true">mdi-message-text-outline</v-icon>{{ snapshot.sourceMessageCount }} {{ t('msg_messages_count') }}</span>
      <span v-if="snapshot.sourceLastMessageAt"><v-icon size="14" aria-hidden="true">mdi-clock-outline</v-icon>{{ t('msg_qc_data_until', { time: formatTime(snapshot.sourceLastMessageAt) }) }}</span>
      <span v-if="snapshot.aiProvider"><AIProviderIcon :provider="snapshot.aiProvider" :size="14" variant="mark" />{{ snapshot.aiProvider }}</span>
      <span v-if="snapshot.aiModel"><AIModelIcon :model="snapshot.aiModel" :provider="snapshot.aiProvider" :size="14" />{{ snapshot.aiModel }}</span>
      <span v-if="snapshot.transcriptSHA256" :title="snapshot.transcriptSHA256"><v-icon size="14" aria-hidden="true">mdi-fingerprint</v-icon>{{ shortHash(snapshot.transcriptSHA256) }}</span>
    </div>

    <template v-if="snapshot.violations.length">
      <v-btn class="text-none" size="small" variant="tonal" color="primary" :append-icon="open ? 'mdi-chevron-up' : 'mdi-chevron-down'" :aria-expanded="open" @click="open = !open">
        {{ open ? t('msg_qc_hide') : t('msg_qc_show', { count: snapshot.violations.length }) }}
      </v-btn>
      <ul v-if="open" class="qc-card__issues">
        <li v-for="(issue, index) in snapshot.violations" :key="index">
          <div class="qc-card__issue">
            <span class="cqa-pill" :class="severe(issue) ? 'is-error' : 'is-warning'">{{ t(severe(issue) ? 'msg_qc_severe' : 'msg_qc_improve') }}</span>
            <strong>{{ issue.rule_name }}</strong>
          </div>
          <EvidenceTranscript
            v-if="issue.evidence"
            :evidence="issue.evidence"
            :tone="severe(issue) ? 'error' : 'warning'"
            :channel-type="channel.type"
            :channel-id="channel.id"
            :channel-avatar-url="channel.avatarUrl"
            :channel-name="channel.name"
            :customer-name="customerName"
          />
        </li>
      </ul>
    </template>
    <slot />
  </article>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { QcEvaluationResult, QcSnapshot } from '../../utils/qc-evaluation'
import AIModelIcon from '../AIModelIcon.vue'
import AIProviderIcon from '../AIProviderIcon.vue'
import EvidenceTranscript from '../EvidenceTranscript.vue'
import { qcDeltaLabel, qcVerdictLabel, qcVerdictTone } from './qcLabels'
import { vAsciiReveal } from '../../utils/asciiReveal'

const props = defineProps<{
  snapshot: QcSnapshot
  latest?: boolean
  channel: { id: string; type: string; name: string; avatarUrl: string }
  customerName?: string
  formatTime: (value: string) => string
}>()

const { t } = useI18n()
const open = ref(false)
const tone = computed(() => qcVerdictTone(props.snapshot.verdict))
const facts = computed(() => {
  const { snapshot } = props
  return snapshot.sourceMessageCount != null ||
    Boolean(snapshot.sourceLastMessageAt || snapshot.aiProvider || snapshot.aiModel || snapshot.transcriptSHA256)
})
const severe = (issue: QcEvaluationResult) => issue.severity === 'NGHIEM_TRONG'

function shortHash(hash: string): string {
  return hash.length > 12 ? `${hash.slice(0, 12)}…` : hash
}
</script>

<style scoped>
.qc-card { display: grid; justify-items: start; gap: 12px; padding: 16px; }
.qc-card.is-latest { border-color: rgba(var(--v-theme-primary), 0.28) !important; }
.qc-card__head { display: flex; flex-wrap: wrap; align-items: center; gap: 10px 14px; inline-size: 100%; }
.qc-card__score { flex: none; }
.qc-card__score strong { color: rgb(var(--v-theme-on-surface)); font-size: 0.9375rem; font-weight: 700; font-variant-numeric: tabular-nums; }
.qc-card__title { flex: 1 1 160px; min-inline-size: 0; }
.qc-card__title h3 { margin: 0; font-size: 0.9375rem; font-weight: 650; line-height: 1.4; overflow-wrap: anywhere; }
.qc-card__title time { color: var(--cqa-muted); font-size: 0.75rem; font-variant-numeric: tabular-nums; }
.qc-card__pills { display: flex; flex-wrap: wrap; gap: 6px; }
.qc-card__review { margin: 0; font-size: 0.875rem; line-height: 1.55; overflow-wrap: anywhere; }
.qc-card__facts { display: flex; flex-wrap: wrap; gap: 6px 14px; color: var(--cqa-muted); font-size: 0.75rem; }
.qc-card__facts span { display: inline-flex; align-items: center; gap: 5px; }
.qc-card__issues { display: grid; gap: 14px; inline-size: 100%; margin: 0; padding: 0; list-style: none; }
.qc-card__issue { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 10px; margin-block-end: 6px; font-size: 0.875rem; }
.qc-card__issue strong { font-weight: 600; overflow-wrap: anywhere; }
</style>
