<template>
  <!-- One quality check of a conversation: verdict, score, what was found. An older one is short until it is opened. -->
  <article ref="card" class="qc-card cqa-panel" :class="{ 'is-latest': latest }">
    <div v-ascii-reveal class="qc-card__head">
      <v-progress-circular v-if="snapshot.score != null" class="qc-card__score" :model-value="snapshot.score" :size="latest ? 54 : 44" width="5"
        :color="tone === 'quiet' ? 'grey' : tone" :aria-label="t('msg_qc_score', { score: snapshot.score })" :title="t('msg_qc_score', { score: snapshot.score })">
        <strong data-ascii-value>{{ snapshot.score }}</strong>
      </v-progress-circular>
      <div class="qc-card__title">
        <h4>{{ snapshot.jobName }}</h4>
        <div class="qc-card__pills">
          <span class="cqa-pill" :class="`is-${tone}`">{{ qcVerdictLabel(snapshot.verdict, t) }}</span>
          <span v-if="snapshot.scoreDelta != null" class="cqa-pill" :class="snapshot.scoreDelta > 0 ? 'is-success' : snapshot.scoreDelta < 0 ? 'is-error' : 'is-quiet'">{{ qcDeltaLabel(snapshot.scoreDelta, t) }}</span>
        </div>
      </div>
    </div>

    <p v-if="snapshot.review" v-ascii-reveal="snapshot.review" class="qc-card__review" :class="{ 'is-short': !full }">{{ snapshot.review }}</p>

    <div v-if="full && facts" class="qc-card__facts">
      <span v-if="snapshot.sourceMessageCount != null"><v-icon size="14" aria-hidden="true">mdi-message-text-outline</v-icon>{{ snapshot.sourceMessageCount }} {{ t('msg_messages_count') }}</span>
      <span v-if="snapshot.sourceLastMessageAt"><v-icon size="14" aria-hidden="true">mdi-clock-outline</v-icon>{{ t('msg_qc_data_until', { time: formatTime(snapshot.sourceLastMessageAt) }) }}</span>
      <span v-if="snapshot.aiProvider"><AIProviderIcon :provider="snapshot.aiProvider" :size="14" variant="mark" />{{ snapshot.aiProvider }}</span>
      <span v-if="snapshot.aiModel"><AIModelIcon :model="snapshot.aiModel" :provider="snapshot.aiProvider" :size="14" />{{ snapshot.aiModel }}</span>
      <span v-if="snapshot.transcriptSHA256" :title="snapshot.transcriptSHA256"><v-icon size="14" aria-hidden="true">mdi-fingerprint</v-icon>{{ shortHash(snapshot.transcriptSHA256) }}</span>
    </div>

    <v-btn v-if="snapshot.violations.length || (!latest && (snapshot.review || facts))" ref="toggle" class="text-none" size="small" variant="tonal" color="primary" :append-icon="open ? 'mdi-chevron-up' : 'mdi-chevron-down'" :aria-expanded="open" @click="open = !open">
      {{ open ? t('msg_qc_hide') : snapshot.violations.length ? t('msg_qc_show', { count: snapshot.violations.length }) : t('msg_qc_more') }}
    </v-btn>
    <template v-if="open && snapshot.violations.length">
      <ol class="qc-card__issues">
        <li v-for="(issue, index) in issues" :key="index">
          <div class="qc-card__issue">
            <span class="cqa-pill" :class="issue.severe ? 'is-error' : 'is-warning'">{{ t(issue.severe ? 'msg_qc_severe' : 'msg_qc_improve') }}</span>
            <strong>{{ issue.rule }}</strong>
          </div>
          <p v-if="issue.explanation">{{ issue.explanation }}</p>
          <p v-if="issue.suggestion" class="cqa-state is-success"><v-icon size="16" aria-hidden="true">mdi-lightbulb</v-icon><span>{{ issue.suggestion }}</span></p>
          <EvidenceTranscript
            v-if="issue.evidence"
            :evidence="issue.evidence"
            :tone="issue.severe ? 'error' : 'warning'"
            :channel-type="channel.type"
            :channel-id="channel.id"
            :channel-avatar-url="channel.avatarUrl"
            :channel-name="channel.name"
            :customer-name="customerName"
            :photos="photos"
            :customer-photo="customerPhoto"
          />
        </li>
      </ol>
      <!-- The end of a long list is far from the button that opened it. -->
      <v-btn class="text-none" size="small" variant="text" color="primary" append-icon="mdi-chevron-up" @click="fold">{{ t('msg_qc_hide') }}</v-btn>
    </template>
  </article>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { parseDetail, type QcSnapshot } from '../../utils/qc-evaluation'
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
  photos?: Readonly<Record<string, string>>
  customerPhoto?: string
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
const full = computed(() => props.latest || open.value)
const issues = computed(() => props.snapshot.violations.map(({ rule_name: rule, severity, evidence, detail }) => {
  const { explanation, suggestion } = parseDetail(detail)
  return { rule, evidence, severe: severity === 'NGHIEM_TRONG', explanation, suggestion }
}))

