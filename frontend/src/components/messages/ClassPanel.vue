<!-- What the classification jobs found in a conversation: the labels of each, and why. -->
<template>
  <v-skeleton-loader v-if="loading" type="list-item-two-line, chip@3" color="transparent" role="status" :aria-label="t('loading')" />
  <div v-else-if="!groups.length" class="cqa-empty">
    <v-icon size="36" aria-hidden="true">mdi-tag-off</v-icon>
    <span>{{ t('msg_class_empty') }}</span>
  </div>
  <template v-else>
    <article v-for="group in groups" :key="group.job_run_id" class="cqa-panel class-card">
      <header>
        <h3>{{ group.job_name }}</h3>
        <time :datetime="group.evaluated_at || undefined">{{ exactTime(group.evaluated_at, locale) }}</time>
      </header>
      <div class="d-flex flex-wrap ga-1">
        <v-chip v-for="tag in tagsOf(group)" :key="tag" size="small" :color="colorOf(tag)" variant="tonal"><v-icon start size="small">mdi-tag</v-icon>{{ tag }}</v-chip>
        <span v-if="!tagsOf(group).length" class="cqa-pill is-quiet">{{ t('msg_class_none') }}</span>
      </div>
      <p v-if="summaryOf(group)" v-ascii-reveal>{{ summaryOf(group) }}</p>
    </article>
  </template>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { vAsciiReveal } from '../../utils/asciiReveal'
import { exactTime } from './messageTime'
import type { QcEvaluationGroup } from '../../utils/qc-evaluation'

const props = defineProps<{ loading: boolean; groups: QcEvaluationGroup[] }>()
const { t, locale } = useI18n()

const COLORS = ['#7E57C2', '#1E88E5', '#00897B', '#FB8C00', '#D81B60', '#00ACC1', '#3949AB', '#E64A19', '#7CB342', '#6D4C41']
const tagsOf = (group: QcEvaluationGroup) => (group.results ?? []).filter(r => r.result_type === 'classification_tag').map(r => r.rule_name || r.evidence || '').filter(Boolean)
const allTags = computed(() => [...new Set(props.groups.flatMap(tagsOf))].sort())
/** One label has one color in the whole conversation. */
const colorOf = (tag: string) => COLORS[Math.max(0, allTags.value.indexOf(tag)) % COLORS.length]
function summaryOf(group: QcEvaluationGroup): string {
  const found = group.results?.find(r => r.result_type === 'conversation_evaluation')
  if (!found?.detail) return ''
  try { return String((typeof found.detail === 'string' ? JSON.parse(found.detail) : found.detail)?.summary ?? '') } catch { return found.evidence || '' }
}
</script>

<style scoped>
.class-card { display: grid; gap: 10px; padding: 14px 16px; }
header { display: flex; flex-wrap: wrap; align-items: baseline; gap: 2px 12px; }
h3 { flex: 1; min-inline-size: 0; margin: 0; font-size: 0.9375rem; font-weight: 650; line-height: 1.4; }
time { color: var(--cqa-muted); font-size: 0.75rem; font-variant-numeric: tabular-nums; }
/* The color of a label is in its plate; its words are to be read. */
.class-card :deep(.v-chip__content) { color: color-mix(in srgb, currentcolor 45%, rgb(var(--v-theme-on-surface))); }
p { margin: 0; font-size: 0.875rem; line-height: 1.55; overflow-wrap: anywhere; }
</style>
