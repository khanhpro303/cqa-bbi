<!-- Agent editor: the versions kept of the agent, what differs from the one
     being edited, and putting one back. -->
<template>
  <section class="cqa-section" aria-labelledby="agent-section-revisions" data-testid="agent-revisions">
    <header class="cqa-section-head">
      <h3 id="agent-section-revisions">{{ t('ag_tab_revisions') }}</h3>
      <p>{{ t('ag_revisions_hint') }}</p>
    </header>
    <div v-if="loading" class="d-flex justify-center py-8"><v-progress-circular indeterminate color="primary" /></div>
    <v-alert v-else-if="failed" type="error" variant="tonal" density="compact">
      {{ t('ag_load_failed') }}
      <template #append><v-btn size="small" variant="text" data-testid="revisions-retry" @click="load">{{ t('retry') }}</v-btn></template>
    </v-alert>
    <v-alert v-else-if="!revisions.length" type="info" variant="tonal" density="compact">{{ t('ag_revisions_empty') }}</v-alert>
    <template v-else>
      <ol class="cqa-panel versions" :aria-label="t('ag_tab_revisions')">
        <li v-for="(revision, index) in revisions" :key="revision.id">
          <button type="button" :aria-current="selected?.id === revision.id ? 'true' : undefined" :data-testid="`revision-${index}`" @click="selected = revision">
            <span class="flex-grow-1 min-w-0"><strong>{{ revisionTime(revision.created_at) }}</strong><small>{{ editorName(revision.edited_by) }}</small></span>
            <span v-if="index === 0" class="cqa-pill is-success">{{ t('ag_revision_current') }}</span>
            <small>{{ t('ag_chars', { n: (revision.system_prompt || '').length.toLocaleString('vi-VN') }) }}</small>
          </button>
        </li>
      </ol>

      <div v-if="selected" class="version">
        <div class="version-bar">
          <ViewModeToggle v-model="view" :label="t('ag_revision_view')" :options="views" />
          <v-spacer />
          <v-btn v-if="!readonly" size="small" color="primary" variant="tonal" prepend-icon="mdi-backup-restore" data-testid="revision-restore" :disabled="selected.complete && !toolNames.length" @click="emit('restore', selected)">{{ t('ag_revision_restore') }}</v-btn>
        </div>
        <p v-if="selected.name !== draft.name || selected.description !== draft.description" class="fact">
          {{ t('ag_field_name') }}: <strong>{{ selected.name }}</strong><template v-if="selected.description">. {{ selected.description }}</template>
        </p>
        <p v-if="!selected.complete" class="fact" data-testid="revision-partial">{{ t('ag_revision_partial') }}</p>
        <p v-else-if="otherFields.length" class="fact" data-testid="revision-other-fields">
          {{ t('ag_revision_also_differs') }}
          <span v-for="field in otherFields" :key="field" class="cqa-pill is-quiet">{{ t(`ag_revision_field_${field}`) }}</span>
        </p>
        <pre v-if="view === 'full'">{{ selected.system_prompt || '—' }}</pre>
        <template v-else>
          <p class="fact"><span class="text-success">+{{ stats.added }}</span> <span class="text-error">−{{ stats.removed }}</span> {{ t('ag_revision_diff_hint') }}</p>
          <pre v-if="stats.added + stats.removed === 0">{{ t('ag_revision_same') }}</pre>
          <pre v-else><span v-for="line in lines" :key="line.id" :class="`diff-${line.kind}`">{{ line.text }}</span></pre>
        </template>
      </div>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import ViewModeToggle from '../ViewModeToggle.vue'
import type { Agent, AgentRevision } from './types'
import { diffLines, diffStats } from './agentRules'
import { revisionDifferences, revisionTime } from './revisions'

const props = defineProps<{
  tenantId: string
  agentId: string
  // The agent as it is being edited.
  draft: Agent
  // The section is open: versions load the first time it is.
  active: boolean
  // Tools that exist now; a version cannot be put back before they are known.
  toolNames: string[]
  userNames?: Record<string, string>
  readonly?: boolean
}>()
const emit = defineEmits<{ restore: [revision: AgentRevision] }>()
const { t } = useI18n()

const revisions = ref<AgentRevision[]>([])
const selected = ref<AgentRevision | null>(null)
const loading = ref(false)
const failed = ref(false)
let asked = false
async function load() {
  asked = true
  loading.value = true
  failed.value = false
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/ai-agents/${props.agentId}/revisions`)
    revisions.value = data.revisions || []
    // The first is the one in use: comparing starts at the one before it.
    selected.value = revisions.value[1] || revisions.value[0] || null
  } catch {
    failed.value = true
  } finally {
    loading.value = false
  }
}
watch(() => props.active, active => { if (active && !asked) load() }, { immediate: true })

const view = ref<'diff' | 'full'>('diff')
const views = computed(() => [
  { value: 'diff' as const, label: t('ag_revision_view_diff') },
  { value: 'full' as const, label: t('ag_revision_view_full') },
])
const diff = computed(() => selected.value ? diffLines(selected.value.system_prompt || '', props.draft.system_prompt || '') : [])
const stats = computed(() => diffStats(diff.value))
const SIGNS = { add: '+ ', del: '− ', same: '  ' }
const lines = computed(() => diff.value.map((line, id) => ({
  id, kind: line.kind,
  text: line.kind === 'gap' ? `… ${t('ag_revision_gap', { n: line.text })} …` : SIGNS[line.kind] + line.text,
})))
const otherFields = computed(() => selected.value ? revisionDifferences(selected.value, props.draft) : [])

function editorName(id: string): string {
  if (!id) return t('ag_revision_system')
  return props.userNames?.[id] || id.slice(0, 8)
}

defineExpose({ revisions, selected, load })
</script>

<style scoped>
.versions { max-height: 216px; margin: 0 0 16px; padding: 4px; overflow-y: auto; list-style: none; }
.versions button {
  appearance: none; display: flex; align-items: center; gap: 10px; width: 100%; min-height: 44px; padding: 6px 10px;
  border: 0; border-radius: 8px; background: none; color: inherit; font: inherit; text-align: start; cursor: pointer;
}
.versions button:hover { background: var(--cqa-tint); }
.versions button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.versions button[aria-current] { background: rgba(var(--v-theme-primary), 0.1); }
.versions strong { display: block; font-size: 0.875rem; font-weight: 600; line-height: 1.4; font-variant-numeric: tabular-nums; }
.versions small { color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.4; }
.versions button > small, .versions .cqa-pill { flex: none; }
.version-bar { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; }
.fact { display: flex; align-items: center; flex-wrap: wrap; gap: 4px 6px; margin: 10px 0 0; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.5; }
pre {
  margin: 10px 0 0; padding: 12px; border-radius: var(--cqa-radius-inner); background: var(--cqa-tint);
  font: inherit; font-size: 0.84375rem; line-height: 1.55; white-space: pre-wrap; overflow-wrap: anywhere;
}
pre span { display: block; }
.diff-add { background: rgba(var(--v-theme-success), 0.14); }
.diff-del { background: rgba(var(--v-theme-error), 0.12); text-decoration: line-through; text-decoration-color: rgba(var(--v-theme-error), 0.5); }
.diff-gap { color: var(--cqa-muted); font-style: italic; }
</style>