const card = useTemplateRef('card')
const toggle = useTemplateRef<{ $el: HTMLElement }>('toggle')
/** Folds it from its end, and stays at this check instead of somewhere further down. */
async function fold() {
  open.value = false
  await nextTick()
  toggle.value?.$el.focus({ preventScroll: true })
  card.value?.scrollIntoView({ block: 'nearest' })
}

function shortHash(hash: string): string {
  return hash.length > 12 ? `${hash.slice(0, 12)}…` : hash
}
</script>

<style scoped>
/* `scroll-margin`: clear of the day that stays on top (RunTimeline.vue). */
.qc-card { display: grid; justify-items: start; gap: 12px; padding: 14px; scroll-margin-block: 76px 14px; }
.qc-card > * { max-inline-size: 100%; }
.qc-card.is-latest { border-color: rgba(var(--v-theme-primary), 0.28) !important; }
.qc-card__head { display: flex; align-items: center; gap: 12px; inline-size: 100%; }
.qc-card__score { flex: none; }
.qc-card__score strong { color: rgb(var(--v-theme-on-surface)); font-size: 0.9375rem; font-weight: 700; font-variant-numeric: tabular-nums; }
.qc-card__title { display: grid; flex: 1; gap: 6px; min-inline-size: 0; }
.qc-card__title h4 { margin: 0; font-size: 0.9063rem; font-weight: 650; line-height: 1.4; overflow-wrap: anywhere; }
.qc-card__pills { display: flex; flex-wrap: wrap; gap: 6px; }
.qc-card__review { margin: 0; font-size: 0.875rem; line-height: 1.55; overflow-wrap: anywhere; }
.qc-card__review.is-short { display: -webkit-box; overflow: hidden; -webkit-box-orient: vertical; -webkit-line-clamp: 2; }
.qc-card__facts { display: flex; flex-wrap: wrap; gap: 6px 14px; color: var(--cqa-muted); font-size: 0.75rem; }
.qc-card__facts span { display: inline-flex; align-items: center; gap: 5px; }
.qc-card__issues { display: grid; gap: 14px; inline-size: 100%; margin: 0; padding: 0; list-style: none; }
.qc-card__issues li { display: grid; gap: 8px; min-inline-size: 0; padding-block-start: 14px; border-block-start: 1px solid var(--cqa-line); }
.qc-card__issue { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 10px; font-size: 0.875rem; }
.qc-card__issue strong { font-weight: 600; overflow-wrap: anywhere; }
.qc-card__issues p { display: flex; gap: 6px; margin: 0; font-size: 0.8438rem; line-height: 1.5; overflow-wrap: anywhere; }
.qc-card__issues p .v-icon { flex: none; margin-block-start: 2px; }
</style>
