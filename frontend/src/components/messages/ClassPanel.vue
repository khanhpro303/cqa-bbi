<!-- What the classification jobs found in a conversation, on a line of time: the labels of each, and why. -->
<template>
  <v-skeleton-loader v-if="loading" type="list-item-two-line, chip@3" color="transparent" role="status" :aria-label="t('loading')" />
  <div v-else-if="!groups.length" class="cqa-empty">
    <v-icon size="36" aria-hidden="true">mdi-tag-off</v-icon>
    <span>{{ t('msg_class_empty') }}</span>
  </div>
  <RunTimeline v-else :label="t('msg_class_history')" :runs="runs">
    <template #default="{ index }">
      <article class="cqa-panel class-card">
        <h4>{{ sorted[index]!.job_name }}</h4>
        <div class="class-card__tags">
          <v-chip v-for="tag in tagsOf(sorted[index]!)" :key="tag" size="small" :color="colorOf(tag)" variant="tonal"><v-icon start size="small">mdi-tag</v-icon>{{ tag }}</v-chip>
          <span v-if="!tagsOf(sorted[index]!).length" class="cqa-pill is-quiet">{{ t('msg_class_none') }}</span>
        </div>
        <p v-if="summaryOf(sorted[index]!)" v-ascii-reveal>{{ summaryOf(sorted[index]!) }}</p>
      </article>
    </template>
  </RunTimeline>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { vAsciiReveal } from '../../utils/asciiReveal'
import { newestFirst, type QcEvaluationGroup } from '../../utils/qc-evaluation'
import RunTimeline from './RunTimeline.vue'

const props = defineProps<{ loading: boolean; groups: QcEvaluationGroup[] }>()
const { t } = useI18n()

const COLORS = ['#7E57C2', '#1E88E5', '#00897B', '#FB8C00', '#D81B60', '#00ACC1', '#3949AB', '#E64A19', '#7CB342', '#6D4C41']
const tagsOf = (group: QcEvaluationGroup) => (group.results ?? []).filter(r => r.result_type === 'classification_tag').map(r => r.rule_name || r.evidence || '').filter(Boolean).sort()
const allTags = computed(() => [...new Set(props.groups.flatMap(tagsOf))].sort())
/** One label has one color in the whole conversation. */
const colorOf = (tag: string) => COLORS[Math.max(0, allTags.value.indexOf(tag)) % COLORS.length]
const sorted = computed(() => [...props.groups].sort((left, right) => newestFirst(left.evaluated_at, right.evaluated_at)))
const runs = computed(() => sorted.value.map(group => ({ id: group.job_run_id, at: group.evaluated_at || '', tone: tagsOf(group).length ? 'info' as const : 'quiet' as const })))
function summaryOf(group: QcEvaluationGroup): string {
  const found = group.results?.find(r => r.result_type === 'conversation_evaluation')
  if (!found?.detail) return ''
  try { return String((typeof found.detail === 'string' ? JSON.parse(found.detail) : found.detail)?.summary ?? '') } catch { return found.evidence || '' }
}
</script>

<style scoped>
.class-card { display: grid; gap: 10px; padding: 14px; }
h4 { margin: 0; font-size: 0.9063rem; font-weight: 650; line-height: 1.4; overflow-wrap: anywhere; }
.class-card__tags { display: flex; flex-wrap: wrap; gap: 6px; min-inline-size: 0; }
/* The color of a label is in its plate; its words are to be read, all of them. */
.class-card :deep(.v-chip) { block-size: auto; max-inline-size: 100%; min-block-size: 26px; padding-block: 3px; }
.class-card :deep(.v-chip__content) { color: color-mix(in srgb, currentcolor 45%, rgb(var(--v-theme-on-surface))); white-space: normal; overflow-wrap: anywhere; }
p { margin: 0; font-size: 0.875rem; line-height: 1.55; overflow-wrap: anywhere; }
</style>
